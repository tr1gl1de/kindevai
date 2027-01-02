package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/adapters/probe"
	"github.com/tr1gl1de/kindevai/internal/runner/egress/adapters/configstore"
	"github.com/tr1gl1de/kindevai/internal/runner/egress/adapters/nsbox"
	egress "github.com/tr1gl1de/kindevai/internal/runner/egress/app"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkfind/adapters/hostfs"
	sdkfind "github.com/tr1gl1de/kindevai/internal/runner/sdkfind/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall"
	sdkapp "github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/app"
	sdkdomain "github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
	sessionapp "github.com/tr1gl1de/kindevai/internal/runner/session/app"
	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// The step tools of this machine (KB KIN-A-15, KIN-A-18). A step that needs go, node, npm, python3, git, make or
// docker used to wait for a runner that has it on its service's PATH, also when the tool was installed a directory
// further. Now the runner
//   - looks for every step tool beside its PATH too (sdkfind: the standard install locations and the version
//     managers), advertises what it finds with its origin and puts the directories on the PATH of every AI CLI it
//     starts, after the CLI's own;
//   - installs Go and Node (with npm) itself when a step needs them and the machine has none (sdkinstall: official
//     hosts, verified, into <data dir>/sdks, without root), advertises them as installable before that and as
//     installed after it, without a restart;
//   - fails the attempt with a fixed code when the install fails, so the step waits for the Owner with a reason.
//
// The operator's switch is `ai-runner run --sdk-install=off`; as root nothing is installed either way; the
// project's Owner has a switch too (Assign.SDKInstall). What was found is used whatever the switches say.

const sdkInstallEnv = "KINDEV_RUNNER_SDK_INSTALL"

// sdkInstallEnabled parses --sdk-install.
func sdkInstallEnabled(v string) (bool, error) {
	switch v {
	case "", "on":
		return true, nil
	case "off":
		return false, nil
	}
	return false, fmt.Errorf("--sdk-install %q: on or off", v)
}

// sdkInstaller is the runner's SDK installer: into dataDir, through the default network profile stored at
// netConfig as it is at the time of an install (only its proxy applies: the installer talks to its own pinned hosts).
func sdkInstaller(dataDir string, enabled bool, netConfig string, logger *slog.Logger) *sdkapp.Installer {
	return sdkinstall.New(sdkinstall.Config{DataDir: dataDir, Enabled: enabled, Logger: logger,
		Platform: sdkdomain.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH, Musl: runtime.GOOS == "linux" && musl("/")},
		Profile: func() (protocol.NetworkProfile, error) {
			cu, _, err := configstore.File{Path: netConfig}.Load() // none yet: direct, or the environment's proxy
			return cu.Network.Default, err
		}})
}

// stepTools is what the runner knows of the step tools: where they are on the machine (finder, whose first look
// is the service's PATH) and which SDKs it installed or would install (installer). It feeds the capabilities
// (Find, Installable) and gives every AI CLI attempt its tools (Provide).
type stepTools struct {
	finder    *hostfs.Finder
	installer *sdkapp.Installer
	// strict reports that an attempt of project run by agent runs in the strict sandbox, where only the system
	// directories and the runner's own SDKs exist; nil: never.
	strict func(ctx context.Context, project, agent string) bool
	// changed is signalled when an SDK was installed: the capabilities are reported again.
	changed chan struct{}
}

func newStepTools(look func(string) (string, error), installer *sdkapp.Installer) *stepTools {
	return &stepTools{finder: hostfs.New(look), installer: installer, changed: make(chan struct{}, 1)}
}

var _ sessionapp.SDKs = (*stepTools)(nil)

// wireStepTools gives the executor the step tools of this machine: look is the lookup used so far (the service's
// PATH, then the runner's own AI CLIs), strict the sandboxes that decide which attempts are confined.
func wireStepTools(x *sessionapp.Executor, strict *egress.Sandboxes, look func(string) (string, error),
	installer *sdkapp.Installer) *stepTools {
	s := newStepTools(look, installer)
	s.strict = func(ctx context.Context, project, agent string) bool {
		_, is, err := strict.StrictProfile(ctx, project, agent)
		return is || err != nil // unknown: as in the sandbox, where less is usable; the launch itself fails closed
	}
	x.SDKs = s
	return s
}

// Find is the probe's lookup: the service's PATH (and the runner's own AI CLIs), then the standard locations, then
// the SDKs the runner installed. A tool in a place a session of the runner's user can write is never run for its
// version: the directory's name or Go's VERSION file says it, or it stays unknown.
func (s *stepTools) Find(name string) (probe.Found, bool) {
	if f, ok := s.finder.Find(name); ok {
		out := probe.Found{Path: f.Path, Origin: protocol.ToolOriginPath, Version: f.Version}
		if f.Origin == sdkfind.OriginFound {
			out.Origin, out.NoRun = protocol.ToolOriginFound, f.UserWritable
			if out.Version == "" && out.NoRun && name == "go" {
				out.Version = goDistVersion(f.Path)
			}
		}
		return out, true
	}
	for _, t := range s.installer.Tools() {
		if t.Name == name {
			return probe.Found{Path: t.Path, Origin: protocol.ToolOriginInstalled, Version: t.Version, NoRun: true}, true
		}
	}
	return probe.Found{}, false
}

// Installable are the tools the runner would install for a step (none when its operator turned that off or it
// runs as root).
func (s *stepTools) Installable() []string { return s.installer.Installable() }

var goVersionRE = regexp.MustCompile(`^go([0-9]+(\.[0-9]+){1,2}([a-z]+[0-9]+)?)$`)

// goDistVersion reads the version of the Go distribution whose go command is at goBin (<root>/bin/go) from its
// VERSION file, without running anything: "" when the file is not a small regular file that says one.
func goDistVersion(goBin string) string {
	p := filepath.Join(filepath.Dir(filepath.Dir(goBin)), "VERSION")
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 1<<10 {
		return ""
	}
	b, err := os.ReadFile(p) //nolint:gosec // G304: a fixed name next to a go the finder accepted
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(string(b), "\n")
	if m := goVersionRE.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
		return m[1]
	}
	return ""
}

// Provide gives an attempt its step tools. Every tool found on the machine goes on the CLI's PATH: first what is
// on the service's PATH, then what was found beside it, always after the CLI's own directories. In the strict
// sandbox only tools in the system directories count: a home directory or a Homebrew prefix does not exist there.
// An SDK the step's capabilities name and the attempt would not have is installed (or reused) from the runner's
// data directory, ahead of the found ones; the capabilities are untrusted names, of which only go, node and npm
// mean anything here.
func (s *stepTools) Provide(ctx context.Context, r sessionapp.SDKRequest) (sessiondomain.SDKSet, func(), *sessionapp.SDKError) {
	confined := s.strict != nil && s.strict(ctx, r.Project, r.Agent)
	usable := func(tool string) (hostfs.Found, bool) {
		f, ok := s.finder.Find(tool)
		return f, ok && filepath.IsAbs(f.Dir) && (!confined || nsbox.SystemVisible(f.Path))
	}
	var onPath, beside []string
	for _, tool := range sdkfind.Tools() {
		switch f, ok := usable(tool); {
		case !ok:
		case f.Origin == sdkfind.OriginFound:
			beside = append(beside, f.Dir)
		default:
			onPath = append(onPath, f.Dir)
		}
	}
	var (
		set       sessiondomain.SDKSet
		uses      []sdkapp.Use
		installed bool
	)
	release := func() {
		for _, u := range uses {
			u.Done()
		}
	}
	for _, sdk := range neededSDKs(r.Capabilities, func(tool string) bool { _, ok := usable(tool); return ok }) {
		use, err := s.installer.Ensure(ctx, sdkapp.Request{SDK: sdk, Task: journalTask(r), Dir: r.Dir, Forbidden: r.Forbidden},
			func(string, int, protocol.Version) {
				if r.Installing != nil {
					r.Installing()
				}
			})
		if err != nil {
			release()
			fail := &sessionapp.SDKError{SDK: sdk, Code: sdkdomain.CodeOf(err), Err: err}
			if v := use.Installed.Release.Version; v != (protocol.Version{}) {
				fail.Version = v.String()
			}
			return sessiondomain.SDKSet{}, nil, fail
		}
		uses = append(uses, use)
		installed = installed || !use.Reused
		set.PathDirs = append(set.PathDirs, use.BinDir)
		set.Installed = append(set.Installed, sessiondomain.SDKInstalled{SDK: sdk, Version: use.Installed.Release.Version.String(),
			Source: use.Source, SHA256: use.Installed.SHA256, Reused: use.Reused})
	}
	for _, d := range append(onPath, beside...) {
		if !slices.Contains(set.PathDirs, d) {
			set.PathDirs = append(set.PathDirs, d)
		}
	}
	if installed { // the runner has a tool it did not have: say so now, steps that wait for it are placed
		notify(s.changed)
	}
	if len(uses) == 0 {
		return set, nil, nil
	}
	return set, release, nil
}

// neededSDKs are the SDKs to get from the runner's data directory for the capabilities: those of the closed list
// whose tool the attempt would not have, each once, sorted.
func neededSDKs(capabilities []string, has func(tool string) bool) []string {
	var out []string
	for _, c := range capabilities {
		if sdk, ok := sdkdomain.SDKOfTool(c); ok && !slices.Contains(out, sdk) && !has(c) {
			out = append(out, sdk)
		}
	}
	slices.Sort(out)
	return out
}

// journalTask names the task and the attempt in the install journal (ids the executor checked).
func journalTask(r sessionapp.SDKRequest) string {
	return r.Task + "/" + r.Step + "#" + strconv.FormatInt(r.Fence, 10)
}

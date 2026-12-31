// Package probe describes the runner's machine for runner.capabilities and runner.storage (KIN-20): OS/arch,
// WSL2, the AI and build CLIs found on PATH with their versions, and the disk metrics of runner-data (plus the
// Windows volume holding the WSL2 disk image when it is visible).
package probe

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/platform/diskusage"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// Tools is what the runner looks for: the AI CLIs and the step capabilities (KIN-405: one list, protocol's).
var Tools = protocol.ProbedTools()

const (
	versionTimeout  = 5 * time.Second
	maxVersionBytes = 128
	maxOutputBytes  = 4 << 10
	// windowsVolume is where WSL2 mounts C:, which holds %LOCALAPPDATA% and so, by default, the distro's ext4.vhdx.
	windowsVolume = "/mnt/c"
)

// Probe implements app.Prober. The function fields are seams for tests; New fills them for the real machine.
type Probe struct {
	DataDir      string
	GOOS, GOARCH string
	LookPath     func(name string) (string, error)
	Run          func(ctx context.Context, path string, args ...string) ([]byte, error)
	IsWSL        func() bool
	Stat         func(path string) (diskusage.Usage, error)
	// StrictEgress reports whether the strict egress sandbox verified on this machine (KIN-31); nil: false.
	StrictEgress func(ctx context.Context) bool
	// MaxParallelSteps is the parallel-step limit the operator set (ai-runner run --max-parallel-steps, KIN-76);
	// 0: none.
	MaxParallelSteps int
	// SeededRepos lists the repositories with a usable local seed (ai-runner run --repo-seed, KIN-167); nil: none.
	SeededRepos func(ctx context.Context) []string
	// Terminal: the operator started the runner with --allow-terminal (KIN-138); reported, never changed remotely.
	Terminal bool
	// Workloads is what the runner can run as CI workloads (--ci-workloads, KIN-213); nil: not enabled.
	Workloads func(ctx context.Context) *protocol.WorkloadsCapability
	// AgentVersion is this binary's release and Commands the command kinds its handlers implement (KIN-231): the
	// Control Plane sends no other kind.
	AgentVersion string
	Commands     []string
	// Update returns the last self-update outcome to report (KIN-232); nil func or result: none.
	Update func() *protocol.AgentUpdateResult
	// Find looks a tool up on the machine, beside the service's PATH too (the standard install locations, the
	// version managers, the SDKs the runner installed itself), and says where it got it. Nil: LookPath alone, and
	// no origin is reported (as a runner that predates them).
	Find func(name string) (Found, bool)
	// Installable returns the tools the runner would install for a step that needs them (go, node, npm when its
	// operator and its user allow it); nil: none. Only those it does not have are reported.
	Installable func() []string
}

// Found is a tool as Find reports it.
type Found struct {
	// Path is the binary (absolute).
	Path string
	// Origin is protocol.ToolOriginPath, ToolOriginFound or ToolOriginInstalled.
	Origin string
	// Version is the version when it is known without running the tool (a version manager's directory name, an
	// SDK of the runner's data directory); "": the tool is asked.
	Version string
	// NoRun: the tool is never run for its version. It lies where a session of the runner's user can write, and
	// the probe runs outside every sandbox with the runner's environment.
	NoRun bool
}

// New probes this machine; dataDir is runner-data (repos, worktrees, sessions live on its filesystem).
func New(dataDir string) *Probe {
	return &Probe{DataDir: dataDir, GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, LookPath: exec.LookPath, Run: run,
		IsWSL: isWSL, Stat: diskusage.Stat}
}

// run executes a tool's version command with a timeout and bounded output. The command line is fixed (the tool
// found on PATH and its fixed version arguments); nothing from the Control Plane or a task reaches it. It runs from the
// filesystem root with GOTOOLCHAIN=local (KIN-411): a probe reports the installed go and never switches to, or
// downloads, the toolchain a go.mod around the runner's working directory asks for.
func run(ctx context.Context, path string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // G204: a fixed tool name resolved on PATH
	cmd.Stdin = nil
	cmd.Dir = "/"
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	var out limitedBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	return out.Bytes(), err
}

type limitedBuffer struct{ bytes.Buffer }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := maxOutputBytes - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func isWSL() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		return true
	}
	_, err := os.Stat("/proc/sys/fs/binfmt_misc/WSLInterop")
	return err == nil
}

// versionLine is the first line of a version output: control characters replaced, at most maxVersionBytes.
func versionLine(out []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(strings.ToValidUTF8(string(out), "")), "\n")
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, strings.TrimSpace(line))
	for len(line) > maxVersionBytes {
		_, size := utf8.DecodeLastRuneInString(line)
		line = line[:len(line)-size]
	}
	return line
}

// Capabilities reports the platform and the tools found. A tool whose version command fails is still reported
// (it exists), with an empty version.
func (p *Probe) Capabilities(ctx context.Context) protocol.Capabilities {
	c := protocol.Capabilities{OS: p.GOOS, Arch: p.GOARCH, WSL: p.IsWSL(), Tools: []protocol.Tool{},
		MaxParallelSteps: p.MaxParallelSteps, Terminal: p.Terminal, AgentVersion: p.AgentVersion,
		Commands: slices.Clone(p.Commands)}
	if p.StrictEgress != nil {
		c.StrictEgress = p.StrictEgress(ctx)
	}
	if p.SeededRepos != nil {
		c.SeededRepos = p.SeededRepos(ctx)
	}
	if p.Workloads != nil {
		c.Workloads = p.Workloads(ctx)
	}
	if p.Update != nil {
		c.Update = p.Update()
	}
	for _, name := range Tools {
		f, ok := p.find(name)
		if !ok {
			continue
		}
		t := protocol.Tool{Name: name, Version: versionLine([]byte(f.Version))}
		if t.Version == "" && !f.NoRun {
			if out, err := p.Run(ctx, f.Path, protocol.ToolVersionArgs(name)...); err == nil {
				t.Version = versionLine(out)
			}
		}
		c.Tools = append(c.Tools, t)
		switch f.Origin {
		case protocol.ToolOriginPath, protocol.ToolOriginFound, protocol.ToolOriginInstalled:
			if c.ToolOrigins == nil {
				c.ToolOrigins = map[string]string{}
			}
			c.ToolOrigins[name] = f.Origin
		}
	}
	if p.Installable != nil {
		for _, name := range p.Installable() {
			// Only a probed tool of the protocol's closed list that the runner does not have, each once.
			if _, sdk := protocol.SDKOfTool(name); sdk && slices.Contains(Tools, name) && !c.CanInstall(name) &&
				!slices.ContainsFunc(c.Tools, func(t protocol.Tool) bool { return t.Name == name }) {
				c.Installable = append(c.Installable, name)
			}
		}
		slices.Sort(c.Installable)
	}
	return c
}

// find is Find, or LookPath for a probe without one.
func (p *Probe) find(name string) (Found, bool) {
	if p.Find != nil {
		f, ok := p.Find(name)
		return f, ok && f.Path != ""
	}
	path, err := p.LookPath(name)
	if err != nil {
		return Found{}, false
	}
	return Found{Path: path}, true
}

// Storage measures runner-data and, under WSL2, the Windows volume. A volume that cannot be measured is left out.
func (p *Probe) Storage(context.Context) protocol.Storage {
	s := protocol.Storage{Volumes: []protocol.Volume{}}
	add := func(role, path string) {
		u, err := p.Stat(path)
		if err != nil || u.TotalBytes <= 0 {
			return
		}
		s.Volumes = append(s.Volumes, protocol.Volume{ID: u.MountPoint, Role: role, Path: path, TotalBytes: u.TotalBytes,
			AvailableBytes: u.AvailableBytes, FreeBytes: u.FreeBytes})
	}
	add(protocol.VolumeWorkspaces, p.DataDir)
	if p.IsWSL() {
		add(protocol.VolumeWindowsHost, windowsVolume)
	}
	return s
}

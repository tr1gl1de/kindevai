package probe

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/diskusage"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

func fakeProbe(wsl bool) *Probe {
	return &Probe{
		DataDir: "/home/u/.local/share/kindevai-runner",
		GOOS:    "linux", GOARCH: "amd64",
		LookPath: func(name string) (string, error) {
			if !slices.Contains([]string{"claude", "git", "docker"}, name) {
				return "", errors.New("not found")
			}
			return "/usr/bin/" + name, nil
		},
		Run: func(_ context.Context, path string, _ ...string) ([]byte, error) {
			switch path {
			case "/usr/bin/claude":
				return []byte("1.0.3 (Claude Code)\nmore\n"), nil
			case "/usr/bin/git":
				return []byte("git version 2.43.0\x1b[0m\n"), nil
			case "/usr/bin/docker":
				return nil, errors.New("exit status 1")
			}
			return []byte(strings.Repeat("x", 500)), nil
		},
		IsWSL: func() bool { return wsl },
		Stat: func(p string) (diskusage.Usage, error) {
			if p == "/mnt/c" {
				return diskusage.Usage{MountPoint: "/mnt/c", TotalBytes: 500, AvailableBytes: 100, FreeBytes: 100}, nil
			}
			return diskusage.Usage{MountPoint: "/", TotalBytes: 100, AvailableBytes: 40, FreeBytes: 45}, nil
		},
	}
}

// KIN-31: strictEgress is reported only when the sandbox self-test verified.
func TestCapabilitiesReportStrictEgress(t *testing.T) {
	t.Parallel()
	for _, verified := range []bool{false, true} {
		p := fakeProbe(false)
		p.StrictEgress = func(context.Context) bool { return verified }
		if c := p.Capabilities(t.Context()); c.StrictEgress != verified {
			t.Fatalf("verified %v: strictEgress %v", verified, c.StrictEgress)
		}
	}
}

// KIN-138: terminal is advertised only when the operator enabled it (off by default).
func TestCapabilitiesReportTerminal(t *testing.T) {
	t.Parallel()
	p := fakeProbe(false)
	if c := p.Capabilities(t.Context()); c.Terminal {
		t.Fatal("terminal advertised by default")
	}
	p.Terminal = true
	if c := p.Capabilities(t.Context()); !c.Terminal {
		t.Fatal("enabled terminal not advertised")
	}
}

// KIN-76: the runner reports the parallel-step limit its operator set (0: none).
func TestCapabilitiesReportMaxParallelSteps(t *testing.T) {
	t.Parallel()
	p := fakeProbe(false)
	if c := p.Capabilities(t.Context()); c.MaxParallelSteps != 0 {
		t.Fatalf("default %d", c.MaxParallelSteps)
	}
	p.MaxParallelSteps = 3
	if c := p.Capabilities(t.Context()); c.MaxParallelSteps != 3 {
		t.Fatalf("limit %d", c.MaxParallelSteps)
	}
}

// KIN-167: the runner reports which repositories have a usable local seed (names only).
func TestCapabilitiesReportSeededRepos(t *testing.T) {
	t.Parallel()
	p := fakeProbe(false)
	if c := p.Capabilities(t.Context()); c.SeededRepos != nil {
		t.Fatalf("default %v", c.SeededRepos)
	}
	p.SeededRepos = func(context.Context) []string { return []string{"acme/api"} }
	if c := p.Capabilities(t.Context()); len(c.SeededRepos) != 1 || c.SeededRepos[0] != "acme/api" {
		t.Fatalf("seeded %v", c.SeededRepos)
	}
}

func TestCapabilitiesListFoundToolsWithSanitizedVersions(t *testing.T) {
	t.Parallel()
	c := fakeProbe(true).Capabilities(t.Context())
	if c.OS != "linux" || c.Arch != "amd64" || !c.WSL || c.StrictEgress {
		t.Fatalf("capabilities = %+v", c)
	}
	want := map[string]string{"claude": "1.0.3 (Claude Code)", "git": "git version 2.43.0?[0m", "docker": ""}
	if len(c.Tools) != len(want) {
		t.Fatalf("tools = %+v", c.Tools)
	}
	for _, tl := range c.Tools {
		if v, ok := want[tl.Name]; !ok || v != tl.Version {
			t.Errorf("tool %s version %q, want %q", tl.Name, tl.Version, v)
		}
	}
}

func TestStorageReportsWorkspacesAndTheWindowsVolumeUnderWSL(t *testing.T) {
	t.Parallel()
	s := fakeProbe(true).Storage(t.Context())
	if len(s.Volumes) != 2 || s.Volumes[0].Role != protocol.VolumeWorkspaces || s.Volumes[0].AvailableBytes != 40 ||
		s.Volumes[0].Path != "/home/u/.local/share/kindevai-runner" || s.Volumes[1].Role != protocol.VolumeWindowsHost ||
		s.Volumes[1].ID != "/mnt/c" {
		t.Fatalf("storage = %+v", s)
	}
	if s := fakeProbe(false).Storage(t.Context()); len(s.Volumes) != 1 {
		t.Fatalf("storage without WSL = %+v", s)
	}
}

func TestVersionLineIsBounded(t *testing.T) {
	t.Parallel()
	if v := versionLine([]byte(strings.Repeat("é", 300))); len(v) > 128 || !strings.HasPrefix(v, "é") {
		t.Fatalf("version %q (%d bytes)", v, len(v))
	}
}

func TestRealProbeOnThisMachine(t *testing.T) {
	t.Parallel()
	p := New(t.TempDir())
	if s := p.Storage(t.Context()); len(s.Volumes) == 0 || s.Volumes[0].TotalBytes <= 0 {
		t.Fatalf("storage = %+v", s)
	}
	if c := p.Capabilities(t.Context()); c.OS == "" || c.Tools == nil {
		t.Fatalf("capabilities = %+v", c)
	}
}

// KIN-213: the workloads capability is present only on a runner started with --ci-workloads.
func TestCapabilitiesReportWorkloadsOnlyWhenEnabled(t *testing.T) {
	t.Parallel()
	p := fakeProbe(false)
	if c := p.Capabilities(t.Context()); c.Workloads != nil {
		t.Fatal("workloads advertised without --ci-workloads")
	}
	p.Workloads = func(context.Context) *protocol.WorkloadsCapability {
		return &protocol.WorkloadsCapability{Docker: true, StrictSandbox: true, Modes: []string{protocol.DockerModeDind}}
	}
	if c := p.Capabilities(t.Context()); !c.Workloads.Supports(protocol.DockerModeDind) {
		t.Fatalf("workloads = %+v", c.Workloads)
	}
}

// KIN-231: the runner reports its agent version and the command kinds it implements on every connect.
func TestCapabilitiesReportAgentVersionAndCommands(t *testing.T) {
	t.Parallel()
	p := fakeProbe(false)
	p.AgentVersion = "1.4.0"
	p.Commands = []string{"execution.assign", "execution.cancel"}
	c := p.Capabilities(t.Context())
	if c.AgentVersion != "1.4.0" || !slices.Equal(c.Commands, []string{"execution.assign", "execution.cancel"}) {
		t.Fatalf("capabilities = %q %v", c.AgentVersion, c.Commands)
	}
}

// KIN-232: the last self-update outcome rides on the capability report.
func TestCapabilitiesReportUpdateResult(t *testing.T) {
	t.Parallel()
	p := fakeProbe(false)
	if p.Capabilities(t.Context()).Update != nil {
		t.Fatal("update without a source")
	}
	res := &protocol.AgentUpdateResult{RequestID: "r1", Version: "1.5.0", Status: protocol.UpdateRolledBack, At: "2026-12-11T10:00:00Z"}
	p.Update = func() *protocol.AgentUpdateResult { return res }
	if got := p.Capabilities(t.Context()).Update; got == nil || *got != *res {
		t.Fatalf("update = %+v", got)
	}
}

// KIN-405: the runner probes every step capability besides the AI CLIs, each with its own version command.
func TestCapabilitiesProbeEveryStepTool(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"node", "npm", "go", "python3", "make", "claude", "codex", "git", "docker"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			var args []string
			p := fakeProbe(false)
			p.LookPath = func(name string) (string, error) {
				if name != tool {
					return "", errors.New("not found")
				}
				return "/opt/bin/" + name, nil
			}
			p.Run = func(_ context.Context, path string, a ...string) ([]byte, error) {
				if path != "/opt/bin/"+tool {
					t.Errorf("ran %s", path)
				}
				args = a
				return []byte(tool + " 1.2.3\n"), nil
			}
			c := p.Capabilities(t.Context())
			if len(c.Tools) != 1 || c.Tools[0].Name != tool || c.Tools[0].Version != tool+" 1.2.3" {
				t.Fatalf("tools = %+v", c.Tools)
			}
			if want := protocol.ToolVersionArgs(tool); !slices.Equal(args, want) {
				t.Errorf("version args = %v, want %v", args, want)
			}
		})
	}
}

// KIN-411: a version probe never switches or downloads a Go toolchain: it runs with GOTOOLCHAIN=local, outside the
// module the runner was started in (an older go on PATH in a newer module would fetch the toolchain into $HOME).
func TestVersionCommandRunsWithLocalToolchainOutsideAnyModule(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script tool")
	}
	dir := t.TempDir()
	tool := filepath.Join(dir, "go")
	script := "#!/bin/sh\necho \"toolchain=$GOTOOLCHAIN dir=$(pwd)\"\n"
	if err := os.WriteFile(tool, []byte(script), 0o700); err != nil { //nolint:gosec // G306: an executable test tool
		t.Fatal(err)
	}
	t.Setenv("GOTOOLCHAIN", "auto")
	t.Chdir(dir)
	out, err := run(context.Background(), tool, "version")
	if err != nil {
		t.Fatalf("run: %v (%s)", err, out)
	}
	if got, want := strings.TrimSpace(string(out)), "toolchain=local dir=/"; got != want {
		t.Fatalf("tool saw %q, want %q", got, want)
	}
}

// A runner that looks beside its service's PATH says where it got each tool, and a version known without running
// the tool is reported as it is.
func TestCapabilitiesReportToolOriginsAndKnownVersions(t *testing.T) {
	t.Parallel()
	p := fakeProbe(false)
	var ran []string
	run := p.Run
	p.Run = func(ctx context.Context, path string, args ...string) ([]byte, error) {
		ran = append(ran, path)
		return run(ctx, path, args...)
	}
	found := map[string]Found{
		"git":  {Path: "/usr/bin/git", Origin: protocol.ToolOriginPath},
		"go":   {Path: "/home/u/sdk/go1.27.5/bin/go", Origin: protocol.ToolOriginFound, Version: "1.27.5", NoRun: true},
		"node": {Path: "/data/sdks/node/26.15.1/bin/node", Origin: protocol.ToolOriginInstalled, Version: "26.15.1\x1b[0m\nmore", NoRun: true},
		"npm":  {Path: "/home/u/.local/bin/npm", Origin: protocol.ToolOriginFound, NoRun: true},
		"make": {Path: "/opt/tools/make", Origin: "somewhere"},
	}
	p.Find = func(name string) (Found, bool) { f, ok := found[name]; return f, ok }
	p.LookPath = func(string) (string, error) {
		t.Error("LookPath asked though Find is set")
		return "", errors.New("no")
	}
	c := p.Capabilities(t.Context())
	want := []protocol.Tool{{Name: "git", Version: "git version 2.43.0?[0m"}, {Name: "go", Version: "1.27.5"}, {Name: "make", Version: strings.Repeat("x", 128)},
		{Name: "node", Version: "26.15.1?[0m"}, {Name: "npm"}}
	got := slices.Clone(c.Tools)
	slices.SortFunc(got, func(a, b protocol.Tool) int { return strings.Compare(a.Name, b.Name) })
	if !slices.Equal(got, want) {
		t.Fatalf("tools %+v", got)
	}
	if o := c.ToolOrigins; len(o) != 4 || o["git"] != protocol.ToolOriginPath || o["go"] != protocol.ToolOriginFound ||
		o["node"] != protocol.ToolOriginInstalled || o["npm"] != protocol.ToolOriginFound {
		t.Fatalf("origins %v", o)
	}
	if err := c.ValidateSDK(); err != nil {
		t.Fatal(err)
	}
	// What a session of the runner's user can write is never run by the probe.
	slices.Sort(ran)
	if !slices.Equal(ran, []string{"/opt/tools/make", "/usr/bin/git"}) {
		t.Fatalf("ran %v", ran)
	}
}

// The tools the runner would install are advertised only when it does not have them, and only those of the closed
// list.
func TestCapabilitiesReportInstallableTools(t *testing.T) {
	t.Parallel()
	p := fakeProbe(false)
	p.Find = func(name string) (Found, bool) {
		if name == "node" {
			return Found{Path: "/usr/bin/node", Origin: protocol.ToolOriginPath}, true
		}
		return Found{}, false
	}
	p.Installable = func() []string { return []string{"npm", "go", "node", "go", "python3", "curl"} }
	c := p.Capabilities(t.Context())
	if !slices.Equal(c.Installable, []string{"go", "npm"}) {
		t.Fatalf("installable %v", c.Installable)
	}
	if err := c.ValidateSDK(); err != nil {
		t.Fatal(err)
	}
	if !c.CanInstall("go") || c.CanInstall("node") {
		t.Fatalf("as the Control Plane reads it: %v", c.InstallableTools())
	}
	p.Installable = func() []string { return nil } // --sdk-install=off, or the runner runs as root
	if c := p.Capabilities(t.Context()); c.Installable != nil {
		t.Fatalf("installable %v", c.Installable)
	}
}

// A probe without Find reports as before: PATH only, no origins, nothing installable.
func TestCapabilitiesWithoutFindReportNoOrigins(t *testing.T) {
	t.Parallel()
	c := fakeProbe(false).Capabilities(t.Context())
	if c.ToolOrigins != nil || c.Installable != nil || len(c.Tools) != 3 {
		t.Fatalf("%+v", c)
	}
}

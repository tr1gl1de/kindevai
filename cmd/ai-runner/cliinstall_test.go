package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/adapters/npm/npmtest"
	cliinstall "github.com/tr1gl1de/kindevai/internal/runner/cliinstall/app"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/datadir"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
	runnersdomain "github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// vendors is a fake npm registry with a release of both CLIs for this machine.
func vendors(t *testing.T) *npmtest.Registry {
	t.Helper()
	reg := npmtest.New(t)
	for cli, c := range map[string]struct{ tag, version, says string }{
		"claude": {"stable", "2.1.400", "2.1.400 (Claude Code)"}, "codex": {"latest", "0.200.0", "codex-cli 0.200.0"},
	} {
		s, _ := domain.SpecOf(cli)
		v, _ := protocol.ParseVersion(c.version)
		p, err := s.Package(domain.Platform{OS: runtime.GOOS, Arch: runtime.GOARCH, Musl: runtime.GOOS == "linux" && musl("/")}, v)
		if err != nil {
			t.Skip(err)
		}
		reg.Tag(s.Main, map[string]string{c.tag: c.version})
		reg.Publish(p.Name, p.Version, npmtest.Entry{Name: p.Entry, Mode: 0o755, Body: "#!/bin/sh\necho '" + c.says + "'\n"})
	}
	return reg
}

func source(reg *npmtest.Registry) func() (cliinstall.Source, error) {
	return func() (cliinstall.Source, error) { return reg.Client(), nil }
}

func nothingOnPATH(string) (string, error) { return "", errors.New("not found") }

// The operator's `ai-runner cli-install`: the runner finds the CLI afterwards, and reports it as its own.
func TestCLIInstallCommand(t *testing.T) {
	t.Parallel()
	home, data := t.TempDir(), t.TempDir()
	var out, errOut bytes.Buffer
	e := &env{stdout: &out, stderr: &errOut, lookPath: nothingOnPATH, cliSource: source(vendors(t))}
	for _, cli := range []string{"claude", "codex"} {
		if err := run(t.Context(), []string{"cli-install", cli, "--cli-home", home, "--data-dir", data}, e); err != nil {
			t.Fatalf("%s: %v\n%s", cli, err, errOut.String())
		}
	}
	if !strings.Contains(out.String(), "claude 2.1.400 is installed") || !strings.Contains(out.String(), "cli-login codex") {
		t.Fatalf("output %s", out.String())
	}
	look := cliLookPath(home, e)
	st := (&cliagent.LoginStatus{Home: home, LookPath: look, GOOS: "linux", Managed: cliDir(home).Owns}).Inspect(t.Context())
	for _, c := range st.CLIs {
		if !c.Installed || !c.Managed || c.Version == "" {
			t.Errorf("%+v", c)
		}
	}
	if !st.Installer {
		t.Error("the runner does not say that it has cli-install")
	}
	if _, found := cliAgents(home, look).Adapters["codex"].Installed(); !found {
		t.Error("tasks do not find codex")
	}
	for _, args := range [][]string{{"cli-install"}, {"cli-install", "gemini"}, {"cli-install", "claude", "https://evil.example/x.tgz"}} {
		if err := run(t.Context(), append(args, "--cli-home", home, "--data-dir", data), e); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

func TestCLIInstallLeavesTheOwnersInstallationAlone(t *testing.T) {
	t.Parallel()
	home, bin, reg := t.TempDir(), t.TempDir(), vendors(t)
	own := filepath.Join(bin, "claude")
	body := []byte("#!/bin/sh\necho mine\n")
	if err := os.WriteFile(own, body, 0o700); err != nil { //nolint:gosec // G306: an executable
		t.Fatal(err)
	}
	e := &env{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, cliSource: source(reg), lookPath: func(n string) (string, error) {
		if n == "claude" {
			return own, nil
		}
		return nothingOnPATH(n)
	}}
	err := run(t.Context(), []string{"cli-install", "claude", "--cli-home", home, "--data-dir", t.TempDir()}, e)
	if domain.CodeOf(err) != protocol.InstallErrAlreadyInstalled || len(reg.Requests()) != 0 {
		t.Fatalf("%v, %v", err, reg.Requests())
	}
	if got, _ := os.ReadFile(own); !bytes.Equal(got, body) { //nolint:gosec // G304: the test's file
		t.Fatal("the owner's CLI changed")
	}
	if ents, _ := os.ReadDir(home); len(ents) != 0 {
		t.Fatalf("written to HOME: %v", ents)
	}
}

// cli.install as the daemon wires it: the agent takes it, anything else goes on; turned off, it is not even advertised.
func TestDaemonCLIInstall(t *testing.T) {
	t.Parallel()
	dir, logger := cliDir(t.TempDir()), slog.New(slog.DiscardHandler)
	a := cliInstallAgent(cliInstaller(dir, nothingOnPATH, source(vendors(t)), logger), t.TempDir(), logger)
	var passed []string
	next := app.CommandFunc(func(_ context.Context, c protocol.Command) error { passed = append(passed, c.Kind); return nil })
	h := withCLIInstall(t.Context(), a, next)
	body, _ := json.Marshal(protocol.CLIInstall{RequestID: "q1", CLI: "codex"})
	if err := errors.Join(h(t.Context(), protocol.Command{Kind: protocol.CommandCLIInstall, Body: body}),
		h(t.Context(), protocol.Command{Kind: protocol.CommandCancel})); err != nil {
		t.Fatal(err)
	}
	a.Wait()
	if st := a.State(); st == nil || st.Phase != protocol.InstallInstalled || st.Version != "0.200.0" {
		t.Fatalf("%+v", st)
	}
	if v, ok := dir.Release("codex"); !ok || v.String() != "0.200.0" || !slices.Equal(passed, []string{protocol.CommandCancel}) {
		t.Fatalf("%v %v, passed on %v", v, ok, passed)
	}
	if !slices.Contains(advertisedCommands(false, false, true), protocol.CommandCLIInstall) ||
		slices.Contains(advertisedCommands(true, true, false), protocol.CommandCLIInstall) {
		t.Fatal("cli.install is advertised exactly when it is on")
	}
	if err := protocol.ValidateCommands(advertisedCommands(true, true, true)); err != nil {
		t.Fatal(err)
	}
}

func TestCLIInstallFlag(t *testing.T) {
	t.Parallel()
	for v, want := range map[string]bool{"": true, "on": true, "off": false} {
		if got, err := cliInstallEnabled(v); err != nil || got != want {
			t.Errorf("%q: %v, %v", v, got, err)
		}
	}
	if _, err := cliInstallEnabled("no"); err == nil {
		t.Error("a typo must not leave it on")
	}
}

// The proxy of the runner's network profile is used; a profile that cannot be applied stops the install.
func TestCLISourceFollowsTheNetworkProfile(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "network", "config.json")
	if _, err := cliSource(file); err != nil {
		t.Fatalf("no profile yet: %v", err)
	}
	write := func(s string) {
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, []byte(s), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"{", `{"revision":1,"network":{"default":{"enforcement":"strict","dns":"proxy"}}}`} {
		write(bad)
		if _, err := cliSource(file); domain.CodeOf(err) != protocol.InstallErrNetworkProfile {
			t.Errorf("%s: %v", bad, err)
		}
	}
	write(`{"revision":1,"network":{"default":{"enforcement":"strict","dns":"proxy","proxy":{"scheme":"http","host":"127.0.0.1","port":1}}}}`)
	src, err := cliSource(file)
	if err != nil {
		t.Fatal(err)
	}
	spec, _ := domain.SpecOf("claude")
	if _, err := src.Latest(t.Context(), spec); domain.CodeOf(err) != protocol.InstallErrProxy { // nothing listens there
		t.Fatalf("not through the proxy: %v", err)
	}
}

func TestMusl(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		files []string
		want  bool
	}{
		"glibc":           {[]string{"lib64/ld-linux-x86-64.so.2"}, false},
		"alpine":          {[]string{"lib/ld-musl-x86_64.so.1"}, true},
		"glibc with musl": {[]string{"lib/ld-musl-x86_64.so.1", "lib/x86_64-linux-gnu/ld-linux-x86-64.so.2"}, false},
	} {
		root := t.TempDir()
		for _, f := range c.files {
			p := filepath.Join(root, f)
			if err := errors.Join(os.MkdirAll(filepath.Dir(p), 0o700), os.WriteFile(p, nil, 0o600)); err != nil {
				t.Fatal(err)
			}
		}
		if got := musl(root); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

// The Control Plane words its commands from constants of its own: they name this runner's directories and flags.
func TestPanelCommandsFitThisRunner(t *testing.T) {
	t.Parallel()
	for layout, dir := range map[string]string{protocol.LayoutUser: "~/" + domain.DirName, protocol.LayoutSystem: domain.Dir(protocol.SystemCLIHome)} {
		if c := runnersdomain.CLISignIn("claude", layout, true).Options[0].Commands[0]; !strings.HasSuffix(c, dir+"/bin/claude setup-token") {
			t.Errorf("%s: %s", layout, c)
		}
		m := runnersdomain.CLIInstallCommand("codex", layout, true)
		if !m.Exact || !strings.Contains(m.Command, protocol.UserRunnerBin[len(".local"):]+" cli-install codex") {
			t.Errorf("%s: %s", layout, m.Command)
		}
	}
	m := runnersdomain.CLIInstallCommand("codex", protocol.LayoutSystem, true).Command
	if !strings.Contains(m, " --cli-home "+protocol.SystemCLIHome) || !strings.HasSuffix(m, " --data-dir "+datadir.Default(0, "", "")) {
		t.Errorf("system: %s", m)
	}
}

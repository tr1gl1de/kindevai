package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/egress/adapters/configstore"
	egress "github.com/tr1gl1de/kindevai/internal/runner/egress/app"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/datadir"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
	sessionapp "github.com/tr1gl1de/kindevai/internal/runner/session/app"
	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// fakeBoxes stands in for nsbox (real namespaces are covered by its integration tests): a box "verifies" and runs
// the command it is given on the host, recording it, so the test sees exactly what the daemon asks the sandbox to run.
type fakeBoxes struct {
	supported bool
	mu        sync.Mutex
	opened    int
	argv      [][]string
	env       [][]string // of each command, as argv
	readOnly  []string   // of the last box
}

func (f *fakeBoxes) Open(_ context.Context, r egress.BoxRequest) (egress.Box, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened++
	f.readOnly = r.ReadOnly
	return &fakeBox{f: f}, nil
}

func (f *fakeBoxes) Support(context.Context) (bool, string) {
	if f.supported {
		return true, ""
	}
	return false, "unsupported here"
}

func (f *fakeBoxes) Reattach(context.Context, egress.BoxRequest, string) (egress.Box, error) {
	return nil, os.ErrNotExist
}

func (f *fakeBoxes) state() (int, [][]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opened, slices.Clone(f.argv)
}

type fakeBox struct{ f *fakeBoxes }

var _ sessionapp.Sandbox = (*fakeBox)(nil)

func (b *fakeBox) Command(argv, env []string, dir string) (*exec.Cmd, error) {
	b.f.mu.Lock()
	b.f.argv = append(b.f.argv, slices.Clone(argv))
	b.f.env = append(b.f.env, slices.Clone(env))
	b.f.mu.Unlock()
	cmd := exec.Command(argv[0], argv[1:]...) //nolint:gosec,noctx // the test binary as agent-exec
	cmd.Env, cmd.Dir = env, dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd, nil
}
func (b *fakeBox) Await(context.Context) error { return nil }
func (b *fakeBox) Cancel()                     {}
func (b *fakeBox) Release()                    {}
func (b *fakeBox) Endpoint() string            { return "" }
func (b *fakeBox) Profile() string             { return "fp" }
func (b *fakeBox) Fault() <-chan string        { return nil }
func (b *fakeBox) Summary() string             { return "" }

type wiringFixture struct {
	x      *sessionapp.Executor
	boxes  *fakeBoxes
	events func() ([]string, []protocol.Failure)
	ran    string // the file the fake CLI writes its arguments to
	data   string // the runner's data directory
	home   string // the CLI's HOME (the runner user's)
	// What the daemon wires further things with (the step tools, sdk_test.go).
	d      *datadir.Dir
	strict *egress.Sandboxes
	look   func(string) (string, error)
	bodies func(kind string) []json.RawMessage // the bodies of the attempt events of a kind
}

// newWiringFixture wires an executor exactly like the daemon (newExecutor + wireAgents) with a fake `claude` on
// PATH, a network configuration of the given enforcement, and fake sandboxes in place of nsbox.
func newWiringFixture(t *testing.T, enforcement string, supported bool) *wiringFixture {
	t.Helper()
	p := strictProfile()
	p.Enforcement = enforcement
	return newNetworkFixture(t, protocol.NetworkConfig{Default: p}, supported, nil, "cat >/dev/null")
}

// newNetworkFixture is newWiringFixture with the whole network configuration, the address the machine seems to have and
// the rest of the fake CLI's script.
func newNetworkFixture(t *testing.T, n protocol.NetworkConfig, supported bool, address func() string, script string) *wiringFixture {
	t.Helper()
	return newAgentFixture(t, sessiondomain.AgentClaude, n, supported, address, script)
}

// newAgentFixture is newNetworkFixture with a fake of the given CLI (claude or codex) on PATH.
func newAgentFixture(t *testing.T, agent string, n protocol.NetworkConfig, supported bool, address func() string, script string) *wiringFixture {
	t.Helper()
	d, err := datadir.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ch, closeSpool, err := commandChannel(d, logger)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable() // TestMain serves agent-exec
	if err != nil {
		t.Fatal(err)
	}
	bin, home := t.TempDir(), t.TempDir()
	ran := filepath.Join(t.TempDir(), agent+"-args")
	script = "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + ran + "\n" + script + "\n"
	if err := os.WriteFile(filepath.Join(bin, agent), []byte(script), 0o700); err != nil { //nolint:gosec // executable fake CLI
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".codex", "auth.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (configstore.File{Path: networkConfigPath(d)}).Save(
		protocol.ConfigUpdate{Network: n}); err != nil {
		t.Fatal(err)
	}
	strict := strictEgress(d, exe, logger)
	boxes := &fakeBoxes{supported: supported}
	strict.Boxes = boxes
	x := newExecutor(ch, d.Path(), exe, nil, logger)
	lookPath := func(name string) (string, error) {
		if name == agent {
			return filepath.Join(bin, name), nil
		}
		return "", exec.ErrNotFound
	}
	agents := cliAgents(home, lookPath)
	exits := exitCheck(agents, configstore.File{Path: networkConfigPath(d)}.Load, logger)
	exits.Poll, exits.Every, exits.Retry = 10*time.Millisecond, 10*time.Millisecond, time.Millisecond
	exits.Measure = func(_ context.Context, e egress.Exit) protocol.EgressRoute {
		if address == nil {
			t.Error("the address was measured")
			return protocol.EgressRoute{}
		}
		return protocol.EgressRoute{CLIs: e.CLIs, IPv4: address()}
	}
	wireAgents(x, d, agents, strict, exits, false)
	t.Cleanup(func() { x.KillAll(); x.Close(); closeSpool() })
	events := func() ([]string, []protocol.Failure) {
		evs, err := ch.Spool.Read(0, 1000, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		var kinds []string
		var fails []protocol.Failure
		for _, e := range evs {
			kinds = append(kinds, e.Kind)
			if e.Kind == protocol.EventFailed {
				var f protocol.Failure
				_ = json.Unmarshal(e.Body, &f)
				fails = append(fails, f)
			}
		}
		return kinds, fails
	}
	bodies := func(kind string) []json.RawMessage {
		evs, err := ch.Spool.Read(0, 1000, 1<<20)
		if err != nil {
			t.Fatal(err)
		}
		var out []json.RawMessage
		for _, e := range evs {
			if e.Kind == kind {
				out = append(out, e.Body)
			}
		}
		return out
	}
	return &wiringFixture{x: x, boxes: boxes, events: events, ran: ran, data: d.Path(), home: home, d: d, strict: strict,
		look: lookPath, bodies: bodies}
}

func cliAssign(bypass bool) sessiondomain.Assignment {
	return sessiondomain.Assignment{Step: "S1", Fence: 1, Execution: "E1", Task: "T1", Project: "P1",
		Repository: "acme/app", Adapter: sessiondomain.AgentClaude, Prompt: "Fix the bug", Model: "sonnet",
		Role: sessiondomain.RoleImplementer, BypassPermissions: bypass} // KIN-479: only an implementer may ask for the bypass
}

func (f *wiringFixture) waitEnd(t *testing.T) ([]string, []protocol.Failure) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		kinds, fails := f.events()
		if slices.Contains(kinds, protocol.EventCompleted) || slices.Contains(kinds, protocol.EventFailed) {
			return kinds, fails
		}
		if time.Now().After(deadline) {
			t.Fatalf("the attempt did not end: %v", kinds)
		}
		time.Sleep(20 * time.Millisecond) // polling with a deadline
	}
}

// KIN-101: a real execution.assign for claude under a strict profile runs the CLI only through the sandbox's
// command (`agent-exec … -- claude …` handed to the sandbox helper), and only there with the permission bypass.
func TestStrictCLIAttemptRunsOnlyInsideTheSandbox(t *testing.T) {
	t.Parallel()
	f := newWiringFixture(t, "strict", true)
	if err := f.x.Assign(t.Context(), cliAssign(true)); err != nil {
		t.Fatal(err)
	}
	kinds, _ := f.waitEnd(t)
	opened, argv := f.boxes.state()
	if opened != 1 || len(argv) != 1 {
		t.Fatalf("sandboxes opened %d, commands %v (events %v)", opened, argv, kinds)
	}
	cmd := argv[0]
	sep := slices.Index(cmd, "--")
	if !slices.Contains(cmd, "agent-exec") || sep < 0 || filepath.Base(cmd[sep+1]) != "claude" ||
		!slices.Contains(cmd[sep+1:], "--dangerously-skip-permissions") {
		t.Fatalf("sandbox command %q", cmd)
	}
	b, err := os.ReadFile(f.ran)
	if err != nil || !strings.Contains(string(b), "--dangerously-skip-permissions") {
		t.Fatalf("the CLI did not run through the sandbox with the bypass: %q, %v", b, err)
	}
}

// KIN-101: strict, but this runner cannot verify a sandbox: nothing is launched, the step waits for the network.
func TestStrictCLIAttemptWithoutASandboxNeverStarts(t *testing.T) {
	t.Parallel()
	f := newWiringFixture(t, "strict", false)
	if err := f.x.Assign(t.Context(), cliAssign(false)); err != nil {
		t.Fatal(err)
	}
	_, fails := f.waitEnd(t)
	if len(fails) != 1 || fails[0].Code != protocol.FailureNetwork {
		t.Fatalf("failures %+v, want code network", fails)
	}
	if opened, argv := f.boxes.state(); opened != 0 || len(argv) != 0 {
		t.Fatalf("sandboxes opened %d, commands %v", opened, argv)
	}
	if _, err := os.Stat(f.ran); !os.IsNotExist(err) {
		t.Fatalf("the CLI ran without its strict egress sandbox: %v", err)
	}
}

// KIN-513: the owner's bypass runs without a strict sandbox too (the sandbox is an optional extra): the CLI starts on
// the host, no sandbox is opened.
func TestBypassOutsideTheSandboxRuns(t *testing.T) {
	t.Parallel()
	f := newWiringFixture(t, "monitor", true)
	if err := f.x.Assign(t.Context(), cliAssign(true)); err != nil {
		t.Fatal(err)
	}
	_, fails := f.waitEnd(t)
	for _, fl := range fails {
		if strings.Contains(fl.Reason, "permission bypass refused") || fl.Code == protocol.FailureNetwork {
			t.Fatalf("the bypass was refused: %+v", fails)
		}
	}
	if opened, _ := f.boxes.state(); opened != 0 {
		t.Fatalf("sandboxes opened %d", opened)
	}
	if _, err := os.Stat(f.ran); err != nil {
		t.Fatalf("the CLI did not run: %v", err)
	}
}

func strictProfile() protocol.NetworkProfile {
	return protocol.NetworkProfile{Enforcement: "strict", DNS: "proxy", Proxy: &protocol.NetworkProxy{Scheme: "socks5",
		Host: "proxy.example", Port: 1080, Username: "u", Password: "p@ss"}, DiagnosticURL: "https://ip.example"}
}

// checked is a network configuration outside strict egress with the IPv4 check in mode check.
func checked(check string) protocol.NetworkConfig {
	return protocol.NetworkConfig{IPCheck: check, Default: protocol.NetworkProfile{Enforcement: "off", DNS: "system",
		RequireIPv4: []string{"203.0.113.7"}}}
}

// KIN-289 AC 2: outside strict egress a CLI starts only from the confirmed address; otherwise the step waits for the
// network, with a reason that names no address.
func TestCLIAttemptNeedsTheConfirmedAddress(t *testing.T) {
	t.Parallel()
	project := checked(protocol.IPCheckOn)
	project.Scoped = []protocol.ScopedNetworkProfile{{Project: "P1", Profile: protocol.NetworkProfile{Enforcement: "off",
		RequireIPv4: []string{"203.0.113.7", "198.51.100.1"}}}}
	for name, c := range map[string]struct {
		n    protocol.NetworkConfig
		ip   string
		code string // "" the CLI ran
	}{
		"confirmed":                {checked(protocol.IPCheckOn), "203.0.113.7", ""},
		"VPN off":                  {checked(protocol.IPCheckOn), "198.51.100.1", protocol.EgressIPMismatch},
		"unknown address":          {checked(protocol.IPCheckOn), "", protocol.EgressIPUnverified},
		"undecided":                {checked(protocol.IPCheckUndecided), "203.0.113.7", protocol.EgressUndecided},
		"a mode from the future":   {checked("paranoid"), "203.0.113.7", protocol.EgressUndecided},
		"project cannot weaken it": {project, "198.51.100.1", protocol.EgressIPMismatch},
		"skipped":                  {checked(protocol.IPCheckSkip), "198.51.100.1", ""},
		"older Control Plane":      {checked(""), "198.51.100.1", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newNetworkFixture(t, c.n, false, func() string { return c.ip }, "cat >/dev/null")
			if err := f.x.Assign(t.Context(), cliAssign(false)); err != nil {
				t.Fatal(err)
			}
			_, fails := f.waitEnd(t)
			_, err := os.Stat(f.ran)
			if c.code == "" {
				if err != nil {
					t.Fatalf("the CLI did not run: %+v", fails)
				}
				return
			}
			if err == nil {
				t.Fatal("the CLI ran")
			}
			if len(fails) != 1 || fails[0].Code != protocol.FailureNetwork || !strings.Contains(fails[0].Reason, c.code) ||
				strings.Contains(fails[0].Reason, "198.51.100.1") || strings.Contains(fails[0].Reason, "203.0.113.7") {
				t.Fatalf("failures %+v", fails)
			}
		})
	}
}

// KIN-289 AC 3: a VPN dropped while the CLI runs stops it, and the step waits for the network.
func TestCLIAttemptStopsWhenTheAddressChanges(t *testing.T) {
	t.Parallel()
	var dropped atomic.Bool
	f := newNetworkFixture(t, checked(protocol.IPCheckOn), false, func() string {
		if dropped.Load() {
			return "198.51.100.1"
		}
		return "203.0.113.7"
	}, "exec sleep 60")
	if err := f.x.Assign(t.Context(), cliAssign(false)); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(f.ran); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the CLI did not start")
		}
	}
	dropped.Store(true)
	_, fails := f.waitEnd(t)
	if len(fails) != 1 || fails[0].Code != protocol.FailureNetwork || !strings.Contains(fails[0].Reason, protocol.EgressIPMismatch) {
		t.Fatalf("failures %+v", fails)
	}
}

// KIN-289: strict egress compares the address behind its proxy, so a checked runner needs one in the profile.
func TestStrictCLIAttemptNeedsADecisionAndAnAddress(t *testing.T) {
	t.Parallel()
	with := func(check, ip string) protocol.NetworkConfig {
		p := strictProfile()
		p.ExpectedIPv4 = ip
		return protocol.NetworkConfig{Default: p, IPCheck: check}
	}
	for name, c := range map[string]struct {
		n    protocol.NetworkConfig
		runs bool
	}{
		"checked with an address": {with(protocol.IPCheckOn, "203.0.113.7"), true},
		"checked without one":     {with(protocol.IPCheckOn, ""), false},
		"undecided":               {with(protocol.IPCheckUndecided, "203.0.113.7"), false},
		"skipped":                 {with(protocol.IPCheckSkip, ""), true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newNetworkFixture(t, c.n, true, nil, "cat >/dev/null")
			if err := f.x.Assign(t.Context(), cliAssign(false)); err != nil {
				t.Fatal(err)
			}
			_, fails := f.waitEnd(t)
			if opened, _ := f.boxes.state(); (opened == 1) != c.runs {
				t.Fatalf("sandboxes %d, failures %+v", opened, fails)
			}
		})
	}
}

// KIN-418: chat turns look for their task's session in the store and the CLIs' homes.
func TestChatTurnsCanResumeSessions(t *testing.T) {
	t.Parallel()
	f := newWiringFixture(t, "off", false)
	r, ok := f.x.Resumable.(*cliagent.Resume)
	if !ok || r.Store == nil || r.Agents == nil || !strings.HasPrefix(r.Index, f.data) {
		t.Fatalf("Resumable = %#v", f.x.Resumable)
	}
}

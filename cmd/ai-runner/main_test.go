package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/secfile"
	sdkfind "github.com/tr1gl1de/kindevai/internal/runner/sdkfind/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/gitcli"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnershttp "github.com/tr1gl1de/kindevai/internal/runners/adapters/httpapi"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runnersdomain "github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// controlPlane serves the real runners API of the Control Plane over httptest and issues enrollment tokens.
type controlPlane struct {
	url  string
	svc  *runnersapp.Service
	hub  *runnersapp.Hub
	tel  *runnersapp.Telemetry
	clis *runnersapp.CLIStatuses // KIN-281
}

func newControlPlane(t *testing.T) *controlPlane {
	t.Helper()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(t.Context(),
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('owner1', 'owner', 'h', 'owner', 'x')"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(t.Context(),
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')"); err != nil {
		t.Fatal(err)
	}
	hub := runnersapp.NewHub()
	svc := &runnersapp.Service{Repo: runnersdb.New(d), Projects: projectsStub{}, Tx: db.Transactor{DB: d},
		Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Rand: rand.Reader, Now: time.Now, NewID: rand.Text,
		Sessions: hub}
	mux := http.NewServeMux()
	(&runnershttp.Handler{Service: svc,
		Limiter: ratelimit.New(ratelimit.Config{Burst: 100, Every: time.Minute, MaxKeys: 10}, time.Now)}).Register(mux)
	tel := &runnersapp.Telemetry{Repo: runnersdb.New(d), Runners: runnersdb.New(d), Tx: db.Transactor{DB: d},
		Outbox: messaging.NewOutbox(d, messaging.Config{}), Now: time.Now}
	clis := &runnersapp.CLIStatuses{Now: time.Now}
	messages := runnersgw.TelemetryMessages(tel, time.Now, nil)
	maps.Copy(messages, runnersgw.CLIStatusMessages(clis, nil, nil))
	(&runnersgw.Handler{Gateway: &runnersapp.Gateway{Runners: runnersdb.New(d), Hub: hub, Rand: rand.Reader, Now: time.Now,
		NewID: rand.Text}, Messages: messages}).Register(mux)
	ts := httptest.NewServer(mux)
	t.Cleanup(func() { hub.Shutdown(); ts.Close() })
	return &controlPlane{url: ts.URL, svc: svc, hub: hub, tel: tel, clis: clis}
}

type projectsStub struct{}

func (projectsStub) Lookup(_ context.Context, id string) (runnersapp.ProjectRef, error) {
	return runnersapp.ProjectRef{ID: id, Name: id}, nil
}

var owner = auth.Principal{UserID: "owner1", Login: "owner", Owner: true}

func (c *controlPlane) token(t *testing.T) string {
	t.Helper()
	_, plain, err := c.svc.CreateToken(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	return plain
}

// TestMain lets the test binary stand in for ai-runner when the daemon re-executes os.Executable() as one of its
// helpers (KIN-87): without it, e.g. the strict-egress self-test's `sandbox-exec` ran this whole test suite nested in
// the sandbox, and the first capabilities report waited for it — long enough under load to fail the telemetry wait.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && slices.Contains(helperCommands, os.Args[1]) {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// helperCommands are the subcommands the daemon starts from its own binary, never typed by users.
var helperCommands = []string{"mock-agent", "agent-exec", "sandbox-exec", gitcli.HelperCommand}

type result struct {
	err            error
	stdout, stderr string
}

// syncBuffer is a log sink safe for concurrent use: a daemon's detached probe may still log after run returns.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// cli runs the command like main does, with the given stdin and data dir defaulting to dataDir.
func cli(ctx context.Context, dataDir, stdin string, prompt func(string) (string, error), args ...string) result {
	var out, errOut syncBuffer
	err := run(ctx, args, &env{stdin: strings.NewReader(stdin), stdout: &out, stderr: &errOut, readSecret: prompt,
		defaultDataDir: dataDir, hostname: func() (string, error) { return "test-box", nil }})
	return result{err: err, stdout: out.String(), stderr: errOut.String()}
}

var fingerprintRe = func(s string) string {
	i := strings.Index(s, "SHA256:")
	if i < 0 {
		return ""
	}
	return strings.Fields(s[i:])[0]
}

// AC: `enroll --server` against the Control Plane: reads the token from stdin, registers the runner as pending
// and prints the fingerprint the Owner compares on the runner's card.
func TestEnrollAgainstControlPlane(t *testing.T) {
	t.Parallel()
	cp := newControlPlane(t)
	dataDir := filepath.Join(t.TempDir(), "runner-data")
	tok := cp.token(t)

	r := cli(t.Context(), dataDir, tok+"\n", nil, "enroll", "--server", cp.url)
	if r.err != nil {
		t.Fatalf("enroll: %v\n%s", r.err, r.stderr)
	}
	fp := fingerprintRe(r.stdout)
	runners, err := cp.svc.List(t.Context(), owner)
	if err != nil || len(runners) != 1 {
		t.Fatalf("runners = %d, %v", len(runners), err)
	}
	got := runners[0].Runner
	if fp == "" || got.Fingerprint != fp || string(got.Status) != "pending" || got.Metadata.Hostname != "test-box" {
		t.Fatalf("stdout %q; server has %+v", r.stdout, got)
	}
	if strings.Contains(r.stdout+r.stderr, tok) {
		t.Fatal("token echoed")
	}
	for _, p := range []string{filepath.Join(dataDir, "keys", "ed25519.pem"), filepath.Join(dataDir, "config.json")} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v %v", p, st.Mode(), err)
		}
	}

	// A retry with the same token (e.g. after a dropped response) is idempotent and keeps the key.
	r = cli(t.Context(), dataDir, tok, nil, "enroll", "--server", cp.url)
	if r.err != nil || fingerprintRe(r.stdout) != fp {
		t.Fatalf("retry: %v %q", r.err, r.stdout)
	}
	// A second token cannot enroll the same key again.
	r = cli(t.Context(), dataDir, cp.token(t), nil, "enroll", "--server", cp.url)
	if !errors.Is(r.err, domain.ErrKeyEnrolled) || !strings.Contains(r.err.Error(), "ed25519.pem") {
		t.Fatalf("second token: %v", r.err)
	}

	r = cli(t.Context(), dataDir, "", nil, "fingerprint")
	if r.err != nil || strings.TrimSpace(r.stdout) != fp {
		t.Fatalf("fingerprint = %q, %v", r.stdout, r.err)
	}
}

func TestEnrollErrorsFromControlPlane(t *testing.T) {
	t.Parallel()
	cp := newControlPlane(t)
	r := cli(t.Context(), t.TempDir(), "not-a-real-token", nil, "enroll", "--server", cp.url)
	if !errors.Is(r.err, domain.ErrTokenInvalid) {
		t.Fatalf("err = %v", r.err)
	}
}

// AC: the token is never accepted from argv (it would land in shell history and the process list).
func TestEnrollRefusesTokenInArguments(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(ts.Close)
	for _, args := range [][]string{
		{"enroll", "--server", ts.URL, "--token", "abc"},
		{"enroll", "--server", ts.URL, "--token=abc"},
		{"enroll", "--server", ts.URL, "abc"},
	} {
		r := cli(t.Context(), t.TempDir(), "tok", nil, args...)
		if r.err == nil || strings.Contains(r.err.Error()+r.stderr, "abc") {
			t.Errorf("%v: err = %v, stderr %q", args, r.err, r.stderr)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("Control Plane called")
	}
}

// A fake Control Plane that echoes a valid registration for any key.
func echoServer(t *testing.T, gotToken *atomic.Value) string {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in protocol.EnrollRequest
		_ = json.NewDecoder(r.Body).Decode(&in)
		gotToken.Store(in.Token)
		raw, _ := base64.StdEncoding.DecodeString(in.PublicKey)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(protocol.EnrollResult{RunnerID: "r1", Status: "pending", Fingerprint: domain.FingerprintOf(raw)})
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

func TestEnrollTokenFile(t *testing.T) {
	t.Parallel()
	var got atomic.Value
	url := echoServer(t, &got)
	dir := t.TempDir()
	tf := filepath.Join(dir, "token")
	if err := os.WriteFile(tf, []byte("file-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := cli(t.Context(), filepath.Join(dir, "data"), "stdin-token", nil, "enroll", "--server", url, "--token-file", tf)
	if r.err != nil || got.Load() != "file-token" {
		t.Fatalf("err = %v, token %v", r.err, got.Load())
	}
	// A token file others can read is refused.
	if err := os.Chmod(tf, 0o644); err != nil {
		t.Fatal(err)
	}
	r = cli(t.Context(), filepath.Join(dir, "data2"), "", nil, "enroll", "--server", url, "--token-file", tf)
	if !errors.Is(r.err, secfile.ErrInsecure) {
		t.Fatalf("err = %v", r.err)
	}
}

// On a terminal the token is read through the no-echo prompt, never from the visible stdin.
func TestEnrollPromptsOnTerminal(t *testing.T) {
	t.Parallel()
	var got atomic.Value
	url := echoServer(t, &got)
	var asked string
	prompt := func(p string) (string, error) { asked = p; return "typed-token", nil }
	r := cli(t.Context(), filepath.Join(t.TempDir(), "d"), "", prompt, "enroll", "--server", url)
	if r.err != nil || got.Load() != "typed-token" || !strings.Contains(asked, "token") {
		t.Fatalf("err = %v, token %v, prompt %q", r.err, got.Load(), asked)
	}
}

// AC: plain http:// only for loopback; nothing is created or asked before the URL is accepted.
func TestEnrollRejectsRemotePlainHTTP(t *testing.T) {
	t.Parallel()
	dataDir := filepath.Join(t.TempDir(), "d")
	asked := false
	prompt := func(string) (string, error) { asked = true; return "t", nil }
	r := cli(t.Context(), dataDir, "", prompt, "enroll", "--server", "http://10.1.2.3:8080")
	if !errors.Is(r.err, domain.ErrPlainHTTP) || asked {
		t.Fatalf("err = %v, asked = %v", r.err, asked)
	}
	if _, err := os.Stat(dataDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("data dir created")
	}
	if r := cli(t.Context(), dataDir, "t", nil, "enroll"); r.err == nil || !strings.Contains(r.err.Error(), "--server") {
		t.Fatalf("missing --server: %v", r.err)
	}
}

func TestRunNeedsEnrollment(t *testing.T) {
	t.Parallel()
	r := cli(t.Context(), t.TempDir(), "", nil, "run")
	if !errors.Is(r.err, domain.ErrNotEnrolled) {
		t.Fatalf("err = %v", r.err)
	}
	if exitCode(r.err) != exitConfig || exitCode(errors.New("network down")) != 1 {
		t.Fatal("not-enrolled must exit with EX_CONFIG so services stop restarting")
	}
	if r := cli(t.Context(), t.TempDir(), "", nil, "fingerprint"); r.err == nil {
		t.Fatal("fingerprint without a key succeeded")
	}
}

// AC: the daemon refuses to start with a key other users can read.
func TestRunWithEnrolledKey(t *testing.T) {
	t.Parallel()
	var got atomic.Value
	url := echoServer(t, &got)
	dataDir := filepath.Join(t.TempDir(), "d")
	if r := cli(t.Context(), dataDir, "tok", nil, "enroll", "--server", url); r.err != nil {
		t.Fatal(r.err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // the stub returns once shut down
	if r := cli(ctx, dataDir, "", nil, "run"); r.err != nil || !strings.Contains(r.stderr, "r1") {
		t.Fatalf("run = %v, %q", r.err, r.stderr)
	}
	key := filepath.Join(dataDir, "keys", "ed25519.pem")
	if err := os.Chmod(key, 0o640); err != nil {
		t.Fatal(err)
	}
	if r := cli(ctx, dataDir, "", nil, "run"); !errors.Is(r.err, secfile.ErrInsecure) {
		t.Fatalf("run with group-readable key: %v", r.err)
	}
}

func TestVersionAndUsage(t *testing.T) {
	t.Parallel()
	if r := cli(t.Context(), "", "", nil, "version"); r.err != nil || !strings.Contains(r.stdout, "ai-runner") {
		t.Fatalf("version = %q, %v", r.stdout, r.err)
	}
	if r := cli(t.Context(), "", "", nil); r.err == nil || !strings.Contains(r.stderr, "enroll") {
		t.Fatalf("no command: %v %q", r.err, r.stderr)
	}
	if r := cli(t.Context(), "", "", nil, "bogus"); r.err == nil {
		t.Fatal("unknown command accepted")
	}
	// KIN-102: the standalone CLI sandbox launcher is gone; a CLI runs only as the command of the daemon's sandbox.
	if r := cli(t.Context(), "", "", nil, "sandbox-run"); r.err == nil || !strings.Contains(r.err.Error(), "unknown command") {
		t.Fatalf("sandbox-run: %v", r.err)
	}
}

// AC: service templates for systemd (Linux/WSL2) and launchd (macOS) run the daemon with an explicit data dir.
func TestServiceTemplates(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"kindevai-runner.service", "kindevai-runner-user.service", "io.kindevai.runner.plist"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "deploy", "runner", name))
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		if !strings.Contains(s, "ai-runner") || !strings.Contains(s, "run") || !strings.Contains(s, "--data-dir") {
			t.Errorf("%s does not start `ai-runner run --data-dir`", name)
		}
		if strings.HasSuffix(name, ".plist") {
			dec := xml.NewDecoder(bytes.NewReader(b))
			for {
				if _, err := dec.Token(); errors.Is(err, io.EOF) {
					break
				} else if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
			}
		} else if !strings.Contains(s, "UMask=0077") || !strings.Contains(s, "NoNewPrivileges=yes") ||
			!strings.Contains(s, "RestartPreventExitStatus=78") {
			t.Errorf("%s lacks hardening", name)
		}
	}
}

// AC: `ai-runner run` keeps an authenticated connection once the runner is approved, and revocation closes the session and stops the daemon with EX_CONFIG.
func TestRunConnectsAfterApprovalAndStopsWhenRevoked(t *testing.T) {
	t.Parallel()
	cp := newControlPlane(t)
	dataDir := filepath.Join(t.TempDir(), "d")
	r := cli(t.Context(), dataDir, cp.token(t), nil, "enroll", "--server", cp.url)
	if r.err != nil {
		t.Fatal(r.err)
	}
	runners, err := cp.svc.List(t.Context(), owner)
	if err != nil || len(runners) != 1 {
		t.Fatalf("runners %v %v", runners, err)
	}
	id := runners[0].Runner.ID
	done := make(chan result, 1)
	// Fake AI CLIs (KIN-281): the host's own are never run.
	home, machine := t.TempDir(), t.TempDir()
	look := func(name string) (string, error) {
		if name != "claude" {
			return "", exec.ErrNotFound
		}
		return filepath.Abs("../../internal/runner/session/adapters/cliagent/testdata/status/claude")
	}
	go func() {
		var out, errOut syncBuffer
		err := run(t.Context(), []string{"run", "--cli-home", home}, &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errOut,
			defaultDataDir: dataDir, hostname: func() (string, error) { return "test-box", nil }, lookPath: look,
			machine: &sdkfind.Layout{GOOS: "linux", FSRoot: machine}}) // no step tool of the host is found or run
		done <- result{err: err, stdout: out.String(), stderr: errOut.String()}
	}()

	// Bounded by the test binary's deadline (go test -timeout), not a fixed one: a loaded machine is slow, not
	// broken. The margin leaves time to report which wait failed, with the daemon's log, before the binary panics.
	wait := t.Context()
	if dl, ok := t.Deadline(); ok {
		var cancel context.CancelFunc
		wait, cancel = context.WithDeadline(wait, dl.Add(-10*time.Second))
		defer cancel()
	}
	waitUntil := func(what string, cond func() bool) {
		t.Helper()
		tick := time.NewTicker(10 * time.Millisecond)
		defer tick.Stop()
		for !cond() {
			select {
			case r := <-done:
				t.Fatalf("daemon exited while waiting for %s: %v\n%s", what, r.err, r.stderr)
			case <-wait.Done():
				t.Fatalf("timed out waiting for %s", what)
			case <-tick.C:
			}
		}
	}
	if _, err := cp.svc.Approve(t.Context(), owner, id, []string{"p1"}); err != nil {
		t.Fatal(err)
	}
	waitUntil("the runner to connect", func() bool { return cp.hub.Online(id) })
	// KIN-20: the connected runner reports heartbeat, capabilities and storage.
	waitUntil("the runner's telemetry", func() bool {
		p, err := cp.tel.Presence(t.Context())
		if err != nil || p[id].Availability != runnersdomain.AvailabilityOnline || p[id].Capabilities == nil {
			return false
		}
		ov, err := cp.tel.Overview(t.Context(), owner)
		return err == nil && slices.ContainsFunc(ov.Machines, func(m runnersapp.MachineOverview) bool {
			return m.ID == id && slices.ContainsFunc(m.Volumes, func(v runnersapp.VolumeOverview) bool {
				return v.Role == runnersdomain.RoleWorkspaces
			})
		})
	})
	// KIN-281: it also reports the AI CLIs' sign-in status.
	waitUntil("the CLIs' sign-in status", func() bool { _, ok := cp.clis.Latest(id); return ok })
	if r, _ := cp.clis.Latest(id); !slices.Equal(r.Status.CLIs, []protocol.CLIState{
		{Name: "claude", Installed: true, Version: "2.1.346 (Claude Code)", Login: protocol.LoginSignedOut},
		{Name: "codex", Login: protocol.LoginUnknown}}) || r.Status.Layout != protocol.LayoutCustom {
		t.Fatalf("CLI status %+v", r.Status)
	}
	if _, err := cp.svc.Revoke(t.Context(), owner, id); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if !errors.Is(r.err, domain.ErrRunnerRevoked) || exitCode(r.err) != exitConfig {
			t.Fatalf("run = %v (exit %d)\n%s", r.err, exitCode(r.err), r.stderr)
		}
	case <-wait.Done():
		t.Fatal("daemon did not stop after revocation")
	}
}

// KIN-64: a restart or stop of the runner service stops only the daemon; the attempts' process groups keep running
// and the next start adopts them (systemd KillMode=process, launchd AbandonProcessGroup).
func TestServiceTemplatesLeaveAttemptsRunning(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"kindevai-runner.service":      "\nKillMode=process\n",
		"kindevai-runner-user.service": "\nKillMode=process\n",
		"io.kindevai.runner.plist":     "<key>AbandonProcessGroup</key>\n  <true/>",
	} {
		b, err := os.ReadFile(filepath.Join("..", "..", "deploy", "runner", name))
		if err != nil {
			t.Fatal(err)
		}
		if s := string(b); !strings.Contains(s, want) || strings.Contains(s, "KillMode=mixed") ||
			strings.Contains(s, "KillMode=control-group") {
			t.Errorf("%s: want %q and no cgroup-wide kill", name, strings.TrimSpace(want))
		}
	}
}

// KIN-210: the unit SSH provisioning writes starts the runner with --ci-workloads, so the flag must be accepted.
func TestRunAcceptsCIWorkloads(t *testing.T) {
	t.Parallel()
	r := cli(t.Context(), t.TempDir(), "", nil, "run", "--ci-workloads")
	if !errors.Is(r.err, domain.ErrNotEnrolled) {
		t.Fatalf("err = %v, want the not-enrolled error (the flag parsed)", r.err)
	}
}

// KIN-437: --agent-hooks and --agent-mcp default from the environment; only a clear "on" turns them on.
func TestBoolWord(t *testing.T) {
	t.Parallel()
	for v, want := range map[string]bool{"1": true, "true": true, " YES ": true, "on": true, "": false, "0": false,
		"off": false, "maybe": false} {
		if got := boolWord(v); got != want {
			t.Errorf("boolWord(%q) = %v", v, got)
		}
	}
}

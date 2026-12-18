package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/datadir"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/diskusage"
	"github.com/tr1gl1de/kindevai/internal/platform/nettest"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/adapters/controlplane"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/adapters/probe"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/adapters/spool"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	conndomain "github.com/tr1gl1de/kindevai/internal/runner/connection/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/journal"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/mockagent"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/process"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/spoolevents"
	sessionapp "github.com/tr1gl1de/kindevai/internal/runner/session/app"
	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnershttp "github.com/tr1gl1de/kindevai/internal/runners/adapters/httpapi"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	"github.com/tr1gl1de/kindevai/internal/server"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The test binary doubles as the mock agent child process (`ai-runner mock-agent`) and as `ai-runner agent-exec`.
func TestMain(m *testing.M) {
	if os.Getenv("KINDEV_TEST_MOCK_AGENT") == "1" {
		if len(os.Args) > 1 && os.Args[1] == "agent-exec" {
			os.Exit(cliagent.ExecMain(os.Args[2:], os.Stderr))
		}
		os.Exit(mockagent.Main(os.Args[1:], os.Stdout, os.Stderr))
	}
	code := m.Run()
	removeDemoTemplate()
	os.Exit(code)
}

// End-to-end mock execution (KIN-23): a real SQLite Control Plane wired like `serve` (workflow + approvals +
// runners gateway and channel + scheduler) and a runner built from the real ai-runner packages (connector, spool,
// executor, process launcher with the mock agent as a child process). Heartbeats and scheduler passes are
// shortened; leases keep the production length so that none runs out on its own under load (KIN-74: a CLAIMED
// lease is never renewed, and a short one expired before a slow -race start). A test that needs a lease to run out
// moves the workflow's clock past it (e2eClock.advance) instead of waiting. Every wait is bounded by e2eWait.
const (
	e2eLeaseTTL  = workflowapp.DefaultLeaseTTL
	e2eHeartbeat = 100 * time.Millisecond
	e2eSchedule  = 30 * time.Millisecond
	e2eWait      = 2 * time.Minute // generous: a passing test never waits this long, a loaded -race run may need it
)

// e2eClock is the Control Plane workflow's clock: real time plus an offset a test moves forward.
type e2eClock struct{ offset atomic.Int64 }

func (c *e2eClock) now() time.Time { return time.Now().Add(time.Duration(c.offset.Load())) }

// advance moves the clock past d: leases that end within d have run out at the scheduler's next pass.
func (c *e2eClock) advance(d time.Duration) { c.offset.Add(int64(d)) }

// e2eSlots bounds how many of these tests run at once: each mock agent re-executes the race-instrumented test
// binary, and running them all together starves the package's other start-up-time-bounded tests.
var e2eSlots = make(chan struct{}, 2)

func e2eSlot(t *testing.T) {
	t.Helper()
	select {
	case e2eSlots <- struct{}{}:
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
	t.Cleanup(func() { <-e2eSlots })
}

var ownerP = auth.Principal{UserID: "owner1", Login: "owner", Owner: true}

type controlPlane struct {
	dataDir   string
	addr      string
	inst      *bootstrap.Installation
	wf        *workflowapp.Service
	approvals *approvalsapp.Service
	hub       *runnersapp.Hub
	tel       *runnersapp.Telemetry
	clock     *e2eClock
	stop      func()
	channel   *runnersapp.Channel // chatCP: the runner channel (KIN-124 Prepare hooks)
}

// startCP runs the Control Plane on addr over dataDir: "127.0.0.1:0", or nettest.HoldAddr for one that restarts.
func startCP(t *testing.T, dataDir, addr string) *controlPlane {
	t.Helper()
	return startCPWith(t, dataDir, addr, nil)
}

// startCPWith is startCP with the repositories' checkout sources (KIN-29 worktrees; nil: none registered).
func startCPWith(t *testing.T, dataDir, addr string, sources checkoutSources) *controlPlane {
	t.Helper()
	return startCPWithClock(t, dataDir, addr, sources, &e2eClock{})
}

// startCPWithClock is startCPWith with the workflow on clock (a restarted Control Plane keeps its predecessor's).
func startCPWithClock(t *testing.T, dataDir, addr string, sources checkoutSources, clock *e2eClock) *controlPlane {
	t.Helper()
	return startCPTuned(t, dataDir, addr, sources, clock, slog.New(slog.DiscardHandler), nil)
}

// startCPTuned is startCPWithClock with a logger and further wiring before anything runs.
func startCPTuned(t *testing.T, dataDir, addr string, sources checkoutSources, clock *e2eClock, logger *slog.Logger,
	tune func(inst *bootstrap.Installation, wf *workflowapp.Service, gw *runnersgw.Handler, ch *runnersapp.Channel)) *controlPlane {
	t.Helper()
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	inst := bootstrapWhenUnlocked(t, ctx, dataDir)
	audit := newAudit(inst, logger)
	msg := newMessaging(inst, logger)
	hub := runnersapp.NewHub()
	tel := newTelemetry(inst, msg, logger)
	gh, _ := integrations.NewBaseURL(github.DefaultBaseURL)
	integ := newIntegrations(inst, msg, audit, gh, logger)
	apv := newApprovals(inst, msg, audit, integ, logger)
	apv.Workflow.LeaseTTL = e2eLeaseTTL
	apv.Workflow.Now = clock.now
	gateway := newRunnerGateway(inst, hub, tel, nil, nil, logger)
	channel := newRunnerChannel(inst, apv.Workflow, runners.DefaultRetention(), logger)
	channel.PollInterval = 20 * time.Millisecond
	attachRunnerChannel(gateway, channel)
	wireExecution(apv.Workflow, channel, gateway, tel, hub, logger)
	if apv.Workflow.StartAllReady || apv.Workflow.Touches == nil { // KIN-536: production plans starts in waves
		t.Fatalf("production wiring: StartAllReady=%v, Touches=%v", apv.Workflow.StartAllReady, apv.Workflow.Touches)
	}
	if sources != nil {
		attachCheckoutSource(channel, sources, runnerReads(inst))
	}
	attachScopeCheck(channel, apv.Approvals, apv.Workflow)
	if tune != nil {
		tune(inst, apv.Workflow, gateway, channel)
	}
	mux := http.NewServeMux()
	gateway.Register(mux)
	ln, err := nettest.Listen(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	srv.RegisterOnShutdown(hub.Shutdown)
	go func() { _ = srv.Serve(ln) }()
	stopScheduler := startScheduler(ctx, apv.Workflow, e2eSchedule, logger)
	cp := &controlPlane{dataDir: dataDir, addr: ln.Addr().String(), inst: inst, wf: apv.Workflow, approvals: apv.Approvals,
		hub: hub, tel: tel, clock: clock}
	var once sync.Once
	cp.stop = func() {
		once.Do(func() {
			stopScheduler()
			sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer scancel()
			_ = srv.Shutdown(sctx)
			_ = gateway.Wait(sctx)
			cancel()
			_ = inst.Close()
		})
	}
	t.Cleanup(cp.stop)
	return cp
}

// bootstrapWhenUnlocked opens the Control Plane over dataDir, waiting while the previous one's data directory lock
// is still held: the flock is shared by every child forked before the lock was dropped, until that child execs, and
// this test binary forks mock agents concurrently (only a test runs a Control Plane and runners in one process).
func bootstrapWhenUnlocked(t *testing.T, ctx context.Context, dataDir string) *bootstrap.Installation {
	t.Helper()
	seedDB(t, dataDir)
	deadline := time.Now().Add(e2eWait)
	for {
		inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: dataDir})
		if err == nil {
			return inst
		}
		if !errors.Is(err, datadir.ErrLocked) || time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// seed creates the Owner, projects p1 and p2 with one repository each and an enrolled runner approved for
// projects; it returns the runner id and key.
func (cp *controlPlane) seed(t *testing.T, projects ...string) (string, ed25519.PrivateKey) {
	t.Helper()
	ctx := t.Context()
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('owner1', 'owner', 'h', 'owner', '2026-11-25T00:00:00Z')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', '2026-11-25T00:00:00Z')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p2', 'beta', 'Beta', '2026-11-25T00:00:00Z')",
		"INSERT INTO project_repositories(id, project_id, owner, name, integration_branch, created_at, updated_at) VALUES ('r1', 'p1', 'acme', 'app', 'dev', '2026-11-25T00:00:00Z', '2026-11-25T00:00:00Z')",
		"INSERT INTO project_repositories(id, project_id, owner, name, integration_branch, created_at, updated_at) VALUES ('r2', 'p2', 'acme', 'other', 'dev', '2026-11-25T00:00:00Z', '2026-11-25T00:00:00Z')",
	} {
		if _, err := cp.inst.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	svc := cp.runners()
	_, tok, err := svc.CreateToken(ctx, ownerP)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	res, err := svc.Enroll(ctx, runnersapp.EnrollRequest{Token: tok, PublicKey: base64.StdEncoding.EncodeToString(pub),
		Hostname: "box", OS: "linux", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	if len(projects) > 0 {
		if _, err := svc.Approve(ctx, ownerP, res.Runner.ID, projects); err != nil {
			t.Fatal(err)
		}
	}
	return res.Runner.ID, priv
}

// runners is the runners management service wired like `serve` (disable/revoke close the session and end the
// runner's attempts, KIN-63).
func (cp *controlPlane) runners() *runnersapp.Service {
	svc := &runnersapp.Service{Repo: runnersdb.New(cp.inst.DB),
		Projects: runnerProjects{&projectsapp.Service{Repo: projectsdb.New(cp.inst.DB)}}, Tx: db.Transactor{DB: cp.inst.DB},
		Audit: &auditapp.Service{Repo: auditdb.New(cp.inst.DB), Now: time.Now}, Rand: rand.Reader, Now: time.Now, NewID: rand.Text,
		Sessions: cp.hub}
	h := &runnershttp.Handler{Service: svc}
	wireRunnerRelease([]server.Module{h}, cp.wf)
	return svc
}

// countingLauncher counts process launches (a second process for one attempt is the bug KIN-23 rules out).
type countingLauncher struct {
	sessionapp.Launcher
	n atomic.Int64
}

func (c *countingLauncher) Launch(ctx context.Context, s sessionapp.LaunchSpec) (sessionapp.Process, error) {
	c.n.Add(1)
	return c.Launcher.Launch(ctx, s)
}

type runner struct {
	dir      string
	id       string
	key      ed25519.PrivateKey
	launches *countingLauncher
	x        *sessionapp.Executor
	spool    *spool.Spool
	cancel   context.CancelFunc
	done     chan struct{}
	err      error // what the connector returned, once done is closed
}

// startRunner starts the runner daemon's parts over dir (a restart reuses dir): the executor recovers its journal,
// then the connector keeps the link to the Control Plane at addr.
func startRunner(t *testing.T, dir, addr, id string, key ed25519.PrivateKey, allow []string, launches *countingLauncher) *runner {
	t.Helper()
	return startRunnerWith(t, dir, addr, id, key, allow, launches, nil, 0)
}

// startRunnerWith is startRunner with attempt worktrees (KIN-29) and interim change reports every changesEvery
// (KIN-51; zero: only at the attempt's end).
func startRunnerWith(t *testing.T, dir, addr, id string, key ed25519.PrivateKey, allow []string, launches *countingLauncher,
	ws sessionapp.Workspaces, changesEvery time.Duration) *runner {
	t.Helper()
	return startRunnerTuned(t, dir, addr, id, key, allow, launches, ws, changesEvery, nil)
}

// startRunnerTuned is startRunnerWith with further wiring before the runner starts; tune returns more link handlers.
func startRunnerTuned(t *testing.T, dir, addr, id string, key ed25519.PrivateKey, allow []string, launches *countingLauncher,
	ws sessionapp.Workspaces, changesEvery time.Duration, tune func(x *sessionapp.Executor, ch *connapp.Channel) []connapp.LinkHandler) *runner {
	t.Helper()
	sp, err := spool.Open(spool.Config{Dir: filepath.Join(dir, "events")})
	if err != nil {
		t.Fatal(err)
	}
	ch := &connapp.Channel{Spool: sp, Cursor: spool.CursorFile{Path: filepath.Join(dir, "events", "commands.json")},
		AckTimeout: time.Second}
	if launches == nil {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		launches = &countingLauncher{Launcher: &process.Launcher{Program: exe, Env: []string{"KINDEV_TEST_MOCK_AGENT=1"},
			Poll: 20 * time.Millisecond}}
	}
	x := &sessionapp.Executor{Launcher: launches, Journal: journal.Dir{Path: filepath.Join(dir, "attempts")},
		Events: spoolevents.Events{Channel: ch}, Policy: sessiondomain.Policy{Projects: allow}, Grace: 300 * time.Millisecond,
		Workspaces: ws, ChangesEvery: changesEvery}
	ch.Commands, ch.Processes = x.Command, x
	handlers := []connapp.LinkHandler{ch, &connapp.Reporter{Probe: e2eProbe(dir), HeartbeatEvery: e2eHeartbeat}}
	if tune != nil {
		handlers = append(handlers, tune(x, ch)...)
	}
	if err := x.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	server, err := conndomain.ParseServerURL("http://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	ident, err := conndomain.NewIdentity(key)
	if err != nil {
		t.Fatal(err)
	}
	conn := &connapp.Connector{Dialer: controlplane.New(), MinBackoff: 20 * time.Millisecond, MaxBackoff: 100 * time.Millisecond,
		Handlers: handlers, Halt: x.StopAll}
	ctx, cancel := context.WithCancel(context.WithoutCancel(t.Context()))
	r := &runner{dir: dir, id: id, key: key, launches: launches, x: x, spool: sp, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(r.done)
		r.err = conn.Run(ctx, conndomain.Enrollment{Server: server, RunnerID: id}, ident)
	}()
	t.Cleanup(func() { r.disconnect(); x.KillAll(); _ = sp.Close() })
	return r
}

// e2eProbe reports the same machine wherever the test runs (KIN-175): git as the only tool, found without running
// any version command, and a roomy disk that is not WSL. The real probe made placement depend on the host — a full
// Windows drive under WSL2 is critical, so no step was ever placed — and spawned every CLI's --version.
func e2eProbe(dir string) *probe.Probe {
	p := probe.New(dir)
	p.LookPath = func(name string) (string, error) {
		if name == "git" {
			return "/usr/bin/git", nil
		}
		return "", exec.ErrNotFound
	}
	p.Run = func(context.Context, string, ...string) ([]byte, error) { return []byte("git version 2.0.0"), nil }
	p.IsWSL = func() bool { return false }
	p.Stat = func(string) (diskusage.Usage, error) {
		return diskusage.Usage{MountPoint: "/", TotalBytes: 100 << 30, AvailableBytes: 80 << 30, FreeBytes: 80 << 30}, nil
	}
	// What every runner of this version advertises (as nil did) and the task chat (KIN-420: chat turns end to end).
	p.Commands = append(protocol.LegacyCommands(), protocol.CapabilityChat)
	return p
}

// disconnect drops the link; the executor and its processes keep running.
func (r *runner) disconnect() { r.cancel(); <-r.done }

// restart stops the runner process (its attempts keep running) and starts a new one over the same data dir.
func (r *runner) restart(t *testing.T, addr string) *runner {
	t.Helper()
	r.disconnect()
	r.x.Close()
	_ = r.spool.Close()
	return startRunner(t, r.dir, addr, r.id, r.key, nil, r.launches)
}

// waitFor polls cond until it holds; it fails the test after e2eWait with cond's last reported state.
func waitFor(t *testing.T, what string, cond func() (bool, string)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), e2eWait)
	defer cancel()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		ok, state := cond()
		if ok {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %s; last state: %s", what, state)
		case <-tick.C:
		}
	}
}

func (cp *controlPlane) detail(t *testing.T, taskID string) workflowapp.TaskDetail {
	t.Helper()
	d, err := cp.wf.TaskDetail(t.Context(), ownerP, taskID)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func describe(d workflowapp.TaskDetail) string {
	s := string(d.Task.State) + " " + d.Task.Reason.Detail
	if d.Execution != nil {
		s += " exec=" + string(d.Execution.State)
		for _, st := range d.Execution.Steps {
			s += " step=" + string(st.State) + "/" + string(st.WaitReason)
			for _, a := range st.Attempts {
				s += " [" + string(a.State) + " " + a.Error + "]"
			}
		}
	}
	return s
}

func (cp *controlPlane) waitTask(t *testing.T, taskID string, ok func(workflowapp.TaskDetail) bool) workflowapp.TaskDetail {
	t.Helper()
	var d workflowapp.TaskDetail
	waitFor(t, "task "+taskID, func() (bool, string) {
		d = cp.detail(t, taskID)
		if ok(d) {
			return true, ""
		}
		state := describe(d)
		if d.Task.State == workflow.TaskBlocked && d.Task.BlockReason == workflow.WaitRunner {
			state += cp.describeRunners(t)
		}
		return false, state
	})
	return d
}

// describeRunners is the runners' side of a task waiting for a runner: session and heartbeat presence.
func (cp *controlPlane) describeRunners(t *testing.T) string {
	t.Helper()
	pres, err := cp.tel.Presence(t.Context())
	if err != nil {
		return " runners: " + err.Error()
	}
	s := " runners:"
	for id, p := range pres {
		s += fmt.Sprintf(" %s(session=%t %s heartbeat=%v tools=%v)", id, cp.hub.Online(id), p.Availability, p.LastHeartbeatAt,
			p.Capabilities != nil)
	}
	return s
}

func (cp *controlPlane) mockTask(t *testing.T, project, scenario string) string {
	t.Helper()
	task, err := cp.wf.CreateTaskAs(t.Context(), ownerP, workflowapp.ManualTask{ProjectID: project, Title: "Mock " + scenario})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cp.wf.RunMock(t.Context(), ownerP, task.ID, scenario); err != nil {
		t.Fatal(err)
	}
	return task.ID
}

func stepRunning(d workflowapp.TaskDetail) bool {
	return d.Execution != nil && d.Execution.Steps[0].State == workflow.StepRunning
}

// attemptDir is the working directory of the step's current attempt on the runner.
func attemptDir(r *runner, d workflowapp.TaskDetail) string {
	st := d.Execution.Steps[0]
	return filepath.Join(r.dir, "attempts", st.ID+"-"+strconv.FormatInt(st.Fence, 10))
}

func release(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, mockagent.ReleaseFile), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func succeeded(d workflowapp.TaskDetail) bool {
	return d.Task.State == workflow.TaskVerifying && d.Execution.State == workflow.ExecutionSucceeded
}

// task → mock plan (L1, READY without an approval) → scheduled to the approved runner → the mock agent runs as a
// child process → events and output reach the Control Plane → the task is VERIFYING. A failure is retried once
// with a new token; a second failure fails the task.
func TestMockExecutionEndToEnd(t *testing.T) {
	t.Parallel()
	e2eSlot(t)
	cp := startCP(t, newDataDir(t), "127.0.0.1:0")
	id, key := cp.seed(t, "p1")
	r := startRunner(t, t.TempDir(), cp.addr, id, key, nil, nil)

	ok := cp.mockTask(t, "p1", "success")
	d := cp.waitTask(t, ok, succeeded)
	if a := d.Execution.Steps[0].Attempts; len(a) != 1 || a[0].RunnerID != id || a[0].State != workflow.AttemptSucceeded {
		t.Fatalf("attempts %+v", a)
	}
	// KIN-25: the attempt's agent time comes from the runner's started/completed events, with the agent.
	if a := d.Execution.Steps[0].Attempts[0]; a.Agent != "mock" || a.WorkStart == nil || a.WorkEnd == nil {
		t.Fatalf("work period %+v", a)
	}
	if d.Time.Agent.Status != workflow.WorkComplete || !d.Time.Started || d.Time.Running {
		t.Fatalf("task time %+v", d.Time)
	}
	var output string
	waitFor(t, "output stored", func() (bool, string) {
		_ = cp.inst.DB.QueryRowContext(t.Context(), `SELECT COALESCE(group_concat(body, ''), '') FROM runner_attempt_events
			WHERE step_id = ? AND kind = 'execution.output'`, d.Execution.Steps[0].ID).Scan(&output)
		return strings.Contains(output, "mock agent: done"), output
	})

	flaky := cp.mockTask(t, "p1", "flaky")
	d = cp.waitTask(t, flaky, succeeded)
	if a := d.Execution.Steps[0].Attempts; len(a) != 2 || a[0].State != workflow.AttemptFailed ||
		!strings.Contains(a[0].Error, "exit status 1") || a[1].Fence != a[0].Fence+1 {
		t.Fatalf("flaky attempts %+v", a)
	}

	crash := cp.mockTask(t, "p1", "crash")
	d = cp.waitTask(t, crash, func(d workflowapp.TaskDetail) bool { return d.Task.State == workflow.TaskFailed })
	if a := d.Execution.Steps[0].Attempts; len(a) != 2 || !strings.Contains(a[1].Error, "signal") {
		t.Fatalf("crash attempts %+v", a)
	}
	if n := r.launches.n.Load(); n != 1+2+2 {
		t.Fatalf("%d processes launched", n)
	}
}

// Scheduling scope: a runner approved for another project gets nothing and the task is BLOCKED waiting for a
// runner; a PENDING runner gets nothing either. A runner approved for the project but whose own allowlist excludes
// it refuses the assignment itself (no process is started).
func TestSchedulingScopeAndRunnerSideCheck(t *testing.T) {
	t.Parallel()
	e2eSlot(t)
	cp := startCP(t, newDataDir(t), "127.0.0.1:0")
	other, otherKey := cp.seed(t, "p2")
	startRunner(t, t.TempDir(), cp.addr, other, otherKey, nil, nil)
	task := cp.mockTask(t, "p1", "success")
	d := cp.waitTask(t, task, func(d workflowapp.TaskDetail) bool {
		return d.Task.State == workflow.TaskBlocked && d.Task.BlockReason == workflow.WaitRunner
	})
	if d.Task.Reason.Detail != workflowapp.DetailNoRunner {
		t.Fatalf("blocked %+v", d.Task)
	}
	if _, err := cp.wf.CancelTaskAs(t.Context(), ownerP, task, "test over"); err != nil {
		t.Fatal(err)
	}

	cp2 := startCP(t, newDataDir(t), "127.0.0.1:0")
	id, key := cp2.seed(t, "p1")
	r := startRunner(t, t.TempDir(), cp2.addr, id, key, []string{"p2"}, nil) // the runner itself allows only p2
	task = cp2.mockTask(t, "p1", "success")
	d = cp2.waitTask(t, task, func(d workflowapp.TaskDetail) bool { return d.Task.State == workflow.TaskFailed })
	if a := d.Execution.Steps[0].Attempts; len(a) != 2 || !strings.Contains(a[0].Error, "not allowed on this runner") {
		t.Fatalf("attempts %+v", a)
	}
	if n := r.launches.n.Load(); n != 0 {
		t.Fatalf("%d processes launched for a refused project", n)
	}

	cp3 := startCP(t, newDataDir(t), "127.0.0.1:0")
	pending, pendingKey := cp3.seed(t) // enrolled, never approved: it cannot even connect
	startRunner(t, t.TempDir(), cp3.addr, pending, pendingKey, nil, nil)
	task = cp3.mockTask(t, "p1", "success")
	cp3.waitTask(t, task, func(d workflowapp.TaskDetail) bool { return d.Task.State == workflow.TaskBlocked })
}

// Cancelling the task stops the attempt's whole process group on the runner.
func TestCancelKillsTheProcessGroup(t *testing.T) {
	t.Parallel()
	e2eSlot(t)
	cp := startCP(t, newDataDir(t), "127.0.0.1:0")
	id, key := cp.seed(t, "p1")
	r := startRunner(t, t.TempDir(), cp.addr, id, key, nil, nil)
	task := cp.mockTask(t, "p1", "hang")
	cp.waitTask(t, task, stepRunning)
	var pid int
	waitFor(t, "process reported", func() (bool, string) {
		if a := r.x.Attempts(); len(a) == 1 {
			pid = a[0].PGID
		}
		return pid > 0, ""
	})
	if !process.Alive(pid, pid) {
		t.Fatal("process not alive")
	}
	if _, err := cp.wf.CancelTaskAs(t.Context(), ownerP, task, "stop it"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "process group gone", func() (bool, string) { return !process.Alive(pid, pid), "" })
	if d := cp.detail(t, task); d.Task.State != workflow.TaskCancelled || d.Execution.State != workflow.ExecutionCancelled {
		t.Fatalf("after cancel: %s", describe(d))
	}
	// KIN-25: the killed process's end, reported after the cancellation, closes its agent time.
	cp.waitTask(t, task, func(d workflowapp.TaskDetail) bool {
		return d.Time.Agent.Status == workflow.WorkComplete
	})
}

// Losing the runner: its lease runs out, the attempt is UNKNOWN and the task BLOCKED; nothing is started again
// until the runner reconciles. It comes back with the process alive: the attempt continues under the same token
// and completes. A runner restart adopts the live process from its journal (no second process).
func TestLostRunnerReconcilesWithoutASecondProcess(t *testing.T) {
	t.Parallel()
	e2eSlot(t)
	cp := startCP(t, newDataDir(t), "127.0.0.1:0")
	id, key := cp.seed(t, "p1")
	r := startRunner(t, t.TempDir(), cp.addr, id, key, nil, nil)
	task := cp.mockTask(t, "p1", "gate")
	d := cp.waitTask(t, task, stepRunning)
	fence := d.Execution.Steps[0].Fence

	r.disconnect()
	cp.clock.advance(2 * e2eLeaseTTL) // the lost runner's lease runs out
	d = cp.waitTask(t, task, func(d workflowapp.TaskDetail) bool {
		return d.Task.State == workflow.TaskBlocked && d.Execution.Steps[0].AttemptUnknown()
	})
	if d.Task.Reason.Detail != workflowapp.DetailRunnerLost {
		t.Fatalf("blocked: %s", describe(d))
	}
	time.Sleep(3 * e2eSchedule) // several scheduler passes: still nothing assigned
	if n := r.launches.n.Load(); n != 1 {
		t.Fatalf("%d processes launched while the attempt was unknown", n)
	}

	r = r.restart(t, cp.addr) // the runner process restarts and adopts the running agent
	d = cp.waitTask(t, task, func(d workflowapp.TaskDetail) bool {
		return d.Task.State == workflow.TaskRunning && stepRunning(d)
	})
	if st := d.Execution.Steps[0]; st.Fence != fence || len(st.Attempts) != 1 {
		t.Fatalf("after reconcile: %+v", st)
	}
	release(t, attemptDir(r, d))
	cp.waitTask(t, task, succeeded)
	if n := r.launches.n.Load(); n != 1 {
		t.Fatalf("%d processes launched in total", n)
	}
}

// A process that died while the runner was away is reconciled as gone: the attempt fails and is retried once.
func TestDeadProcessIsRetriedAfterReconcile(t *testing.T) {
	t.Parallel()
	e2eSlot(t)
	cp := startCP(t, newDataDir(t), "127.0.0.1:0")
	id, key := cp.seed(t, "p1")
	r := startRunner(t, t.TempDir(), cp.addr, id, key, nil, nil)
	task := cp.mockTask(t, "p1", "hang")
	cp.waitTask(t, task, stepRunning)
	r.disconnect()
	r.x.Close()
	r.x.KillAll() // the machine lost the process
	_ = r.spool.Close()
	cp.clock.advance(2 * e2eLeaseTTL) // the lost runner's lease runs out
	cp.waitTask(t, task, func(d workflowapp.TaskDetail) bool { return d.Execution.Steps[0].AttemptUnknown() })
	_ = os.RemoveAll(filepath.Join(r.dir, "attempts")) // and its journal (no result to report)
	startRunner(t, r.dir, cp.addr, id, key, nil, r.launches)
	d := cp.waitTask(t, task, func(d workflowapp.TaskDetail) bool {
		return len(d.Execution.Steps[0].Attempts) == 2 && stepRunning(d)
	})
	if a := d.Execution.Steps[0].Attempts[0]; a.State != workflow.AttemptFailed || !strings.Contains(a.Error, "process lost") {
		t.Fatalf("first attempt %+v", a)
	}
	if _, err := cp.wf.CancelTaskAs(t.Context(), ownerP, task, "done"); err != nil {
		t.Fatal(err)
	}
}

// Acceptance (KIN-118): a runner that stays offline past the grace period loses its attempt without any Owner
// action. When it comes back with the old process still alive, that process is cancelled (stale token) and the step
// runs again under a new token: never two processes of the step at once.
func TestOfflineRunnerLosesItsAttemptAfterTheGracePeriod(t *testing.T) {
	t.Parallel()
	e2eSlot(t)
	cp := startCP(t, newDataDir(t), "127.0.0.1:0")
	id, key := cp.seed(t, "p1")
	r := startRunner(t, t.TempDir(), cp.addr, id, key, nil, nil)
	task := cp.mockTask(t, "p1", "hang")
	first := cp.waitTask(t, task, stepRunning).Execution.Steps[0]
	pgid := runningPGID(t, r)

	r.disconnect()
	cp.clock.advance(2 * e2eLeaseTTL) // the lease is lost: UNKNOWN, kept for the grace period
	cp.waitTask(t, task, func(d workflowapp.TaskDetail) bool { return d.Execution.Steps[0].AttemptUnknown() })
	cp.clock.advance(workflowapp.DefaultOfflineRunnerGrace)
	d := cp.waitTask(t, task, func(d workflowapp.TaskDetail) bool {
		return d.Execution.Steps[0].Attempts[0].State == workflow.AttemptFailed
	})
	if a := d.Execution.Steps[0].Attempts[0]; !strings.Contains(a.Error, "offline") {
		t.Fatalf("released attempt %+v", a)
	}

	r = r.restart(t, cp.addr) // back with the old process alive (adopted from its journal)
	waitFor(t, "old process group gone", func() (bool, string) { return !process.Alive(pgid, pgid), "" })
	d = cp.waitTask(t, task, func(d workflowapp.TaskDetail) bool {
		return stepRunning(d) && d.Execution.Steps[0].Fence > first.Fence
	})
	if n := r.launches.n.Load(); n != 2 {
		t.Fatalf("launches = %d, want 2 (%s)", n, describe(d))
	}
	if _, err := cp.wf.CancelTaskAs(t.Context(), ownerP, task, "done"); err != nil {
		t.Fatal(err)
	}
}

// A Control Plane restart while the step runs: everything is in SQLite, the runner reconnects, reconciles and the
// execution continues to the end.
func TestControlPlaneRestartContinuesTheExecution(t *testing.T) {
	t.Parallel()
	e2eSlot(t)
	dataDir := t.TempDir()
	addr := nettest.HoldAddr(t) // no other test gets the port while the Control Plane is down (KIN-302)
	cp := startCP(t, dataDir, addr)
	id, key := cp.seed(t, "p1")
	r := startRunner(t, t.TempDir(), cp.addr, id, key, nil, nil)
	task := cp.mockTask(t, "p1", "gate")
	d := cp.waitTask(t, task, stepRunning)
	dir := attemptDir(r, d)

	cp.stop()
	cp.clock.advance(2 * e2eLeaseTTL) // down longer than a lease
	cp = startCPWithClock(t, dataDir, addr, nil, cp.clock)
	cp.waitTask(t, task, func(d workflowapp.TaskDetail) bool {
		return d.Task.State == workflow.TaskRunning && stepRunning(d)
	})
	release(t, dir)
	d = cp.waitTask(t, task, succeeded)
	if a := d.Execution.Steps[0].Attempts; len(a) != 1 {
		t.Fatalf("attempts %+v", a)
	}
	if n := r.launches.n.Load(); n != 1 {
		t.Fatalf("%d processes launched", n)
	}
}

// runningPGID waits until the runner reports the attempt's process and returns its process group.
func runningPGID(t *testing.T, r *runner) int {
	t.Helper()
	var pgid int
	waitFor(t, "process reported", func() (bool, string) {
		if a := r.x.Attempts(); len(a) == 1 {
			pgid = a[0].PGID
		}
		return pgid > 0, ""
	})
	return pgid
}

// KIN-63: disabling the runner fails its running attempt in the same transaction (retry budget permitting) and
// the runner, told 4403, stops the process group itself; once enabled again, the step runs again under a new token.
func TestDisabledRunnerStopsItsAttemptAndTheStepIsRetried(t *testing.T) {
	t.Parallel()
	e2eSlot(t)
	cp := startCP(t, newDataDir(t), "127.0.0.1:0")
	id, key := cp.seed(t, "p1")
	r := startRunner(t, t.TempDir(), cp.addr, id, key, nil, nil)
	task := cp.mockTask(t, "p1", "hang")
	first := cp.waitTask(t, task, stepRunning).Execution.Steps[0]
	pgid := runningPGID(t, r)
	svc := cp.runners()
	if _, err := svc.Disable(t.Context(), ownerP, id); err != nil {
		t.Fatal(err)
	}
	d := cp.detail(t, task) // decided in the disable's transaction, not after a lease runs out
	if st := d.Execution.Steps[0]; st.State == workflow.StepRunning || st.Attempts[0].State != workflow.AttemptFailed ||
		!strings.Contains(st.Attempts[0].Error, "runner disabled") {
		t.Fatalf("after disable: %s", describe(d))
	}
	waitFor(t, "process group gone", func() (bool, string) { return !process.Alive(pgid, pgid), "" })
	if _, err := svc.Enable(t.Context(), ownerP, id); err != nil {
		t.Fatal(err)
	}
	d = cp.waitTask(t, task, func(d workflowapp.TaskDetail) bool {
		return stepRunning(d) && d.Execution.Steps[0].Fence > first.Fence
	})
	if n := r.launches.n.Load(); n != 2 {
		t.Fatalf("launches = %d, want 2 (%s)", n, describe(d))
	}
}

// KIN-63: a revoked runner stops its attempt itself before the connector gives up for good (it never receives the
// execution.cancel queued for it); the Control Plane already failed the attempt.
func TestRevokedRunnerStopsItsAttemptBeforeExiting(t *testing.T) {
	t.Parallel()
	e2eSlot(t)
	cp := startCP(t, newDataDir(t), "127.0.0.1:0")
	id, key := cp.seed(t, "p1")
	r := startRunner(t, t.TempDir(), cp.addr, id, key, nil, nil)
	task := cp.mockTask(t, "p1", "hang")
	cp.waitTask(t, task, stepRunning)
	pgid := runningPGID(t, r)
	if _, err := cp.runners().Revoke(t.Context(), ownerP, id); err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.done:
	case <-time.After(e2eWait):
		t.Fatal("the revoked runner kept running")
	}
	if !errors.Is(r.err, conndomain.ErrRunnerRevoked) {
		t.Fatalf("runner stopped with %v", r.err)
	}
	if process.Alive(pgid, pgid) {
		t.Fatal("the revoked runner left its attempt running")
	}
	if st := cp.detail(t, task).Execution.Steps[0]; st.Attempts[0].State != workflow.AttemptFailed ||
		!strings.Contains(st.Attempts[0].Error, "runner revoked") {
		t.Fatalf("attempt after revoke: %+v", st.Attempts[0])
	}
}

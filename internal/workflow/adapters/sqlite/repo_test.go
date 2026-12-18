package sqlite_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

var t0 = time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)

func openDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	d, err := db.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	return d
}

func testDB(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := dbtest.Path(t)
	d := openDB(t, path)
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', 'x')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')",
	} {
		if _, err := d.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	return d, path
}

type projects struct{}

func (projects) Repositories(_ context.Context, id string) ([]string, error) {
	if id != "p1" {
		return nil, domain.ErrNotFound
	}
	return []string{"api", "web"}, nil
}

var ids atomic.Int64

func service(d *sql.DB, now func() time.Time) *app.Service {
	return &app.Service{Repo: sqlite.New(d), Projects: projects{}, Policy: asProposed{}, Tx: db.Transactor{DB: d}, Now: now,
		NewID: func() string { return fmt.Sprintf("id-%d", ids.Add(1)) }}
}

func fixed() time.Time { return t0 }

func plan() domain.Plan {
	return domain.Plan{Risk: domain.RiskL1, MaxParallel: 2, Summary: "Login <page> & more", Steps: []domain.PlanStep{
		{Key: "backend", Title: "API", Repository: "api", Scope: []string{"internal/"}, Capabilities: []string{"go"}},
		{Key: "frontend", Title: "UI", Repository: "web", DependsOn: []string{"backend"}},
		{Key: "lint", Title: "Lint", Repository: "api"},
	}}
}

// running creates a task with an accepted plan and a running execution.
func running(t *testing.T, svc *app.Service) (domain.Task, domain.Execution) {
	t.Helper()
	ctx := t.Context()
	task, err := svc.CreateTask(ctx, "p1", "Login", "KIN-7", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SubmitPlan(ctx, task.ID, plan(), "planner"); err != nil {
		t.Fatal(err)
	}
	e, err := svc.StartExecution(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	return task, e
}

func TestTaskRoundTripWithTheYouTrackReference(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	ctx := t.Context()
	task, err := svc.CreateTask(ctx, "p1", "Login", "KIN-7", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateTask(ctx, "p1", "Again", "KIN-7", "u1"); !errors.Is(err, app.ErrDuplicateIssue) {
		t.Fatalf("duplicate issue = %v", err)
	}
	manual, err := svc.CreateTask(ctx, "p1", "Manual", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.Task(ctx, manual.ID); got.YouTrackIssue != "" || got.CreatedBy != "" {
		t.Fatalf("manual task = %+v", got)
	}
	blocked, err := svc.BlockTask(ctx, task.ID, domain.WaitNetwork, "proxy down")
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.Task(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got != blocked || got.YouTrackIssue != "KIN-7" || got.BlockedFrom != domain.TaskCreated || got.Version != 2 {
		t.Fatalf("round trip\n got %+v\nwant %+v", got, blocked)
	}
	if _, err := svc.Task(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown task = %v", err)
	}
}

func TestTaskByIssueAndSavedTitle(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	r := sqlite.New(d)
	ctx := t.Context()
	if _, err := r.TaskByIssue(ctx, "p1", "KIN-7"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	task, err := domain.NewTask("t1", "p1", "Login", "KIN-7", "u1", t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.CreateTask(ctx, &task); err != nil {
		t.Fatal(err)
	}
	if _, err := task.Retitle("Login page", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := r.SaveTask(ctx, &task); err != nil {
		t.Fatal(err)
	}
	got, err := r.TaskByIssue(ctx, "p1", "KIN-7")
	if err != nil || got.ID != "t1" || got.Title != "Login page" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

// KIN-379: one task holds an issue; a released one still names it. The chosen CLI is kept with the task.
func TestReleasedIssueGoesToANewTask(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	r := sqlite.New(d)
	ctx := t.Context()
	create := func(id string) error {
		task, err := domain.NewTask(id, "p1", "Login", "KIN-7", "u1", t0)
		if err != nil {
			t.Fatal(err)
		}
		task.Agent, task.Description = "codex", "why"
		return r.CreateTask(ctx, &task)
	}
	if err := create("t1"); err != nil {
		t.Fatal(err)
	}
	if err := create("t2"); !errors.Is(err, app.ErrDuplicateIssue) {
		t.Fatalf("a second task: %v", err)
	}
	if err := r.ReleaseIssue(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.TaskByIssue(ctx, "p1", "KIN-7"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("after the release: %v", err)
	}
	if err := create("t2"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.TaskByIssue(ctx, "p1", "KIN-7"); err != nil || got.ID != "t2" || got.Agent != "codex" {
		t.Fatalf("%+v %v", got, err)
	}
	if old, err := r.Task(ctx, "t1"); err != nil || old.YouTrackIssue != "KIN-7" {
		t.Fatalf("%+v %v", old, err)
	}
	if text, err := r.TaskDescription(ctx, "t2"); err != nil || text != "why" {
		t.Fatalf("description %q %v", text, err)
	}
	if err := r.ReleaseIssue(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
}

func TestSaveTaskDetectsConcurrentChanges(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	repo := sqlite.New(d)
	ctx := t.Context()
	task, _ := domain.NewTask("t1", "p1", "Login", "", "u1", t0)
	if err := repo.CreateTask(ctx, &task); err != nil || task.Version != 1 {
		t.Fatalf("create = %v, version %d", err, task.Version)
	}
	a, _ := repo.Task(ctx, "t1")
	b, _ := repo.Task(ctx, "t1")
	_ = a.Transition(domain.TaskAnalyzing, domain.Reason{}, t0)
	_ = b.Transition(domain.TaskCancelled, domain.Reason{Detail: "x"}, t0)
	if err := repo.SaveTask(ctx, &a); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveTask(ctx, &b); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale save = %v", err)
	}
	unknown, _ := domain.NewTask("t9", "p9", "x", "", "", t0)
	if err := repo.CreateTask(ctx, &unknown); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("task of an unknown project = %v", err)
	}
}

func TestPlanRevisionsAreStoredCanonicallyAndImmutable(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	ctx := t.Context()
	task, _ := svc.CreateTask(ctx, "p1", "Login", "", "u1")
	_, _ = svc.StartAnalysis(ctx, task.ID)
	p := plan()
	p.Risk = domain.RiskL2
	rev, err := svc.SubmitPlan(ctx, task.ID, p, "planner")
	if err != nil {
		t.Fatal(err)
	}
	got, err := sqlite.New(d).Revision(ctx, task.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Hash() != rev.Hash() || got.Risk() != domain.RiskL2 || got.CreatedBy() != "planner" || !got.CreatedAt().Equal(t0) {
		t.Fatalf("revision = %+v", got)
	}
	var stored string
	_ = d.QueryRowContext(ctx, "SELECT plan_json FROM task_plan_revisions WHERE task_id = ?", task.ID).Scan(&stored)
	if c, _ := rev.Plan().CanonicalJSON(); stored != string(c) {
		t.Fatalf("stored %s, want canonical %s", stored, c)
	}
	if _, err := d.ExecContext(ctx, "UPDATE task_plan_revisions SET plan_hash = ? WHERE task_id = ?", rev.Hash(), task.ID); err == nil {
		t.Fatal("a plan revision was updated")
	}
	if err := sqlite.New(d).CreateRevision(ctx, rev); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("duplicate revision = %v", err)
	}
	if _, err := sqlite.New(d).Revision(ctx, task.ID, 2); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing revision = %v", err)
	}
}

func TestExecutionRoundTrip(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	ctx := t.Context()
	task, e := running(t, svc)
	id := e.StepByKey("backend").ID
	l, err := svc.Claim(ctx, id, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.StartStep(ctx, id, "r1", l.Fence); err != nil {
		t.Fatal(err)
	}
	lint := e.StepByKey("lint").ID
	l2, _ := svc.Claim(ctx, lint, "r2")
	_ = svc.StartStep(ctx, lint, "r2", l2.Fence)
	_ = svc.FailStep(ctx, lint, "r2", l2.Fence, "exit 1")

	repo := sqlite.New(d)
	got, err := repo.Execution(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := repo.ExecutionByStep(ctx, id)
	if got.ID != e.ID || got.TaskID != task.ID || got.PlanHash != e.PlanHash || got.MaxParallel != 2 || got.Version != want.Version {
		t.Fatalf("execution = %+v", got)
	}
	b := got.StepByKey("backend")
	if b.State != domain.StepRunning || b.Fence != 1 || b.RunnerID != "r1" || b.LeaseExpiresAt == nil ||
		!b.LeaseExpiresAt.Equal(t0.Add(app.DefaultLeaseTTL)) || len(b.Attempts) != 1 || b.Attempts[0].State != domain.AttemptRunning {
		t.Fatalf("backend = %+v", b)
	}
	if f := got.StepByKey("frontend"); f.State != domain.StepPending || len(f.DependsOn) != 1 || f.DependsOn[0] != "backend" {
		t.Fatalf("frontend = %+v", f)
	}
	if li := got.StepByKey("lint"); li.State != domain.StepReady || li.Attempts[0].State != domain.AttemptFailed ||
		li.Attempts[0].Error != "exit 1" || li.Attempts[0].FinishedAt == nil {
		t.Fatalf("lint = %+v", li)
	}
	if run, err := repo.RunningExecution(ctx, task.ID); err != nil || run.ID != e.ID {
		t.Fatalf("running = %v", err)
	}
	if _, err := repo.ExecutionByStep(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown step = %v", err)
	}
	if _, err := repo.Execution(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown execution = %v", err)
	}
}

// The review loop's state (KIN-35) survives a save: phase, round, pinned runner and the attempt's artifacts.
func TestReviewLoopRoundTrip(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	ctx := t.Context()
	_, e := running(t, svc)
	repo := sqlite.New(d)
	x, err := repo.Execution(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	id := x.StepByKey("backend").ID
	l, err := x.ClaimStep(id, "r1", domain.StepClaim{Agent: domain.AgentChoice{Agent: "claude"}, Review: true, TestCommand: "make test"}, t0, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.Start(id, "r1", l.Fence, t0, time.Minute); err != nil {
		t.Fatal(err)
	}
	x.RecordAgentReport(id, "r1", l.Fence, domain.AgentReport{Session: "s", Result: `{"summary":"done"}`})
	x.RecordTests(id, "r1", l.Fence, domain.TestRun{Command: "make test", ExitCode: 0, DurationMS: 5, Output: "ok"})
	x.RecordChanges(id, "r1", l.Fence, domain.WorkChanges{BaseSHA: "b", HeadSHA: "h", Files: []string{"a.go"}, Total: 3})
	if err := x.Succeed(id, "r1", l.Fence, t0); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveExecution(ctx, &x); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Execution(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	s := got.StepByKey("backend")
	if !s.Review || s.Phase != domain.PhaseReview || s.PinnedRunner != "r1" || s.TestCommand != "make test" || s.State != domain.StepReady {
		t.Fatalf("step = %+v", s)
	}
	a := s.Attempts[0]
	if a.Role != domain.StepRoleImplementer || a.Report.Result != `{"summary":"done"}` || a.TestCommand != "make test" ||
		a.Tests == nil || *a.Tests != (domain.TestRun{Command: "make test", DurationMS: 5, Output: "ok"}) ||
		a.BaseSHA != "b" || a.HeadSHA != "h" || len(a.Files) != 1 || a.Files[0] != "a.go" || a.FilesTotal != 3 {
		t.Fatalf("attempt = %+v", a)
	}
}

func TestOneRunningExecutionPerTask(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	_, e := running(t, svc)
	again := e.Clone()
	again.ID = "other"
	for i := range again.Steps {
		again.Steps[i].ID = fmt.Sprintf("other-%d", i)
	}
	if err := sqlite.New(d).CreateExecution(t.Context(), &again); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("second running execution = %v", err)
	}
}

func TestStaleExecutionSaveIsAConflict(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	ctx := t.Context()
	_, e := running(t, svc)
	repo := sqlite.New(d)
	id := e.StepByKey("backend").ID
	a, _ := repo.Execution(ctx, e.ID)
	b, _ := repo.Execution(ctx, e.ID)
	if _, err := a.Claim(id, "r1", t0, time.Minute); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Claim(id, "r2", t0, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveExecution(ctx, &a); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveExecution(ctx, &b); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("second claim from a stale read = %v", err)
	}
	if got, _ := repo.Execution(ctx, e.ID); got.StepByKey("backend").RunnerID != "r1" {
		t.Fatal("the losing claim overwrote the winner")
	}
}

func TestFenceNeverDecreasesInTheDatabase(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	_, e := running(t, svc)
	id := e.StepByKey("backend").ID
	if _, err := svc.Claim(t.Context(), id, "r1"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(t.Context(), "UPDATE workflow_steps SET fence = 0 WHERE id = ?", id); err == nil {
		t.Fatal("fence wound back")
	}
}

// TestConcurrentClaimsOneWinner is the acceptance race: runners connected through two separate database handles
// (as two Control Plane connections would be) claim the same step at once; exactly one gets the lease.
func TestConcurrentClaimsOneWinner(t *testing.T) {
	t.Parallel()
	d1, path := testDB(t)
	d2 := openDB(t, path)
	svcs := []*app.Service{service(d1, fixed), service(d2, fixed)}
	_, e := running(t, svcs[0])
	id := e.StepByKey("backend").ID

	const claimers = 8
	var (
		wg     sync.WaitGroup
		start  = make(chan struct{})
		mu     sync.Mutex
		leases []domain.Lease
		losses []error
	)
	for i := range claimers {
		wg.Go(func() {
			<-start
			l, err := svcs[i%2].Claim(t.Context(), id, fmt.Sprintf("r%d", i))
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				losses = append(losses, err)
				return
			}
			leases = append(leases, l)
		})
	}
	close(start)
	wg.Wait()
	if len(leases) != 1 {
		t.Fatalf("%d claims won: %+v", len(leases), leases)
	}
	for _, err := range losses {
		if !errors.Is(err, domain.ErrInvalidTransition) && !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("losing claim failed with %v", err)
		}
	}
	got, _ := sqlite.New(d2).Execution(t.Context(), e.ID)
	if s := got.StepByKey("backend"); s.State != domain.StepClaimed || s.RunnerID != leases[0].RunnerID || s.Fence != 1 {
		t.Fatalf("stored step = %+v", s)
	}
}

func TestExpireLeasesSweepsOnlyExpiredExecutions(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	var now atomic.Pointer[time.Time]
	cur := t0
	now.Store(&cur)
	svc := service(d, func() time.Time { return *now.Load() })
	ctx := t.Context()
	task, e := running(t, svc)
	id := e.StepByKey("backend").ID
	l, _ := svc.Claim(ctx, id, "r1")
	_ = svc.StartStep(ctx, id, "r1", l.Fence)
	if n, err := svc.ExpireLeases(ctx); err != nil || n != 0 {
		t.Fatalf("early sweep = %d, %v", n, err)
	}
	later := t0.Add(app.DefaultLeaseTTL)
	now.Store(&later)
	if n, err := svc.ExpireLeases(ctx); err != nil || n != 1 {
		t.Fatalf("sweep = %d, %v", n, err)
	}
	got, _ := svc.Execution(ctx, e.ID)
	s := got.StepByKey("backend")
	if s.State != domain.StepWaiting || s.WaitReason != domain.WaitRunner || s.Attempts[0].State != domain.AttemptUnknown {
		t.Fatalf("step = %+v", s)
	}
	if tk, _ := svc.Task(ctx, task.ID); tk.State != domain.TaskRunning {
		t.Fatalf("task = %s", tk.State)
	}
}

func TestCancelTaskIsAtomic(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	ctx := t.Context()
	task, e := running(t, svc)
	// Make the execution save fail: the task must stay RUNNING.
	if _, err := d.ExecContext(ctx, `CREATE TRIGGER fail_cancel BEFORE UPDATE ON executions WHEN NEW.state = 'CANCELLED'
		BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CancelTask(ctx, task.ID, "stop"); err == nil {
		t.Fatal("cancel succeeded despite the failing execution save")
	}
	if tk, _ := svc.Task(ctx, task.ID); tk.State != domain.TaskRunning {
		t.Fatalf("task = %s after a rolled back cancel", tk.State)
	}
	if _, err := d.ExecContext(ctx, "DROP TRIGGER fail_cancel"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CancelTask(ctx, task.ID, "stop"); err != nil {
		t.Fatal(err)
	}
	if got, _ := svc.Execution(ctx, e.ID); got.State != domain.ExecutionCancelled || got.FinishedAt == nil {
		t.Fatalf("execution = %+v", got)
	}
}

// asProposed is a policy that keeps the planner's risk.
type asProposed struct{}

func (asProposed) EffectiveRisk(_ context.Context, _ string, p domain.Plan) (domain.Risk, error) {
	return p.Risk, nil
}

// The scheduler's and the task API's queries.
func TestSchedulingAndListingQueries(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	svc := service(d, fixed)
	repo := sqlite.New(d)
	task, e := running(t, svc)
	other, err := svc.CreateTask(ctx, "p1", "Other", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if ids, err := repo.RunningExecutions(ctx); err != nil || len(ids) != 1 || ids[0] != e.ID {
		t.Fatalf("running %v %v", ids, err)
	}
	if ids, err := repo.TasksInState(ctx, domain.TaskCreated); err != nil || len(ids) != 1 || ids[0] != other.ID {
		t.Fatalf("created %v %v", ids, err)
	}
	if ids, _ := repo.ExecutionsHeldBy(ctx, "r1"); len(ids) != 0 {
		t.Fatalf("held before claim %v", ids)
	}
	if ids, err := repo.RunnersWithWork(ctx); err != nil || len(ids) != 0 { // KIN-118
		t.Fatalf("runners with work before claim %v %v", ids, err)
	}
	if _, err := svc.Claim(ctx, e.StepByKey("backend").ID, "r1"); err != nil {
		t.Fatal(err)
	}
	if ids, err := repo.ExecutionsHeldBy(ctx, "r1"); err != nil || len(ids) != 1 || ids[0] != e.ID {
		t.Fatalf("held %v %v", ids, err)
	}
	// KIN-106: executions with a step pinned to a runner (the review loop's branch holder), held or not.
	if ids, err := repo.ExecutionsPinnedTo(ctx, "r9"); err != nil || len(ids) != 0 {
		t.Fatalf("pinned to r9 before the pin %v %v", ids, err)
	}
	pinned, err := repo.Execution(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	pinned.Steps[0].PinnedRunner = "r9"
	if err := repo.SaveExecution(ctx, &pinned); err != nil {
		t.Fatal(err)
	}
	if ids, err := repo.ExecutionsPinnedTo(ctx, "r9"); err != nil || len(ids) != 1 || ids[0] != e.ID {
		t.Fatalf("pinned to r9 %v %v", ids, err)
	}
	if ids, _ := repo.ExecutionsHeldBy(ctx, "r9"); len(ids) != 0 {
		t.Fatalf("a pin is no hold %v", ids)
	}
	// KIN-168: the repositories a runner's mirrors still hold work for — held or pinned steps of running executions.
	for _, r := range []string{"r1", "r9"} {
		if repos, err := repo.RepositoriesInUseBy(ctx, r); err != nil || !slices.Equal(repos, []string{e.StepByKey("backend").Repository}) {
			t.Fatalf("repositories in use by %s: %v %v", r, repos, err)
		}
	}
	if repos, err := repo.RepositoriesInUseBy(ctx, "r5"); err != nil || len(repos) != 0 {
		t.Fatalf("idle runner: %v %v", repos, err)
	}
	// KIN-118: the runners an offline release may concern — holding a step, or pinned by an unfinished one.
	if ids, err := repo.RunnersWithWork(ctx); err != nil || !slices.Equal(ids, []string{"r1", "r9"}) {
		t.Fatalf("runners with work %v %v", ids, err)
	}
	list, err := repo.ListTasks(ctx, app.TaskFilter{ProjectIDs: []string{"p1", "nope"}}, 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("list %+v %v", list, err)
	}
	if l, _ := repo.ListTasks(ctx, app.TaskFilter{ProjectIDs: []string{"p1"}}, 1); len(l) != 1 {
		t.Fatalf("limit %d", len(l))
	}
	if l, err := repo.ListTasks(ctx, app.TaskFilter{}, 10); err != nil || len(l) != 0 {
		t.Fatalf("no projects %v %v", l, err)
	}
	l, err := repo.ListTasks(ctx, app.TaskFilter{ProjectIDs: []string{"p1"}, States: []domain.TaskState{domain.TaskCreated, domain.TaskFailed}}, 10)
	if err != nil || len(l) != 1 || l[0].ID != other.ID {
		t.Fatalf("by state %+v %v", l, err)
	}
	if l, _ := repo.ListTasks(ctx, app.TaskFilter{TaskIDs: []string{task.ID}}, 10); len(l) != 1 || l[0].ID != task.ID {
		t.Fatalf("by id %+v", l)
	}
	if got, err := repo.LatestExecution(ctx, task.ID); err != nil || got.ID != e.ID || len(got.Steps) != 3 {
		t.Fatalf("latest %+v %v", got.ID, err)
	}
	if _, err := repo.LatestExecution(ctx, other.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("latest of a task without executions: %v", err)
	}
}

// Work periods, the agent and the incomplete mark survive a save and load; EachAttempt and ExecutionSpans feed the
// task's agent time and calendar duration (KIN-25).
func TestAgentTimeIsStored(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	now := t0
	svc := service(d, func() time.Time { return now })
	repo := sqlite.New(d)
	task, e := running(t, svc)
	back, lint := e.StepByKey("backend").ID, e.StepByKey("lint").ID
	for _, id := range []string{back, lint} {
		if _, err := svc.Claim(ctx, id, "r1"); err != nil {
			t.Fatal(err)
		}
		if err := svc.StartStepAt(ctx, id, "r1", 1, t0.Add(-time.Hour), "mock"); err != nil {
			t.Fatal(err)
		}
	}
	now = t0.Add(time.Minute)
	if err := svc.CompleteStepAt(ctx, back, "r1", 1, t0.Add(-time.Hour+1500*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if err := svc.FailStepAt(ctx, lint, "r1", 1, "boom", time.Time{}); err != nil { // unusable time
		t.Fatal(err)
	}
	got, err := repo.Execution(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	a := got.Step(back).Attempts[0]
	if a.Agent != "mock" || !a.WorkStart.Equal(t0.Add(-time.Hour)) || !a.WorkEnd.Equal(t0.Add(-time.Hour+1500*time.Millisecond)) || a.WorkIncomplete {
		t.Fatalf("backend attempt %+v", a)
	}
	if l := got.Step(lint).Attempts[0]; !l.WorkIncomplete || l.WorkEnd != nil {
		t.Fatalf("lint attempt %+v", l)
	}
	n := 0
	err = repo.EachAttempt(ctx, app.TaskFilter{ProjectIDs: []string{"p1"}, States: []domain.TaskState{domain.TaskRunning}},
		func(id string, a domain.Attempt) error {
			if id != task.ID {
				t.Errorf("attempt of %s", id)
			}
			n++
			return nil
		})
	if err != nil || n != 2 {
		t.Fatalf("EachAttempt %d %v", n, err)
	}
	if err := repo.EachAttempt(ctx, app.TaskFilter{TaskIDs: []string{"nope"}}, func(string, domain.Attempt) error {
		t.Error("attempt of another task")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	spans, err := repo.ExecutionSpans(ctx, []string{task.ID, "nope"})
	if err != nil || len(spans) != 1 || !spans[task.ID].Start.Equal(t0) || spans[task.ID].End != nil {
		t.Fatalf("running span %+v %v", spans, err)
	}
	if _, err := svc.CancelTask(ctx, task.ID, "stop"); err != nil {
		t.Fatal(err)
	}
	spans, _ = repo.ExecutionSpans(ctx, []string{task.ID})
	if sp := spans[task.ID]; sp.End == nil || !sp.End.Equal(now) {
		t.Fatalf("finished span %+v", sp)
	}
}

// KIN-41: maintenance mode shows how many claimed or running steps still have to drain.
func TestActiveStepsCountsClaimedAndRunning(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	ctx := t.Context()
	repo := sqlite.New(d)
	if n, err := repo.ActiveSteps(ctx); err != nil || n != 0 {
		t.Fatalf("empty: %d %v", n, err)
	}
	_, e := running(t, svc)
	id := e.StepByKey("backend").ID
	l, err := svc.Claim(ctx, id, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := repo.ActiveSteps(ctx); n != 1 {
		t.Fatalf("claimed: %d", n)
	}
	_ = svc.StartStep(ctx, id, "r1", l.Fence)
	lint := e.StepByKey("lint").ID
	_, _ = svc.Claim(ctx, lint, "r2")
	if n, _ := repo.ActiveSteps(ctx); n != 2 {
		t.Fatalf("running+claimed: %d", n)
	}
}

// KIN-65: the scheduler's load counts the steps a runner holds in running executions — CLAIMED, RUNNING and unknown
// attempts — and nothing else.
func TestHeldSteps(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	var now atomic.Int64
	now.Store(t0.UnixNano())
	svc := service(d, func() time.Time { return time.Unix(0, now.Load()).UTC() })
	repo := sqlite.New(d)
	task, e := running(t, svc)
	if held, err := repo.HeldSteps(ctx); err != nil || len(held) != 0 {
		t.Fatalf("held before claims %v %v", held, err)
	}
	l, err := svc.Claim(ctx, e.StepByKey("backend").ID, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Claim(ctx, e.StepByKey("lint").ID, "r2"); err != nil {
		t.Fatal(err)
	}
	if err := svc.StartStep(ctx, e.StepByKey("backend").ID, "r1", l.Fence); err != nil {
		t.Fatal(err)
	}
	if held, err := repo.HeldSteps(ctx); err != nil || len(held) != 2 || held["r1"] != 1 || held["r2"] != 1 {
		t.Fatalf("held running+claimed %v %v", held, err)
	}
	now.Add(int64(2 * app.DefaultLeaseTTL)) // backend's attempt becomes unknown, lint's claim returns to READY
	if _, err := svc.ExpireLeases(ctx); err != nil {
		t.Fatal(err)
	}
	if held, err := repo.HeldSteps(ctx); err != nil || len(held) != 1 || held["r1"] != 1 {
		t.Fatalf("held after expiry %v %v", held, err)
	}
	if _, err := svc.CancelTask(ctx, task.ID, "stop"); err != nil {
		t.Fatal(err)
	}
	if held, err := repo.HeldSteps(ctx); err != nil || len(held) != 0 {
		t.Fatalf("held after the execution ended %v %v", held, err)
	}
}

// KIN-33: a step keeps the AI CLI and model of its claim, and a step or task may wait for an agent.
func TestStepAgentAndAgentWaitAreStored(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	ctx := t.Context()
	_, e := running(t, svc)
	repo := sqlite.New(d)
	e, err := repo.Execution(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, l := e.StepByKey("backend").ID, e.StepByKey("lint").ID
	if _, err := e.ClaimWith(b, "r1", domain.AgentChoice{Agent: "codex", Model: "gpt-5"}, t0, time.Minute); err != nil {
		t.Fatal(err)
	}
	if err := e.WaitStep(l, domain.WaitAgent, t0); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveExecution(ctx, &e); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Execution(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s := got.StepByKey("backend"); s.Agent != "codex" || s.Model != "gpt-5" {
		t.Fatalf("backend agent %q model %q", s.Agent, s.Model)
	}
	if s := got.StepByKey("lint"); s.State != domain.StepWaiting || s.WaitReason != domain.WaitAgent {
		t.Fatalf("lint = %s/%s", s.State, s.WaitReason)
	}
}

// KIN-79: the CLI's report (session, model, version, usage) is stored with the attempt and the cli_limit wait
// keeps its retry time; both survive a save and load.
func TestAgentReportAndCLILimitWaitAreStored(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	svc := service(d, func() time.Time { return t0 })
	repo := sqlite.New(d)
	_, e := running(t, svc)
	back := e.StepByKey("backend").ID
	if _, err := svc.Claim(ctx, back, "r1"); err != nil {
		t.Fatal(err)
	}
	if err := svc.StartStepAt(ctx, back, "r1", 1, t0, "claude"); err != nil {
		t.Fatal(err)
	}
	r := domain.AgentReport{Session: "sess-1", Model: "claude-sonnet", Version: "2.1.0", Usage: domain.AgentUsage{
		InputTokens: 1200, OutputTokens: 300, CacheReadTokens: 50, CacheWriteTokens: 7, CostUSD: 0.125, Turns: 4},
		// KIN-437: the rule files the CLI loaded are kept with the attempt.
		Rules: []domain.RuleFile{{Source: "repository", Kind: "memory", Path: "CLAUDE.md", SHA256: strings.Repeat("c", 64)},
			{Source: "machine", Kind: "skill", Path: "~/.claude/skills/x/SKILL.md"},
			{Source: "repository", Kind: "rule", Path: ".claude/rules/l.md", Status: "not_regular"}}, RulesMore: 1}
	if err := svc.RecordAgentReport(ctx, back, "r1", 1, r); err != nil {
		t.Fatal(err)
	}
	resets := t0.Add(2 * time.Hour)
	if err := svc.HoldStepForCLILimit(ctx, back, "r1", 1, "rate_limit", "cli_limit: rate_limit", resets, t0); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Execution(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	st := got.Step(back)
	if !st.Attempts[0].Report.Equal(r) {
		t.Fatalf("report %+v", st.Attempts[0].Report)
	}
	if st.WaitReason != domain.WaitCLILimit || st.WaitUntil == nil || !st.WaitUntil.Equal(resets) {
		t.Fatalf("step %+v", st)
	}
}

// KIN-76: a runner's recent failures are its attempts that FAILED (finished since) or were lost (UNKNOWN, started
// since); succeeded and cancelled attempts and older failures do not count.
func TestRecentFailures(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	svc := service(d, fixed)
	_, e := running(t, svc)
	back, front, lint := e.StepByKey("backend").ID, e.StepByKey("frontend").ID, e.StepByKey("lint").ID
	ins := func(step string, n int, runner, state string, started time.Time, finished *time.Time) {
		t.Helper()
		var fin any
		if finished != nil {
			fin = finished.UTC().Format("2006-01-02T15:04:05.000000000Z07:00")
		}
		if _, err := d.ExecContext(ctx, `INSERT INTO step_attempts(step_id, number, runner_id, fence, state, started_at,
			finished_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, step, n, runner, n, state, started.UTC().Format("2006-01-02T15:04:05.000000000Z07:00"),
			fin); err != nil {
			t.Fatal(err)
		}
	}
	at := func(d time.Duration) *time.Time { x := t0.Add(d); return &x }
	ins(back, 1, "r1", "FAILED", t0.Add(-3*time.Hour), at(-2*time.Hour)) // too old
	ins(back, 2, "r1", "FAILED", t0.Add(-40*time.Minute), at(-30*time.Minute))
	ins(back, 3, "r1", "FAILED", t0.Add(-90*time.Minute), at(-20*time.Minute)) // started before, finished since
	ins(lint, 1, "r2", "UNKNOWN", t0.Add(-10*time.Minute), nil)
	ins(lint, 2, "r3", "SUCCEEDED", t0.Add(-10*time.Minute), at(-5*time.Minute))
	ins(front, 1, "r3", "CANCELLED", t0.Add(-10*time.Minute), at(-5*time.Minute))
	ins(front, 2, "r3", "RUNNING", t0.Add(-time.Minute), nil)
	got, err := sqlite.New(d).RecentFailures(ctx, t0.Add(-time.Hour))
	if err != nil || len(got) != 2 || got["r1"] != 2 || got["r2"] != 1 {
		t.Fatalf("recent failures %v %v", got, err)
	}
	// The count reads the partial index, not the whole attempt history.
	var plan strings.Builder
	rows, err := d.QueryContext(ctx, `EXPLAIN QUERY PLAN SELECT runner_id, COUNT(*) FROM step_attempts
		WHERE state IN ('FAILED', 'UNKNOWN') AND coalesce(finished_at, started_at) >= ? GROUP BY runner_id`, "x")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail + "\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.String(), "step_attempts_failures") {
		t.Fatalf("query plan:\n%s", plan.String())
	}
}

// KIN-181: the alert list names its tasks with one query for the whole list; unknown ids are left out, and a list
// longer than SQLite's bound-parameter limit is split into batches.
func TestTaskTitlesInOneBatch(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	ctx := t.Context()
	a, err := svc.CreateTask(ctx, "p1", "Fix login", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.CreateTask(ctx, "p1", "Ship dashboard", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{a.ID, "gone", b.ID}
	for i := range 1200 {
		ids = append(ids, fmt.Sprintf("x%d", i))
	}
	got, err := sqlite.New(d).TaskTitles(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{a.ID: "Fix login", b.ID: "Ship dashboard"}; !maps.Equal(got, want) {
		t.Fatalf("TaskTitles = %v, want %v", got, want)
	}
	if got, err := sqlite.New(d).TaskTitles(ctx, nil); err != nil || len(got) != 0 {
		t.Fatalf("no ids = %v, %v", got, err)
	}
}

// KIN-240: a task runs for at most one local tracker card; the link is stored with the task. KIN-242: the card's
// key is read with the task.
func TestTaskRoundTripWithTheLocalIssue(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	for _, q := range []string{
		"INSERT OR REPLACE INTO tracker_settings(project_id, provider, key, updated_at) VALUES ('p1', 'local', 'DEMO', 'x')",
		"INSERT INTO tracker_columns(id, project_id, name, position, category, created_at) VALUES ('c1', 'p1', 'To do', 0, 'todo', 'x')",
		`INSERT INTO tracker_issues(id, project_id, number, column_id, rank, title, created_at, updated_at)
		 VALUES ('i1', 'p1', 1, 'c1', 'i', 'Card', 'x', 'x')`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	repo := sqlite.New(d)
	task, err := domain.NewTask("t1", "p1", "Card", "", "u1", t0)
	if err != nil {
		t.Fatal(err)
	}
	task.LocalIssueID = "i1"
	if err := repo.CreateTask(ctx, &task); err != nil {
		t.Fatal(err)
	}
	task.LocalIssueKey = "DEMO-1"
	if got, err := repo.Task(ctx, "t1"); err != nil || got != task {
		t.Fatalf("round trip\n got %+v (%v)\nwant %+v", got, err, task)
	}
	again, _ := domain.NewTask("t2", "p1", "Card again", "", "u1", t0)
	again.LocalIssueID = "i1"
	if err := repo.CreateTask(ctx, &again); !errors.Is(err, app.ErrDuplicateIssue) {
		t.Fatalf("second task for the card = %v", err)
	}
}

// KIN-533: the pause of a task is a row beside it: set once, cleared once, listed.
func TestTaskPauseRoundTrip(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	svc := service(d, fixed)
	repo := sqlite.New(d)
	ctx := t.Context()
	task, _ := running(t, svc)
	if p, err := repo.TaskPaused(ctx, task.ID); err != nil || p {
		t.Fatalf("paused before: %v %v", p, err)
	}
	for i, want := range []bool{true, false} {
		if ch, err := repo.SetTaskPaused(ctx, task.ID, true, "u1", t0); err != nil || ch != want {
			t.Fatalf("pause #%d changed=%v err=%v", i, ch, err)
		}
	}
	if m, err := repo.PausedTasks(ctx); err != nil || !m[task.ID] || len(m) != 1 {
		t.Fatalf("paused tasks %v %v", m, err)
	}
	for i, want := range []bool{true, false} {
		if ch, err := repo.SetTaskPaused(ctx, task.ID, false, "u1", t0); err != nil || ch != want {
			t.Fatalf("resume #%d changed=%v err=%v", i, ch, err)
		}
	}
	if p, _ := repo.TaskPaused(ctx, task.ID); p {
		t.Fatal("still paused")
	}
}

// KIN-538: pin and raise are rows beside the task; the queue reads return them, also from a reopened database.
func TestTaskQueueOrderPersists(t *testing.T) {
	t.Parallel()
	d, path := testDB(t)
	svc := service(d, fixed)
	repo := sqlite.New(d)
	ctx := t.Context()
	task, _ := running(t, svc)
	for i, want := range []bool{true, false} {
		if ch, err := repo.SetTaskPin(ctx, task.ID, true, t0.Add(time.Minute)); err != nil || ch != want {
			t.Fatalf("pin #%d changed=%v err=%v", i, ch, err)
		}
	}
	if err := repo.SetTaskRaise(ctx, task.ID, t0.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	check := func(r *sqlite.Repository) {
		t.Helper()
		q, err := r.ExecutionQueue(ctx)
		if err != nil || len(q) != 1 || !q[0].Pinned.Equal(t0.Add(time.Minute)) || !q[0].Since.Equal(t0.Add(-time.Hour)) {
			t.Fatalf("queue %+v %v", q, err)
		}
		if p, err := r.TaskPinned(ctx, task.ID); err != nil || !p {
			t.Fatalf("pinned %v %v", p, err)
		}
	}
	check(repo)
	d.Close()
	check(sqlite.New(openDB(t, path)))
	again := sqlite.New(openDB(t, path))
	if ch, err := again.SetTaskPin(ctx, task.ID, false, t0); err != nil || !ch {
		t.Fatalf("unpin %v %v", ch, err)
	}
	if ch, _ := again.SetTaskPin(ctx, task.ID, false, t0); ch {
		t.Fatal("second unpin changed")
	}
	if q, _ := again.ExecutionQueue(ctx); !q[0].Pinned.IsZero() || !q[0].Since.Equal(t0.Add(-time.Hour)) {
		t.Fatalf("after unpin %+v", q)
	}
}

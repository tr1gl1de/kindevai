package sqlite_test

import (
	"database/sql"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/approvals/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/approvals/app"
	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

var t0 = time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)

var hash1 = strings.Repeat("a", 64)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	d := dbtest.Open(t)
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', 'x')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x'), ('p2', 'beta', 'Beta', 'x')",
		`INSERT INTO tasks(id, project_id, title, state, plan_revision, created_at, updated_at, version)
		 VALUES ('t1', 'p1', 'Login', 'AWAITING_APPROVAL', 1, 'x', 'x', 1), ('t2', 'p2', 'Other', 'AWAITING_APPROVAL', 1, 'x', 'x', 1)`,
		`INSERT INTO task_plan_revisions(task_id, revision, plan_json, plan_hash, risk, created_at)
		 VALUES ('t1', 1, '{}', '` + hash1 + `', 'L2', 'x'), ('t2', 1, '{}', '` + hash1 + `', 'L2', 'x')`,
	} {
		if _, err := d.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func newApproval(t *testing.T, id, task, project string, scope domain.Scope, at time.Time) domain.Approval {
	t.Helper()
	a, err := domain.NewRequest(domain.Request{ID: id, ProjectID: project, TaskID: task, TaskTitle: "Login",
		Revision: 1, PlanHash: hash1, Scope: scope, Reason: domain.ReasonPlan, Risk: domain.RiskL2,
		ProposedRisk: domain.RiskL1, Paths: []string{"b", "a"}, Findings: []domain.Finding{{Category: domain.CategoryMigrations,
			Risk: domain.RiskL2, Pattern: "**/*.sql", Repository: "api", Path: "db/1.sql"}}}, at)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestApprovalRoundTripAndImmutability(t *testing.T) {
	t.Parallel()
	d := testDB(t)
	repo := sqlite.New(d)
	ctx := t.Context()
	a := newApproval(t, "a1", "t1", "p1", domain.ScopeExecute, t0)
	if err := repo.Create(ctx, a); err != nil {
		t.Fatal(err)
	}
	dup := newApproval(t, "a2", "t1", "p1", domain.ScopeExecute, t0)
	if err := repo.Create(ctx, dup); !errors.Is(err, app.ErrDuplicatePending) {
		t.Fatalf("second pending execute approval = %v", err)
	}
	if err := repo.Create(ctx, newApproval(t, "a3", "t1", "p1", domain.ScopeIntegrateDev, t0.Add(time.Second))); err != nil {
		t.Fatalf("integrate_dev is a separate request: %v", err)
	}
	got, err := repo.Get(ctx, "a1")
	if err != nil || got.ProposedRisk != domain.RiskL1 || !slices.Equal(got.Paths, []string{"a", "b"}) ||
		len(got.Findings) != 1 || got.Findings[0].Pattern != "**/*.sql" || !got.RequestedAt.Equal(t0) {
		t.Fatalf("round trip = %+v, %v", got, err)
	}
	if err := got.Decide(domain.Decision{Approver: domain.Approver{ID: "u1", Login: "owner"}, Approve: true,
		Revision: 1, PlanHash: hash1, Comment: "ok"}, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := repo.Save(ctx, got); err != nil {
		t.Fatal(err)
	}
	again, _ := repo.Get(ctx, "a1")
	if again.State != domain.StateApproved || again.ApproverID != "u1" || again.Comment != "ok" || again.DecidedAt == nil {
		t.Fatalf("decided = %+v", again)
	}
	if err := repo.Save(ctx, again); !errors.Is(err, app.ErrConflict) {
		t.Fatalf("saving a decided approval = %v", err)
	}
	if _, err := d.ExecContext(ctx, "UPDATE approvals SET comment = 'x' WHERE id = 'a1'"); err == nil {
		t.Fatal("the trigger must keep decided approvals immutable")
	}
	if _, err := repo.Get(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown = %v", err)
	}
	// After the decision another execute request (e.g. a scope extension) may be pending again.
	if err := repo.Create(ctx, dup); err != nil {
		t.Fatal(err)
	}
	ts, _ := repo.ForTask(ctx, "t1")
	if len(ts) != 3 || ts[0].ID != "a1" {
		t.Fatalf("for task = %+v", ts)
	}
}

// KIN-389: a conflict resolution's approval is stored additively (the old reason CHECK takes 'plan') and read back as
// conflict_resolved with its plain-words resolution; it is no answer about the plan's own merge.
func TestResolutionApprovalRoundTrip(t *testing.T) {
	t.Parallel()
	repo := sqlite.New(testDB(t))
	ctx := t.Context()
	a, err := domain.NewRequest(domain.Request{ID: "r1", ProjectID: "p1", TaskID: "t1", TaskTitle: "Login", Revision: 1,
		PlanHash: hash1, Scope: domain.ScopeIntegrateDev, Reason: domain.ReasonConflictResolved, StepKey: "s1", StepID: "st1",
		Paths: []string{"api/x.go"}, Risk: domain.RiskL2, Resolution: &domain.Resolution{Repository: "acme/api", Round: 2,
			Summary: "kept both", Tests: "passed", Reviewed: true, Beyond: true}}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(ctx, a); err != nil {
		t.Fatal(err)
	}
	if err := repo.Create(ctx, newApproval(t, "a1", "t1", "p1", domain.ScopeIntegrateDev, t0)); err != nil {
		t.Fatalf("the plan's merge approval is a separate request: %v", err)
	}
	got, err := repo.Get(ctx, "r1")
	if err != nil || got.Reason != domain.ReasonConflictResolved || got.Resolution == nil ||
		*got.Resolution != *a.Resolution || got.StepKey != "s1" {
		t.Fatalf("round trip = %+v %+v, %v", got, got.Resolution, err)
	}
	plan, _ := repo.Get(ctx, "a1")
	if plan.Reason != domain.ReasonPlan || plan.Resolution != nil {
		t.Fatalf("plan approval = %+v", plan)
	}
}

func TestListFiltersByProjectAndState(t *testing.T) {
	t.Parallel()
	repo := sqlite.New(testDB(t))
	ctx := t.Context()
	for i, a := range []domain.Approval{
		newApproval(t, "a1", "t1", "p1", domain.ScopeExecute, t0),
		newApproval(t, "a2", "t2", "p2", domain.ScopeExecute, t0.Add(time.Second)),
		newApproval(t, "a3", "t1", "p1", domain.ScopeIntegrateDev, t0.Add(2*time.Second)),
	} {
		if err := repo.Create(ctx, a); err != nil {
			t.Fatalf("%d: %v", i, err)
		}
	}
	ids := func(as []domain.Approval) []string {
		var out []string
		for _, a := range as {
			out = append(out, a.ID)
		}
		return out
	}
	all, _ := repo.List(ctx, app.Filter{AllProjects: true})
	if !slices.Equal(ids(all), []string{"a3", "a2", "a1"}) {
		t.Fatalf("all = %v", ids(all))
	}
	p1, _ := repo.List(ctx, app.Filter{ProjectIDs: []string{"p1"}})
	if !slices.Equal(ids(p1), []string{"a3", "a1"}) {
		t.Fatalf("p1 = %v", ids(p1))
	}
	none, _ := repo.List(ctx, app.Filter{})
	if len(none) != 0 {
		t.Fatalf("no projects = %v", ids(none))
	}
	decided, _ := repo.List(ctx, app.Filter{AllProjects: true, States: []domain.State{domain.StateApproved}})
	if len(decided) != 0 {
		t.Fatalf("approved = %v", ids(decided))
	}
}

func TestRecentActivityOrdersByWhenItHappened(t *testing.T) {
	t.Parallel()
	repo := sqlite.New(testDB(t))
	ctx := t.Context()
	old := newApproval(t, "old", "t1", "p1", domain.ScopeExecute, t0) // requested first, decided last
	for _, a := range []domain.Approval{old,
		newApproval(t, "new", "t1", "p1", domain.ScopeIntegrateDev, t0.Add(time.Hour)),
		newApproval(t, "other", "t2", "p2", domain.ScopeExecute, t0.Add(2*time.Hour)),
	} {
		if err := repo.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	if err := old.Decide(domain.Decision{Approver: domain.Approver{ID: "u1", Login: "owner"}, Approve: true, Revision: 1, PlanHash: hash1},
		t0.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := repo.Save(ctx, old); err != nil {
		t.Fatal(err)
	}
	got, err := repo.RecentActivity(ctx, []string{"p1"}, t0, 1)
	if err != nil || len(got) != 1 || got[0].ID != "old" {
		t.Fatalf("newest = %+v, %v; want the approval decided last", got, err)
	}
	all, _ := repo.RecentActivity(ctx, []string{"p1", "p2"}, t0.Add(90*time.Minute), 10)
	var ids []string
	for _, a := range all {
		ids = append(ids, a.ID)
	}
	if !slices.Equal(ids, []string{"old", "other"}) {
		t.Fatalf("since 1.5h = %v, want old (decided), other", ids)
	}
}

func TestCountPendingByProject(t *testing.T) {
	t.Parallel()
	repo := sqlite.New(testDB(t))
	ctx := t.Context()
	for _, a := range []domain.Approval{
		newApproval(t, "a1", "t1", "p1", domain.ScopeExecute, t0),
		newApproval(t, "a2", "t2", "p2", domain.ScopeExecute, t0),
		newApproval(t, "a3", "t1", "p1", domain.ScopeIntegrateDev, t0),
	} {
		if err := repo.Create(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	a3, _ := repo.Get(ctx, "a3")
	if err := a3.Decide(domain.Decision{Approver: domain.Approver{ID: "u1", Login: "owner"}, Approve: true, Revision: 1, PlanHash: hash1}, t0); err != nil {
		t.Fatal(err)
	}
	if err := repo.Save(ctx, a3); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		ids  []string
		want int
	}{{[]string{"p1"}, 1}, {[]string{"p1", "p2"}, 2}, {nil, 0}} {
		if n, err := repo.CountPending(ctx, c.ids); err != nil || n != c.want {
			t.Errorf("CountPending(%v) = %d, %v; want %d", c.ids, n, err, c.want)
		}
		if as, err := repo.PendingIn(ctx, c.ids); err != nil || len(as) != c.want || c.want > 0 && as[0].ID != "a1" { // KIN-244
			t.Errorf("PendingIn(%v) = %+v, %v; want %d", c.ids, as, err, c.want)
		}
	}
}

func TestPolicyRoundTrip(t *testing.T) {
	t.Parallel()
	repo := sqlite.New(testDB(t))
	ctx := t.Context()
	if _, ok, err := repo.Policy(ctx, "p1"); ok || err != nil {
		t.Fatalf("no policy yet: ok=%v err=%v", ok, err)
	}
	p, _ := domain.NewPolicy([]domain.Rule{{Category: domain.CategorySecurity, Risk: domain.RiskL3, Patterns: []string{"**/auth/**"}}})
	for range 2 { // insert, then replace
		if err := repo.SavePolicy(ctx, "p1", p, "u1", t0); err != nil {
			t.Fatal(err)
		}
	}
	got, ok, err := repo.Policy(ctx, "p1")
	if err != nil || !ok || got.Rule(domain.CategorySecurity).Risk != domain.RiskL3 || len(got.Rules) != len(domain.AllCategories) {
		t.Fatalf("policy = %+v, %v, %v", got, ok, err)
	}
	if err := repo.SavePolicy(ctx, "p9", p, "u1", t0); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown project = %v", err)
	}
}

// KIN-204: the audit log names approvals by their task's title, one query per batch; unknown ids are left out.
func TestTaskTitlesOfApprovals(t *testing.T) {
	t.Parallel()
	repo := sqlite.New(testDB(t))
	ctx := t.Context()
	if err := repo.Create(ctx, newApproval(t, "a1", "t1", "p1", domain.ScopeExecute, t0)); err != nil {
		t.Fatal(err)
	}
	got, err := repo.TaskTitles(ctx, []string{"a1", "gone"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["a1"] != "Login" {
		t.Fatalf("TaskTitles = %v", got)
	}
}

func TestAutonomyRoundTrip(t *testing.T) {
	t.Parallel()
	repo, ctx := sqlite.New(testDB(t)), t.Context()
	if a, err := repo.Autonomy(ctx, "p1"); err != nil || !a.Project.At.IsZero() || len(a.Repositories) != 0 {
		t.Fatalf("a project without a setting: %+v %v", a, err)
	}
	set := domain.AutonomySetting{Autonomy: domain.Autonomy{Start: true, Merge: true, ReleasePR: true}, ByID: "u1", By: "owner", At: t0}
	own := domain.AutonomySetting{Autonomy: domain.Autonomy{RequireCI: true}, ByID: "u1", By: "owner", At: t0}
	want := domain.ProjectAutonomy{Project: set, Repositories: map[string]domain.AutonomySetting{"acme/app": own}}
	for range 2 { // saving replaces
		if err := repo.SaveAutonomy(ctx, "p1", domain.ProjectAutonomy{Project: set,
			Repositories: map[string]domain.AutonomySetting{"Acme/App": own}}); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := repo.Autonomy(ctx, "p1"); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v %v", got, err)
	}
	if got, _ := repo.Autonomy(ctx, "p2"); got.Project.Start || len(got.Repositories) != 0 {
		t.Fatalf("another project: %+v", got)
	}
	h := &domain.Hold{ByID: "u1", By: "owner", At: t0}
	for name, f := range map[string]struct {
		set func(*domain.Hold) error
		get func() (*domain.Hold, error)
	}{
		"pause":  {func(h *domain.Hold) error { return repo.SetPause(ctx, "p1", h) }, func() (*domain.Hold, error) { return repo.Pause(ctx, "p1") }},
		"ask me": {func(h *domain.Hold) error { return repo.SetAskMe(ctx, "t1", h) }, func() (*domain.Hold, error) { return repo.AskMe(ctx, "t1") }},
	} {
		for _, want := range []*domain.Hold{nil, h, nil} {
			if err := f.set(want); err != nil {
				t.Fatal(err)
			}
			if got, err := f.get(); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %+v %v", name, got, err)
			}
		}
	}
	rec := domain.AutoActionRecord{ID: "x1", ProjectID: "p1", TaskID: "t1", Revision: 1, Action: domain.AutoMerge,
		Repository: "acme/app", Head: "h1", URL: "u1", EnabledBy: "owner", EnabledAt: t0, At: t0}
	again := rec
	again.ID = "x2"
	for _, r := range []domain.AutoActionRecord{rec, again} { // a redelivered merge is recorded once
		if err := repo.AddAutoAction(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	// KIN-436: a merge without CI by the default (nobody required CI) has no author and no date.
	byDefault := domain.AutoActionRecord{ID: "x3", ProjectID: "p1", TaskID: "t1", Revision: 1, Action: domain.AutoMergeWithoutCI,
		Repository: "acme/app", Head: "h1", At: t0}
	if err := repo.AddAutoAction(ctx, byDefault); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.AutoActions(ctx, "t1"); err != nil || !reflect.DeepEqual(got, []domain.AutoActionRecord{rec, byDefault}) {
		t.Fatalf("%+v %v", got, err)
	}
}

// KIN-514: what the Owner reviewed is stored with the decision, and a pending request's risk and findings can be
// refreshed; a decided one is left alone.
func TestReviewedFingerprintAndRefresh(t *testing.T) {
	t.Parallel()
	repo := sqlite.New(testDB(t))
	ctx := t.Context()
	a := newApproval(t, "a1", "t1", "p1", domain.ScopeIntegrateDev, t0)
	if err := repo.Create(ctx, a); err != nil {
		t.Fatal(err)
	}
	a.Risk, a.Findings = domain.RiskL3, []domain.Finding{{Category: domain.CategorySecurity, Risk: domain.RiskL3, Pattern: "**/auth/**", Repository: "api", Path: "auth/x.go"}}
	if err := repo.Refresh(ctx, a); err != nil {
		t.Fatal(err)
	}
	got, _ := repo.Get(ctx, "a1")
	if got.Risk != domain.RiskL3 || len(got.Findings) != 1 || got.Findings[0].Path != "auth/x.go" {
		t.Fatalf("refreshed %+v", got)
	}
	if err := got.Decide(domain.Decision{Approver: domain.Approver{ID: "u1", Login: "owner"}, Approve: true, Revision: 1,
		PlanHash: hash1}, t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	got.Reviewed = "fp1"
	if err := repo.Save(ctx, got); err != nil {
		t.Fatal(err)
	}
	got.Risk = domain.RiskL0
	if err := repo.Refresh(ctx, got); err != nil {
		t.Fatal(err)
	}
	again, _ := repo.Get(ctx, "a1")
	if again.Reviewed != "fp1" || again.Risk != domain.RiskL3 {
		t.Fatalf("stored %+v", again)
	}
}

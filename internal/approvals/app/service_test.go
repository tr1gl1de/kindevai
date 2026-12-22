package app

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

var t0 = time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)

var (
	owner  = auth.Principal{UserID: "u-owner", Login: "owner", Owner: true}
	admin  = auth.Principal{UserID: "u-admin", Login: "alice"}
	member = auth.Principal{UserID: "u-member", Login: "bob"}
)

type env struct {
	svc    *Service
	repo   *memRepo
	wf     *fakeWorkflow
	audit  *fakeAudit
	outbox *fakeOutbox
}

func newEnv() env {
	var n atomic.Int64
	e := env{repo: newMemRepo(), wf: newFakeWorkflow(), audit: &fakeAudit{}, outbox: &fakeOutbox{}}
	e.svc = &Service{Repo: e.repo, Workflow: e.wf, Tx: &memTx{repo: e.repo}, Audit: e.audit, Outbox: e.outbox,
		Projects: fakeProjects{
			"p1": {"u-admin": RoleProjectAdmin, "u-member": RoleMember},
			"p2": {"u-member": RoleProjectAdmin},
		},
		Now: func() time.Time { return t0 }, NewID: func() string { return fmt.Sprintf("a%d", n.Add(1)) }}
	return e
}

// hold makes the Owner hold task t1 ("ask me", KIN-384): the only thing that still asks before a start (KIN-514).
func (e env) hold() {
	st := newMemAutonomy()
	st.asks["t1"] = &domain.Hold{By: "owner", At: t0}
	e.svc.Autonomy = st
	e.svc.Facts = &fakeFacts{}
}

func hashOf(n int) string { return strings.Repeat(fmt.Sprint(n%10), 64) }

func snapshot(risk domain.Risk, scope ...string) domain.PlanSnapshot {
	return domain.PlanSnapshot{Summary: "plan", Risk: risk, MaxParallel: 1, Steps: []domain.StepSnapshot{
		{Key: "backend", Title: "API", Repository: "api", Scope: scope}}}
}

// submit records revision n of task t1 in project p1 at the effective risk computed by the service, the way the
// workflow context does: EffectiveRisk, then PlanAccepted in the same transaction.
func (e env) submit(t *testing.T, n int, plan domain.PlanSnapshot) domain.Risk {
	t.Helper()
	ctx := t.Context()
	risk, err := e.svc.EffectiveRisk(ctx, "p1", plan)
	if err != nil {
		t.Fatal(err)
	}
	state := "READY"
	if risk.RequiresApproval() {
		state = TaskAwaitingApproval
	}
	e.wf.mu.Lock()
	e.wf.tasks["t1"] = &TaskRef{ID: "t1", ProjectID: "p1", Title: "Login", State: state, PlanRevision: n}
	e.wf.revisions["t1"] = append(e.wf.revisions["t1"], RevisionRef{Number: n, Hash: hashOf(n), Risk: risk, Plan: plan})
	e.wf.mu.Unlock()
	if err := e.svc.PlanAccepted(ctx, PlanEvent{TaskID: "t1", ProjectID: "p1", TaskTitle: "Login", Revision: n,
		PlanHash: hashOf(n), Risk: risk, Plan: plan}); err != nil {
		t.Fatal(err)
	}
	return risk
}

func (e env) pending(t *testing.T) []domain.Approval {
	t.Helper()
	all, _ := e.repo.ForTask(t.Context(), "t1")
	return slices.DeleteFunc(all, func(a domain.Approval) bool { return a.State != domain.StatePending })
}

func find(t *testing.T, as []domain.Approval, scope domain.Scope) domain.Approval {
	t.Helper()
	for _, a := range as {
		if a.Scope == scope {
			return a
		}
	}
	t.Fatalf("no %s approval in %+v", scope, as)
	return domain.Approval{}
}

// AC: the Policy Evaluator only raises the AI's risk; rules are configured per project.
func TestEffectiveRiskUsesTheProjectPolicyAndOnlyRaises(t *testing.T) {
	t.Parallel()
	e := newEnv()
	ctx := t.Context()
	if r, _ := e.svc.EffectiveRisk(ctx, "p1", snapshot(domain.RiskL0, "db/migrations")); r != domain.RiskL2 {
		t.Fatalf("default policy: migrations = %s, want L2", r)
	}
	if r, _ := e.svc.EffectiveRisk(ctx, "p1", snapshot(domain.RiskL3, "docs")); r != domain.RiskL3 {
		t.Fatalf("L3 proposal lowered to %s", r)
	}
	if _, err := e.svc.SetPolicy(ctx, owner, "p1", defaultVersion, []domain.Rule{
		{Category: domain.CategoryPaths, Risk: domain.RiskL3, Patterns: []string{"billing/**"}},
	}); err != nil {
		t.Fatal(err)
	}
	if r, _ := e.svc.EffectiveRisk(ctx, "p1", snapshot(domain.RiskL1, "billing/invoice.go")); r != domain.RiskL3 {
		t.Fatalf("project rule: billing = %s, want L3", r)
	}
	if r, _ := e.svc.EffectiveRisk(ctx, "p1", snapshot(domain.RiskL1, "db/migrations")); r != domain.RiskL1 {
		t.Fatalf("project policy replaced the default: migrations = %s, want L1", r)
	}
}

func TestOnlyTheOwnerChangesThePolicy(t *testing.T) {
	t.Parallel()
	e := newEnv()
	ctx := t.Context()
	rules := []domain.Rule{{Category: domain.CategoryPaths, Risk: domain.RiskL3, Patterns: []string{"x/**"}}}
	for _, p := range []auth.Principal{admin, member} {
		if _, err := e.svc.SetPolicy(ctx, p, "p1", defaultVersion, rules); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s set policy = %v", p.Login, err)
		}
	}
	v, err := e.svc.Policy(ctx, admin, "p1")
	if err != nil || v.Custom || len(v.Policy.Rules) != len(domain.AllCategories) {
		t.Fatalf("admin reads the default policy = %+v, %v", v, err)
	}
	if _, err := e.svc.Policy(ctx, member, "p1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member reads policy = %v", err)
	}
	if _, err := e.svc.Policy(ctx, admin, "p9"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown project = %v", err)
	}
	if _, err := e.svc.SetPolicy(ctx, owner, "p1", defaultVersion, rules); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(e.audit.kinds(), KindPolicyUpdated) {
		t.Fatalf("audit = %v", e.audit.kinds())
	}
}

var defaultVersion = domain.DefaultPolicy().Version(false)

// KIN-593: swapping a category's paths for as many others weakens the gate as much as a lower level: the log names what
// went (first, as the audit page sorts by key) and what came.
func TestPolicyAuditNamesTheChangedPaths(t *testing.T) {
	t.Parallel()
	e := newEnv()
	rules := domain.DefaultPolicy().Rules
	rules[1].Patterns = []string{"**/*.sql", "db/**", "x/**"}
	rules[2].Patterns = nil
	v, err := e.svc.SetPolicy(t.Context(), owner, "p1", defaultVersion, rules)
	if err != nil {
		t.Fatal(err)
	}
	last := func() map[string]string { return redact.Fields(e.audit.entries[len(e.audit.entries)-1].Details) }
	want := map[string]string{"paths": "L2:4", "migrations": "L2:3", "security": "L3:0", "db_schema": "L2:3",
		"migrations_paths_dropped": "**/migrate/**; **/migrations/**", "migrations_paths_new": "db/**; x/**",
		"security_paths_dropped": "**/*.key; **/*.pem; **/*secret*; **/auth/**; **/crypto/**; **/secrets/**; **/security/**"}
	if got := last(); !maps.Equal(got, want) {
		t.Fatalf("details = %v, want %v", got, want)
	}

	// 32 long paths replaced in every category: each list is cut within one detail and says how many are left out.
	for round := range 2 {
		for i := range rules {
			rules[i].Patterns = nil
			for n := range domain.MaxPatterns {
				rules[i].Patterns = append(rules[i].Patterns, fmt.Sprintf("folder-%d/%02d-with-a-long-name/**", round, n))
			}
		}
		if v, err = e.svc.SetPolicy(t.Context(), owner, "p1", v.Version, rules); err != nil {
			t.Fatal(err)
		}
	}
	d := last()
	for _, key := range []string{"paths_paths_dropped", "paths_paths_new", "db_schema_paths_dropped", "db_schema_paths_new"} {
		m := regexp.MustCompile(`^folder-\d/00-.*\*\* \(\+(\d+) more\)$`).FindStringSubmatch(d[key])
		if m == nil || len(d[key]) > 512 {
			t.Fatalf("%s = %q (%d)", key, d[key], len(d[key]))
		}
		if left, _ := strconv.Atoi(m[1]); strings.Count(d[key], "; ")+1+left != domain.MaxPatterns {
			t.Fatalf("%s does not add up to %d: %q", key, domain.MaxPatterns, d[key])
		}
	}
}

// KIN-593: a dialog opened on older rules must not undo what somebody saved meanwhile, also the first own rules.
func TestSetPolicyRefusesAStaleVersion(t *testing.T) {
	t.Parallel()
	e := newEnv()
	ctx := t.Context()
	opened, err := e.svc.Policy(ctx, owner, "p1")
	if err != nil || opened.Version != defaultVersion {
		t.Fatalf("version = %q, %v", opened.Version, err)
	}
	strict := domain.DefaultPolicy().Rules
	strict[0].Risk = domain.RiskL3
	first, err := e.svc.SetPolicy(ctx, owner, "p1", opened.Version, strict)
	if err != nil {
		t.Fatal(err)
	}
	loose := domain.DefaultPolicy().Rules
	loose[0].Risk = domain.RiskL0
	if err := e.svc.CheckSetPolicy(ctx, owner, "p1", opened.Version, loose); !errors.Is(err, domain.ErrPolicyChanged) {
		t.Fatalf("check = %v", err)
	}
	if _, err := e.svc.SetPolicy(ctx, owner, "p1", opened.Version, loose); !errors.Is(err, domain.ErrPolicyChanged) {
		t.Fatalf("stale save = %v", err)
	}
	now, _ := e.svc.Policy(ctx, owner, "p1")
	if now.Version != first.Version || now.Policy.Rules[0].Risk != domain.RiskL3 {
		t.Fatalf("policy = %+v", now)
	}
	var ve *domain.ValidationError
	if _, err := e.svc.SetPolicy(ctx, owner, "p1", "", loose); !errors.As(err, &ve) || ve.Field != "version" {
		t.Fatalf("no version = %v", err)
	}
	if _, err := e.svc.SetPolicy(ctx, owner, "p1", now.Version, loose); err != nil {
		t.Fatal(err)
	}
}

// AC: L2/L3 need an execute approval and a separate integrate_dev request; L0/L1 get integrate_dev from the policy.
func TestPlanAcceptedRequestsApprovalsByRisk(t *testing.T) {
	t.Parallel()
	t.Run("L2", func(t *testing.T) {
		t.Parallel()
		e := newEnv()
		e.hold()
		e.submit(t, 1, snapshot(domain.RiskL0, "db/migrations"))
		p := e.pending(t)
		if len(p) != 2 {
			t.Fatalf("pending = %+v", p)
		}
		ex := find(t, p, domain.ScopeExecute)
		if ex.Risk != domain.RiskL2 || ex.ProposedRisk != domain.RiskL0 || ex.Revision != 1 || ex.PlanHash != hashOf(1) ||
			len(ex.Findings) == 0 || ex.TaskTitle != "Login" {
			t.Fatalf("execute approval = %+v", ex)
		}
		find(t, p, domain.ScopeIntegrateDev)
		if len(e.outbox.msgs) != 1 || e.outbox.msgs[0].Topic != TopicApprovalRequested ||
			!strings.Contains(string(e.outbox.msgs[0].Payload), ex.ID) {
			t.Fatalf("outbox = %+v", e.outbox.msgs)
		}
		if g, _ := e.svc.AuthorizeMerge(t.Context(), "t1"); g.Basis != "" {
			t.Fatal("L2 integrate_dev must wait for the Owner")
		}
	})
	t.Run("L1 asks the Owner without a Merge setting (KIN-508)", func(t *testing.T) {
		t.Parallel()
		e := newEnv()
		e.submit(t, 1, snapshot(domain.RiskL1, "docs"))
		p := e.pending(t)
		if len(p) != 1 || p[0].Scope != domain.ScopeIntegrateDev {
			t.Fatalf("L1 pending = %+v", p)
		}
		if g, _ := e.svc.AuthorizeMerge(t.Context(), "t1"); g.Basis != "" {
			t.Fatal("L1 must wait for the Owner when the project reviews merges")
		}
	})
	t.Run("L1", func(t *testing.T) {
		t.Parallel()
		e := newAutoEnv()
		e.set(t, dev)
		e.submit(t, 1, snapshot(domain.RiskL1, "docs"))
		if p := e.pending(t); len(p) != 0 {
			t.Fatalf("L1 pending = %+v", p)
		}
		all, _ := e.repo.ForTask(t.Context(), "t1")
		g := find(t, all, domain.ScopeIntegrateDev)
		if g.State != domain.StateApproved || g.Approver != domain.PolicyApprover {
			t.Fatalf("policy grant = %+v", g)
		}
		if g, _ := e.svc.AuthorizeMerge(t.Context(), "t1"); g.Basis == "" {
			t.Fatal("L1 integrates into dev by policy")
		}
		if len(e.outbox.msgs) != 0 {
			t.Fatalf("no notification for L1: %+v", e.outbox.msgs)
		}
	})
}

// AC: a new plan revision supersedes the pending approvals of older ones.
func TestNewRevisionSupersedesPendingApprovals(t *testing.T) {
	t.Parallel()
	e := newEnv()
	e.hold()
	e.submit(t, 1, snapshot(domain.RiskL2, "docs"))
	old := find(t, e.pending(t), domain.ScopeExecute)
	e.submit(t, 2, snapshot(domain.RiskL2, "docs", "web"))
	p := e.pending(t)
	if len(p) != 2 || find(t, p, domain.ScopeExecute).Revision != 2 {
		t.Fatalf("pending = %+v", p)
	}
	got, _ := e.repo.Get(t.Context(), old.ID)
	if got.State != domain.StateSuperseded {
		t.Fatalf("old approval = %s", got.State)
	}
	_, err := e.svc.Decide(t.Context(), owner, old.ID, DecideInput{Approve: true, Revision: 1, PlanHash: hashOf(1)})
	if !errors.Is(err, domain.ErrStaleRevision) {
		t.Fatalf("approving the superseded revision = %v", err)
	}
}

// AC: only the Owner decides; Member and Project Admin get 403 and nothing changes.
func TestOnlyTheOwnerDecides(t *testing.T) {
	t.Parallel()
	e := newEnv()
	e.hold()
	e.submit(t, 1, snapshot(domain.RiskL3, "docs"))
	ex := find(t, e.pending(t), domain.ScopeExecute)
	for _, p := range []auth.Principal{admin, member} {
		_, err := e.svc.Decide(t.Context(), p, ex.ID, DecideInput{Approve: true, Revision: 1, PlanHash: hashOf(1)})
		if !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s decide = %v", p.Login, err)
		}
	}
	if got, _ := e.repo.Get(t.Context(), ex.ID); got.State != domain.StatePending {
		t.Fatalf("state = %s", got.State)
	}
	a, err := e.svc.Decide(t.Context(), owner, ex.ID, DecideInput{Approve: true, Revision: 1, PlanHash: hashOf(1), Comment: "ok"})
	if err != nil || a.State != domain.StateApproved || a.Approver != "owner" || a.ApproverID != owner.UserID {
		t.Fatalf("owner approve = %+v, %v", a, err)
	}
	if task, _ := e.wf.Task(t.Context(), "t1"); task.State != "READY" {
		t.Fatalf("task = %s, want READY", task.State)
	}
	if !slices.Contains(e.audit.kinds(), KindApproved) {
		t.Fatalf("audit = %v", e.audit.kinds())
	}
	// execute ≠ integrate_dev
	if g, _ := e.svc.AuthorizeMerge(t.Context(), "t1"); g.Basis != "" {
		t.Fatal("approving execute must not approve integrate_dev")
	}
}

// AC: approve/reject take planRevision + planHash; a revision that is no longer current is 409 and nothing is
// approved.
func TestDecidingAStaleRevisionApprovesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv()
	e.hold()
	e.submit(t, 1, snapshot(domain.RiskL2, "docs"))
	ex := find(t, e.pending(t), domain.ScopeExecute)
	for _, in := range []DecideInput{
		{Approve: true, Revision: 2, PlanHash: hashOf(1)},
		{Approve: true, Revision: 1, PlanHash: hashOf(2)},
		{Approve: false, Revision: 0, PlanHash: "", Comment: "no"},
	} {
		if _, err := e.svc.Decide(t.Context(), owner, ex.ID, in); !errors.Is(err, domain.ErrStaleRevision) {
			t.Fatalf("decide %+v = %v", in, err)
		}
	}
	// The workflow moved on (e.g. the plan chat created revision 2) but the event has not arrived yet: the
	// workflow's own check refuses and the approval stays pending.
	e.wf.mu.Lock()
	e.wf.tasks["t1"].PlanRevision = 2
	e.wf.revisions["t1"] = append(e.wf.revisions["t1"], RevisionRef{Number: 2, Hash: hashOf(2), Risk: domain.RiskL2})
	e.wf.mu.Unlock()
	if _, err := e.svc.Decide(t.Context(), owner, ex.ID, DecideInput{Approve: true, Revision: 1, PlanHash: hashOf(1)}); !errors.Is(err, domain.ErrStaleRevision) {
		t.Fatalf("decide behind the workflow = %v", err)
	}
	all, _ := e.repo.ForTask(t.Context(), "t1")
	for _, a := range all {
		if a.State == domain.StateApproved {
			t.Fatalf("an approval was created: %+v", a)
		}
	}
}

func TestRejectNeedsACommentAndReturnsTheTaskToAnalysis(t *testing.T) {
	t.Parallel()
	e := newEnv()
	e.hold()
	e.submit(t, 1, snapshot(domain.RiskL2, "docs"))
	ex := find(t, e.pending(t), domain.ScopeExecute)
	var ve *domain.ValidationError
	if _, err := e.svc.Decide(t.Context(), owner, ex.ID, DecideInput{Revision: 1, PlanHash: hashOf(1)}); !errors.As(err, &ve) {
		t.Fatalf("reject without comment = %v", err)
	}
	a, err := e.svc.Decide(t.Context(), owner, ex.ID, DecideInput{Revision: 1, PlanHash: hashOf(1), Comment: "split it"})
	if err != nil || a.State != domain.StateRejected || a.Comment != "split it" {
		t.Fatalf("reject = %+v, %v", a, err)
	}
	if task, _ := e.wf.Task(t.Context(), "t1"); task.State != "ANALYZING" {
		t.Fatalf("task = %s", task.State)
	}
}

// AC: integrate_dev for L2/L3 is a separate Owner decision, possible once the task is verified.
func TestIntegrateDevIsDecidedAfterVerification(t *testing.T) {
	t.Parallel()
	e := newEnv()
	e.submit(t, 1, snapshot(domain.RiskL2, "docs"))
	in := find(t, e.pending(t), domain.ScopeIntegrateDev)
	dec := DecideInput{Approve: true, Revision: 1, PlanHash: hashOf(1)}
	if _, err := e.svc.Decide(t.Context(), owner, in.ID, dec); !errors.Is(err, domain.ErrNotReady) {
		t.Fatalf("integrate_dev before verification = %v", err)
	}
	e.wf.mu.Lock()
	e.wf.tasks["t1"].State = TaskVerifying
	e.wf.mu.Unlock()
	if _, err := e.svc.Decide(t.Context(), owner, in.ID, dec); err != nil {
		t.Fatal(err)
	}
	if g, _ := e.svc.AuthorizeMerge(t.Context(), "t1"); g.Basis == "" {
		t.Fatal("integrate_dev approved")
	}
}

func TestClosedTaskSupersedesPendingApprovals(t *testing.T) {
	t.Parallel()
	e := newEnv()
	e.submit(t, 1, snapshot(domain.RiskL2, "docs"))
	if err := e.svc.TaskClosed(t.Context(), "t1"); err != nil {
		t.Fatal(err)
	}
	if p := e.pending(t); len(p) != 0 {
		t.Fatalf("pending after close = %+v", p)
	}
}

// KIN-611: a merge on GitHub closes the approvals it made moot with that reason, never as approved: the other ones stay
// while pull requests are left.
func TestAMergeOnGitHubClosesTheMootApprovals(t *testing.T) {
	t.Parallel()
	held := newEnv()
	held.runningStep(t)
	if _, err := held.svc.CheckChanges(t.Context(), StepChanges{StepID: "s1", RunnerID: "r1", Fence: 1, Missing: true}); err != nil {
		t.Fatal(err)
	}
	asked := len(held.pending(t))
	for _, c := range []struct {
		step string
		left int
	}{{"s2", asked}, {"s1", asked - 1}} { // the held step's question belongs to it alone
		if err := held.svc.MergedOnGitHub(t.Context(), "t1", c.step, false); err != nil {
			t.Fatal(err)
		}
		if p := held.pending(t); asked == 0 || len(p) != c.left {
			t.Fatalf("merge of %s: pending %+v, want %d", c.step, p, c.left)
		}
	}
	e, a := verified(t)
	if err := e.svc.MergedOnGitHub(t.Context(), "t1", "s1", false); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := e.svc.PendingMerge(t.Context(), "t1"); err != nil || !ok {
		t.Fatalf("the approval for the rest was closed: %v", err)
	}
	if err := e.svc.MergedOnGitHub(t.Context(), "t1", "s1", true); err != nil {
		t.Fatal(err)
	}
	if p := e.pending(t); len(p) != 0 {
		t.Fatalf("pending %+v", p)
	}
	got, err := e.svc.Get(t.Context(), owner, a.ID)
	if err != nil || got.Approval.State != domain.StateSuperseded {
		t.Fatalf("approval %+v %v", got, err)
	}
	last := e.audit.entries[len(e.audit.entries)-1]
	if last.Kind != KindSuperseded || last.Details["reasonCode"] != ReasonMergedOnGitHub {
		t.Fatalf("audit %+v", last)
	}
}

func (e env) runningStep(t *testing.T) {
	t.Helper()
	e.submit(t, 1, snapshot(domain.RiskL1, "internal/api"))
	e.wf.mu.Lock()
	e.wf.tasks["t1"].State = TaskRunning
	e.wf.steps["s1"] = StepRef{StepID: "s1", TaskID: "t1", Key: "backend", Repository: "api", Revision: 1,
		PlanHash: hashOf(1), Risk: domain.RiskL1, Scope: []string{"internal/api"}}
	e.wf.mu.Unlock()
}

// KIN-514: files outside the plan scope are reported for the diff summary but never stop the step or ask the Owner.
func TestOutOfScopeFilesNoStop(t *testing.T) {
	t.Parallel()
	for name, ch := range map[string]StepChanges{
		"in scope":   {Changed: []string{"internal/api/h.go"}},
		"outside":    {Changed: []string{"internal/api/h.go", "web/app.ts", "internal/api/auth/token.go"}},
		"invalid":    {Changed: []string{"../outside", "web/a.ts"}},
		"unreported": {Changed: []string{"internal/api/a.go"}, Unreported: 7},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newEnv()
			e.runningStep(t)
			before := len(e.pending(t))
			ch.StepID, ch.RunnerID, ch.Fence = "s1", "r1", 1
			if _, err := e.svc.CheckChanges(t.Context(), ch); err != nil {
				t.Fatal(err)
			}
			if len(e.wf.held) != 0 || len(e.pending(t)) != before {
				t.Fatalf("held %v, pending %d -> %d", e.wf.held, before, len(e.pending(t)))
			}
		})
	}
}

// The files outside the scope stay known: the returned violation feeds the diff summary.
func TestOutOfScopeFilesAreStillReported(t *testing.T) {
	t.Parallel()
	e := newEnv()
	e.runningStep(t)
	v, err := e.svc.CheckChanges(t.Context(), StepChanges{StepID: "s1", RunnerID: "r1", Fence: 1,
		Changed: []string{"internal/api/h.go", "web/app.ts"}, Unreported: 2})
	if err != nil || !slices.Equal(v.Outside, []string{"web/app.ts", "(+2 unreported)"}) {
		t.Fatalf("violation = %+v, %v", v.Outside, err)
	}
	files := make([]string, MaxChangedFiles+3)
	for i := range files {
		files[i] = fmt.Sprintf("internal/api/f%d.go", i)
	}
	if v, err = e.svc.CheckChanges(t.Context(), StepChanges{StepID: "s1", RunnerID: "r1", Fence: 1, Changed: files}); err != nil ||
		v.Empty() {
		t.Fatalf("overlong report = %+v, %v", v.Outside, err)
	}
}

// KIN-97: any revision of a task with its diff, for everyone who sees the task (Members included, unlike approvals);
// another project's task is not found.
func TestRevisionDiffFollowsTaskAccess(t *testing.T) {
	t.Parallel()
	e := newEnv()
	ctx := t.Context()
	e.submit(t, 1, snapshot(domain.RiskL0, "docs"))
	e.submit(t, 2, snapshot(domain.RiskL0, "docs", "web"))
	e.submit(t, 3, snapshot(domain.RiskL1, "web"))

	for _, p := range []auth.Principal{owner, admin, member} {
		d, err := e.svc.RevisionDiff(ctx, p, "t1", 3, 0)
		if err != nil || d.Task.ID != "t1" || d.Revision.Number != 3 || d.Previous == nil || d.Previous.Number != 2 {
			t.Fatalf("%s: diff = %+v, %v", p.Login, d, err)
		}
		if len(d.Changes) != 2 { // risk L0 -> L1, scope -docs
			t.Fatalf("%s: changes = %+v", p.Login, d.Changes)
		}
	}
	// Any two revisions: 3 against 1.
	d, err := e.svc.RevisionDiff(ctx, owner, "t1", 3, 1)
	if err != nil || d.Previous.Number != 1 {
		t.Fatalf("diff against 1 = %+v, %v", d, err)
	}
	// The first revision has nothing to compare with.
	d, err = e.svc.RevisionDiff(ctx, member, "t1", 1, 0)
	if err != nil || d.Previous != nil || len(d.Changes) != 0 || d.Revision.Number != 1 {
		t.Fatalf("first revision = %+v, %v", d, err)
	}

	stranger := auth.Principal{UserID: "u-x", Login: "x"}
	for name, call := range map[string]func() error{
		"stranger":     func() error { _, err := e.svc.RevisionDiff(ctx, stranger, "t1", 2, 0); return err },
		"unknown task": func() error { _, err := e.svc.RevisionDiff(ctx, owner, "nope", 1, 0); return err },
		"revision 0":   func() error { _, err := e.svc.RevisionDiff(ctx, owner, "t1", 0, 0); return err },
		"revision 4":   func() error { _, err := e.svc.RevisionDiff(ctx, owner, "t1", 4, 0); return err },
		"base 9":       func() error { _, err := e.svc.RevisionDiff(ctx, owner, "t1", 2, 9); return err },
	} {
		if err := call(); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s: err = %v, want not found", name, err)
		}
	}
	var ve *domain.ValidationError
	if _, err := e.svc.RevisionDiff(ctx, owner, "t1", 2, 2); !errors.As(err, &ve) || ve.Field != "base" {
		t.Fatalf("base = revision: err = %v", err)
	}
}

// Acceptance (KIN-106, KIN-24 note): a task that reaches VERIFYING with a pending integrate_dev approval of its
// revision notifies the Owner (telegram.approval_requested, scope integrate_dev) once; nothing is sent for an L1
// task (granted by policy), for another revision or for an approval already decided.
func TestVerifyingWithAPendingMergeApprovalNotifiesTheOwner(t *testing.T) {
	t.Parallel()
	e := newEnv()
	e.submit(t, 1, snapshot(domain.RiskL2, "docs"))
	in := find(t, e.pending(t), domain.ScopeIntegrateDev)
	before := len(e.outbox.msgs)
	if err := e.svc.TaskVerifying(t.Context(), "t1", 2); err != nil || len(e.outbox.msgs) != before {
		t.Fatalf("another revision: %v %+v", err, e.outbox.msgs)
	}
	for range 2 { // a CI fix round returns the task to VERIFYING again
		if err := e.svc.TaskVerifying(t.Context(), "t1", 1); err != nil {
			t.Fatal(err)
		}
	}
	var sent []string
	for _, m := range e.outbox.msgs[before:] {
		if m.Topic == TopicApprovalRequested {
			sent = append(sent, string(m.Payload))
		}
	}
	if len(sent) != 1 || !strings.Contains(sent[0], in.ID) || !strings.Contains(sent[0], `"scope":"integrate_dev"`) {
		t.Fatalf("notifications %v", sent)
	}
	l1 := newAutoEnv() // Merge on: the risk policy merges L1, nobody is asked
	l1.set(t, dev)
	l1.submit(t, 1, snapshot(domain.RiskL1, "docs"))
	if err := l1.svc.TaskVerifying(t.Context(), "t1", 1); err != nil || len(l1.outbox.msgs) != 0 {
		t.Fatalf("L1: %v %+v", err, l1.outbox.msgs)
	}
}

// KIN-78 (kept by KIN-514): an attempt that worked in a worktree and completed without a final changes report still
// stops the step: what it changed is unknown.
func TestMissingChangesReportStopsTheStep(t *testing.T) {
	t.Parallel()
	e := newEnv()
	e.runningStep(t)
	v, err := e.svc.CheckChanges(t.Context(), StepChanges{StepID: "s1", RunnerID: "r1", Fence: 1, Missing: true})
	if err != nil || !slices.Equal(v.Outside, []string{MissingChangesReport}) || len(e.wf.held) != 1 ||
		e.wf.holdMsgs[0] != "no changes report from the attempt" {
		t.Fatalf("missing report = %+v, %v (held %v %q)", v.Outside, err, e.wf.held, e.wf.holdMsgs)
	}
	req := find(t, e.pending(t), domain.ScopeExecute)
	if req.Reason != domain.ReasonScopeExceeded || !slices.Equal(req.Paths, []string{MissingChangesReport}) {
		t.Fatalf("request %+v", req)
	}
}

// KIN-514: sensitive files change the merge's risk (see TestFull_L1PlanTouchingL3PathWaitsForOwnerAtMerge), never stop the step.
func TestSensitivePathsDoNotStopTheStep(t *testing.T) {
	t.Parallel()
	e := newEnv()
	e.runningStep(t)
	v, err := e.svc.CheckChanges(t.Context(), StepChanges{StepID: "s1", RunnerID: "r1", Fence: 1,
		Changed: []string{"internal/api/h.go", "internal/api/auth/token.go", ".github/workflows/ci.yml"}})
	if err != nil || len(e.wf.held) != 0 {
		t.Fatalf("%+v %v held %v", v, err, e.wf.held)
	}
	for _, a := range e.pending(t) {
		if a.Reason == domain.ReasonScopeExceeded {
			t.Fatalf("asked: %+v", a)
		}
	}
}

// KIN-597: a reset drops the project's own rules instead of storing a copy of the defaults, so later changes of
// DefaultPolicy reach the project; the audit names what went and came.
func TestResetPolicyReturnsTheProjectToTheDefaults(t *testing.T) {
	t.Parallel()
	e := newEnv()
	ctx := t.Context()
	own := []domain.Rule{{Category: domain.CategoryPaths, Risk: domain.RiskL3, Patterns: []string{"billing/**"}}}
	saved, err := e.svc.SetPolicy(ctx, owner, "p1", defaultVersion, own)
	if err != nil {
		t.Fatal(err)
	}

	v, err := e.svc.ResetPolicy(ctx, owner, "p1", saved.Version, defaultVersion)
	if err != nil || v.Custom || v.Version != defaultVersion {
		t.Fatalf("reset = %+v, %v", v, err)
	}
	if _, custom, err := e.svc.Repo.Policy(ctx, "p1"); custom || err != nil {
		t.Fatalf("stored rules remain: %v %v", custom, err)
	}
	if r, _ := e.svc.EffectiveRisk(ctx, "p1", snapshot(domain.RiskL0, "db/migrations")); r != domain.RiskL2 {
		t.Fatalf("default migrations = %s, want L2", r)
	}
	last := e.audit.entries[len(e.audit.entries)-1]
	d := redact.Fields(last.Details)
	if last.Kind != KindPolicyReset || last.Actor.ID != owner.UserID || d["paths_paths_dropped"] != "billing/**" ||
		d["paths"] != "L2:4" || !strings.Contains(d["security_paths_new"], "**/auth/**") {
		t.Fatalf("audit = %s %v", last.Kind, d)
	}

	// Following the defaults already: nothing to drop, nothing to record.
	n := len(e.audit.entries)
	if v, err = e.svc.ResetPolicy(ctx, owner, "p1", defaultVersion, defaultVersion); err != nil || v.Custom || len(e.audit.entries) != n {
		t.Fatalf("second reset = %+v, %v, %d entries", v, err, len(e.audit.entries))
	}
}

// KIN-597: the reset needs the same right and the same version as saving.
func TestResetPolicyRefusesWhatSavingRefuses(t *testing.T) {
	t.Parallel()
	e := newEnv()
	ctx := t.Context()
	saved, err := e.svc.SetPolicy(ctx, owner, "p1", defaultVersion,
		[]domain.Rule{{Category: domain.CategoryPaths, Risk: domain.RiskL3, Patterns: []string{"billing/**"}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []auth.Principal{admin, member} {
		if _, err := e.svc.ResetPolicy(ctx, p, "p1", saved.Version, defaultVersion); !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("%s reset = %v", p.Login, err)
		}
	}
	var ve *domain.ValidationError
	if err := e.svc.CheckResetPolicy(ctx, owner, "p1", "", defaultVersion); !errors.As(err, &ve) || ve.Field != "version" {
		t.Fatalf("no version = %v", err)
	}
	if err := e.svc.CheckResetPolicy(ctx, owner, "p1", defaultVersion, defaultVersion); !errors.Is(err, domain.ErrPolicyChanged) {
		t.Fatalf("stale check = %v", err)
	}
	if _, err := e.svc.ResetPolicy(ctx, owner, "p1", defaultVersion, defaultVersion); !errors.Is(err, domain.ErrPolicyChanged) {
		t.Fatalf("stale reset = %v", err)
	}
	if _, err := e.svc.ResetPolicy(ctx, owner, "p9", saved.Version, defaultVersion); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown project = %v", err)
	}
	if v, err := e.svc.Policy(ctx, owner, "p1"); err != nil || !v.Custom {
		t.Fatalf("rules lost = %+v, %v", v, err)
	}
}

// KIN-597: the dialog showed the defaults of one version of the server; a reset onto other defaults is refused.
func TestResetPolicyRefusesDefaultsThePersonDidNotSee(t *testing.T) {
	t.Parallel()
	e := newEnv()
	ctx := t.Context()
	saved, err := e.svc.SetPolicy(ctx, owner, "p1", defaultVersion,
		[]domain.Rule{{Category: domain.CategoryPaths, Risk: domain.RiskL3, Patterns: []string{"billing/**"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ResetPolicy(ctx, owner, "p1", saved.Version, "older"); !errors.Is(err, domain.ErrPolicyChanged) {
		t.Fatalf("other defaults = %v", err)
	}
	var ve *domain.ValidationError
	if err := e.svc.CheckResetPolicy(ctx, owner, "p1", saved.Version, ""); !errors.As(err, &ve) || ve.Field != "defaultsVersion" {
		t.Fatalf("no defaults version = %v", err)
	}
	if v, err := e.svc.Policy(ctx, owner, "p1"); err != nil || !v.Custom {
		t.Fatalf("rules lost = %+v, %v", v, err)
	}
}

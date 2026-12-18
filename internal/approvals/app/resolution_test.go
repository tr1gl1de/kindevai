package app

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
)

func resolutionIn(round int, beyond bool) ResolutionInput {
	return ResolutionInput{TaskID: "t1", StepID: "st1", StepKey: "s1", Repository: "acme/api", Files: []string{"api/x.go"},
		Resolution: domain.Resolution{Round: round, Summary: "kept both handlers\u202e evil", Tests: "passed", Reviewed: true,
			Beyond: beyond}}
}

func authorize(t *testing.T, e env, in ResolutionInput) (bool, string) {
	t.Helper()
	ok, why, err := e.svc.AuthorizeResolution(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	return ok, why
}

func resolutionApprovals(t *testing.T, e env) []domain.Approval {
	t.Helper()
	all, _ := e.repo.ForTask(t.Context(), "t1")
	var out []domain.Approval
	for _, a := range all {
		if a.Reason == domain.ReasonConflictResolved {
			out = append(out, a)
		}
	}
	return out
}

// KIN-389: a resolution inside the task's autonomy (here an L1 plan the policy merges) is merged without asking.
func TestAResolutionFollowsTheTasksAutonomy(t *testing.T) {
	t.Parallel()
	ae := newAutoEnv()
	ae.set(t, dev)
	e := ae.env
	e.submit(t, 1, snapshot(domain.RiskL1, "docs"))
	if ok, why := authorize(t, e, resolutionIn(1, false)); !ok || why != "" {
		t.Fatalf("ok %v why %q", ok, why)
	}
	if got := resolutionApprovals(t, e); len(got) != 0 {
		t.Fatalf("asked %+v", got)
	}
}

// KIN-389: a resolution beyond the limits asks the Owner once, with the plain summary (cleaned of control characters);
// the Owner's approval lets it merge, a later round asks again and the earlier question is superseded.
func TestAResolutionBeyondTheLimitsAsksTheOwner(t *testing.T) {
	t.Parallel()
	ae := newAutoEnv()
	ae.set(t, dev)
	e := ae.env
	e.submit(t, 1, snapshot(domain.RiskL1, "docs"))
	before := len(e.outbox.msgs)
	for range 2 {
		if ok, why := authorize(t, e, resolutionIn(1, true)); ok || why != ResolutionWaits {
			t.Fatalf("ok %v why %q", ok, why)
		}
	}
	got := resolutionApprovals(t, e)
	if len(got) != 1 || len(e.outbox.msgs) != before+1 {
		t.Fatalf("approvals %+v, notifications %d", got, len(e.outbox.msgs)-before)
	}
	a := got[0]
	if a.Scope != domain.ScopeIntegrateDev || a.StepKey != "s1" || a.Resolution == nil || a.Resolution.Round != 1 ||
		a.Resolution.Summary != "kept both handlers evil" || a.Resolution.Repository != "acme/api" || len(a.Paths) != 1 {
		t.Fatalf("approval %+v %+v", a, a.Resolution)
	}
	e.wf.tasks["t1"].State = TaskVerifying
	if _, err := e.svc.Decide(t.Context(), owner, a.ID, DecideInput{Approve: true, Revision: 1, PlanHash: hashOf(1)}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := authorize(t, e, resolutionIn(1, true)); !ok {
		t.Fatal("the approved resolution is held")
	}
	if g, _ := e.svc.AuthorizeMerge(t.Context(), "t1"); g.Basis != MergeByRiskPolicy {
		t.Fatalf("a resolution's approval changed the plan's merge grant: %+v", g)
	}
	if ok, _ := authorize(t, e, resolutionIn(2, true)); ok {
		t.Fatal("a later round is covered by the earlier approval")
	}
}

// KIN-389: the Owner's earlier approval of the merge covered other code, so a resolution asks again; a rejection
// holds the merge with the Owner's words.
func TestAResolutionAfterTheOwnersMergeApprovalAsksAgain(t *testing.T) {
	t.Parallel()
	e := newEnv()
	e.submit(t, 1, snapshot(domain.RiskL3, "docs"))
	e.wf.tasks["t1"].State = TaskVerifying
	merge := find(t, e.pending(t), domain.ScopeIntegrateDev)
	if _, err := e.svc.Decide(t.Context(), owner, merge.ID, DecideInput{Approve: true, Revision: 1, PlanHash: hashOf(1)}); err != nil {
		t.Fatal(err)
	}
	if ok, why := authorize(t, e, resolutionIn(1, false)); ok || why != ResolutionWaits {
		t.Fatalf("ok %v why %q", ok, why)
	}
	a := resolutionApprovals(t, e)[0]
	if _, err := e.svc.Decide(t.Context(), owner, a.ID, DecideInput{Approve: false, Revision: 1, PlanHash: hashOf(1),
		Comment: "do it by hand"}); err != nil {
		t.Fatal(err)
	}
	if ok, why := authorize(t, e, resolutionIn(1, false)); ok || why != ResolutionRejected+": do it by hand" {
		t.Fatalf("ok %v why %q", ok, why)
	}
}

// KIN-384 + KIN-389: a member's task always asks the Owner about a resolution, whatever the autonomy.
func TestAMembersTaskAsksAboutAResolution(t *testing.T) {
	t.Parallel()
	e, _ := memberEnv(t, domain.Autonomy{Start: true, Merge: true}, false)
	e.submit(t, 1, snapshot(domain.RiskL1, "docs"))
	if ok, why := authorize(t, e.env, resolutionIn(1, false)); ok || why != ResolutionWaits {
		t.Fatalf("ok %v why %q", ok, why)
	}
}

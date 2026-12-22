package app

import (
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
)

// KIN-620: a really changed file whose path holds what a person cannot see escapes every policy glob. It raises the
// merge to L3, so the Owner decides, and the card shows it quoted.
func TestDisguisedChangedPathNeedsTheOwnerAtL3(t *testing.T) {
	t.Parallel()
	e, _ := verified(t)
	e.wf.changed = map[string][]ChangedFiles{"t1": {{Repository: "api", Head: "h1", Files: []string{"internal/au\u200dth/x.go"}}}}
	m, ok, err := e.svc.MergeReview(t.Context(), "t1")
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	want := `"internal/au\u200dth/x.go"`
	if m.Risk != domain.RiskL3 || !slices.Equal(m.Sensitive, []string{want}) || !slices.Contains(m.Outside, want) {
		t.Fatalf("risk %s sensitive %q outside %q", m.Risk, m.Sensitive, m.Outside)
	}
	g, err := e.svc.AuthorizeMerge(t.Context(), "t1")
	if err != nil || g.Basis != "" {
		t.Fatalf("merge grant %+v %v", g, err)
	}
}

// A conflict resolution is asked about at the risk of what was really changed, not the plan's.
func TestAResolutionIsAskedAtTheRiskOfTheChanges(t *testing.T) {
	t.Parallel()
	ae := newAutoEnv()
	ae.set(t, dev)
	e := ae.env
	e.submit(t, 1, snapshot(domain.RiskL1, "docs"))
	e.wf.changed = map[string][]ChangedFiles{"t1": {{Repository: "api", Head: "h1", Files: []string{"au\u200dth/x.go"}}}}
	if ok, why := authorize(t, e, resolutionIn(1, false)); ok || why != ResolutionWaits {
		t.Fatalf("ok %v why %q", ok, why)
	}
	if got := resolutionApprovals(t, e); len(got) != 1 || got[0].Risk != domain.RiskL3 {
		t.Fatalf("asked %+v", got)
	}
}

package app

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
)

// verified submits an L2 plan, takes the task to VERIFYING and returns its pending merge approval.
func verified(t *testing.T) (env, domain.Approval) {
	t.Helper()
	e := newEnv()
	e.submit(t, 1, snapshot(domain.RiskL2, "db/migrations"))
	e.wf.mu.Lock()
	e.wf.tasks["t1"].State = TaskVerifying
	e.wf.mu.Unlock()
	a, ok, err := e.svc.PendingMerge(t.Context(), "t1")
	if err != nil || !ok {
		t.Fatalf("pending merge %v %v", ok, err)
	}
	return e, a
}

func rework(a domain.Approval, comment string) ReworkInput {
	return ReworkInput{Revision: a.Revision, PlanHash: a.PlanHash, Comment: comment}
}

func TestReviewRework_RequiresComment(t *testing.T) {
	t.Parallel()
	e, a := verified(t)
	for _, c := range []string{"", "   \n", strings.Repeat("x", MaxReworkComment+1)} {
		var ve *domain.ValidationError
		if _, err := e.svc.Rework(t.Context(), owner, "t1", rework(a, c)); !errors.As(err, &ve) || ve.Field != "comment" {
			t.Fatalf("%.10q: %v", c, err)
		}
	}
	if len(e.wf.reworked) != 0 || len(e.pending(t)) == 0 {
		t.Fatal("a refused rework changed something")
	}
}

func TestReviewRework_OwnerOnly(t *testing.T) {
	t.Parallel()
	e, a := verified(t)
	if _, err := e.svc.Rework(t.Context(), admin, "t1", rework(a, "fix it")); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("admin: %v", err)
	}
	if _, err := e.svc.Rework(t.Context(), member, "t1", rework(a, "fix it")); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	if len(e.wf.reworked) != 0 {
		t.Fatal("reworked")
	}
}

// AC3: the old approval is closed, the step reopened with the comment, audited; a new request follows on VERIFYING.
func TestReviewRework_ClosesApprovalAndReopensStep(t *testing.T) {
	t.Parallel()
	e, a := verified(t)
	got, err := e.svc.Rework(t.Context(), owner, "t1", rework(a, "  rename the helper "))
	if err != nil {
		t.Fatal(err)
	}
	if got.State != domain.StateSuperseded || !slices.Equal(e.wf.reworked, []string{"rename the helper"}) {
		t.Fatalf("approval %s reworked %v", got.State, e.wf.reworked)
	}
	if k := e.audit.kinds(); !slices.Contains(k, KindReworked) {
		t.Fatalf("audit %v", k)
	}
	// The task returns to VERIFYING: the merge into dev is asked again, a rejected plan would not be.
	if err := e.svc.TaskVerifying(t.Context(), "t1", 1); err != nil {
		t.Fatal(err)
	}
	next, ok, err := e.svc.PendingMerge(t.Context(), "t1")
	if err != nil || !ok || next.ID == a.ID {
		t.Fatalf("new request %+v %v %v", next, ok, err)
	}
}

func TestReviewRework_BudgetExhausted(t *testing.T) {
	t.Parallel()
	e, a := verified(t)
	e.wf.reworkErr = domain.ErrReworkExhausted
	if _, err := e.svc.Rework(t.Context(), owner, "t1", rework(a, "again")); !errors.Is(err, domain.ErrReworkExhausted) {
		t.Fatalf("%v", err)
	}
	if p, ok, _ := e.svc.PendingMerge(t.Context(), "t1"); !ok || p.ID != a.ID {
		t.Fatal("the approval is no longer pending: the task must keep waiting")
	}
}

// A double click makes one round; a stale revision/hash is refused.
func TestReviewRework_Idempotent(t *testing.T) {
	t.Parallel()
	e, a := verified(t)
	if _, err := e.svc.Rework(t.Context(), owner, "t1", rework(a, "once")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Rework(t.Context(), owner, "t1", rework(a, "once")); !errors.Is(err, domain.ErrNotReady) {
		t.Fatalf("second click: %v", err)
	}
	if len(e.wf.reworked) != 1 {
		t.Fatalf("rounds %d", len(e.wf.reworked))
	}
	e2, a2 := verified(t)
	in := rework(a2, "x")
	in.PlanHash = hashOf(9)
	if _, err := e2.svc.Rework(t.Context(), owner, "t1", in); !errors.Is(err, domain.ErrStaleRevision) {
		t.Fatalf("stale: %v", err)
	}
}

// Rework never approves or merges anything: the approval is superseded, not approved.
func TestReviewRework_NeverApprovesOrMerges(t *testing.T) {
	t.Parallel()
	e, a := verified(t)
	got, err := e.svc.Rework(t.Context(), owner, "t1", rework(a, "no"))
	if err != nil || got.State == domain.StateApproved {
		t.Fatalf("%+v %v", got, err)
	}
	if g, err := e.svc.AuthorizeMerge(t.Context(), "t1"); err != nil || g.Basis != "" {
		t.Fatalf("merge grant %+v %v", g, err)
	}
}

func TestMergeReview_FingerprintSensitiveAndOutsidePlan(t *testing.T) {
	t.Parallel()
	e, _ := verified(t)
	e.wf.changed = map[string][]ChangedFiles{"t1": {{Repository: "api", Head: "h1", Files: []string{"db/migrations/001.sql", "README.md"}}}}
	m, ok, err := e.svc.MergeReview(t.Context(), "t1")
	if err != nil || !ok || m.Fingerprint == "" {
		t.Fatalf("%+v %v %v", m, ok, err)
	}
	if !slices.Contains(m.Outside, "README.md") || slices.Contains(m.Outside, "db/migrations/001.sql") {
		t.Fatalf("outside %v", m.Outside)
	}
	if !slices.Contains(m.Sensitive, "db/migrations/001.sql") {
		t.Fatalf("sensitive %v", m.Sensitive)
	}
}

// The Merge button sends the fingerprint of the diff the card showed: a diff that moved since is refused as stale,
// the approval stays pending and a fresh card carries the new fingerprint.
func TestReviewCard_MergeWithStaleFingerprintIsRefusedAndCardRefreshed(t *testing.T) {
	t.Parallel()
	e, a := verified(t)
	e.wf.changed = map[string][]ChangedFiles{"t1": {{Repository: "api", Head: "h1", Files: []string{"db/migrations/001.sql"}}}}
	shown, _, err := e.svc.MergeReview(t.Context(), "t1")
	if err != nil {
		t.Fatal(err)
	}
	e.wf.setHead("t1", "h2") // the agent pushed again after the Owner opened the card
	in := DecideInput{Approve: true, Revision: a.Revision, PlanHash: a.PlanHash, Reviewed: shown.Fingerprint}
	if _, err := e.svc.Decide(t.Context(), owner, a.ID, in); !errors.Is(err, domain.ErrStaleRevision) {
		t.Fatalf("stale approve: %v", err)
	}
	fresh, ok, err := e.svc.MergeReview(t.Context(), "t1")
	if err != nil || !ok || fresh.Fingerprint == shown.Fingerprint || fresh.Approval.State != domain.StatePending {
		t.Fatalf("refreshed card %+v %v %v", fresh, ok, err)
	}
	in.Reviewed = fresh.Fingerprint
	if got, err := e.svc.Decide(t.Context(), owner, a.ID, in); err != nil || got.State != domain.StateApproved {
		t.Fatalf("approve of the refreshed card: %+v %v", got, err)
	}
}

// Pinned: an approve without `reviewed` binds the approval to the changes as they are at the click (the Telegram and
// Mini App approve do not send one yet); with one, the changes must be the ones the Owner saw.
func TestDecide_WithoutReviewedBindsTheDiffAtClickTime(t *testing.T) {
	t.Parallel()
	e, a := verified(t)
	e.wf.changed = map[string][]ChangedFiles{"t1": {{Repository: "api", Head: "h1", Files: []string{"a.go"}}}}
	got, err := e.svc.Decide(t.Context(), owner, a.ID, DecideInput{Approve: true, Revision: a.Revision, PlanHash: a.PlanHash})
	if err != nil || got.Reviewed != fingerprint(e.wf.changed["t1"]) {
		t.Fatalf("%+v %v", got, err)
	}
}

// The approvals page binds its approve to what it shows: the detail carries the fingerprint of a pending merge.
func TestGet_PendingMergeCarriesTheFingerprint(t *testing.T) {
	t.Parallel()
	e, a := verified(t)
	e.wf.changed = map[string][]ChangedFiles{"t1": {{Repository: "api", Head: "h1", Files: []string{"a.go"}}}}
	d, err := e.svc.Get(t.Context(), owner, a.ID)
	if err != nil || d.Fingerprint == "" || d.Fingerprint != fingerprint(e.wf.changed["t1"]) {
		t.Fatalf("%q %v", d.Fingerprint, err)
	}
	e.wf.setHead("t1", "h2")
	if d2, _ := e.svc.Get(t.Context(), owner, a.ID); d2.Fingerprint == d.Fingerprint {
		t.Fatal("the fingerprint did not follow the diff")
	}
}

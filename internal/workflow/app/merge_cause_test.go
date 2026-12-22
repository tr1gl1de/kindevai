package app

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-528: a refused merge keeps the typed cause the merge path returned; where GitHub's message names none, the pull
// request's mergeable state does, and an unexplained refusal stays "unknown".
func TestARefusedMergeKeepsItsCause(t *testing.T) {
	t.Parallel()
	refusal := func(c domain.MergeCause) error {
		return &RefusedMerge{Cause: c, Err: messaging.Permanent(ErrNotMergeable)}
	}
	for name, tc := range map[string]struct {
		err   error
		check PullRequestCheck
		want  domain.MergeCause
	}{
		"review from the message": {refusal(domain.CauseReviewRequired), PullRequestCheck{Blocked: true}, domain.CauseReviewRequired},
		"blocked by a rule":       {refusal(domain.CauseUnknown), PullRequestCheck{Blocked: true}, domain.CauseBlocked},
		"behind its base":         {refusal(domain.CauseUnknown), PullRequestCheck{Behind: true}, domain.CauseBehind},
		"a draft":                 {refusal(domain.CauseUnknown), PullRequestCheck{Draft: true}, domain.CauseDraft},
		"nothing explains it":     {refusal(domain.CauseUnknown), PullRequestCheck{Clean: true}, domain.CauseUnknown},
		"the head moved":          {ErrHeadMoved, PullRequestCheck{}, domain.CauseHeadMoved},
		"retargeted to main":      {messaging.Permanent(domain.ErrProtectedBranch), PullRequestCheck{}, domain.CauseBaseChanged},
		"missing rights of the app": {&RefusedMerge{Cause: domain.CausePermission, Err: messaging.Permanent(errors.New("403"))},
			PullRequestCheck{}, domain.CausePermission},
		"an untyped permanent failure": {messaging.Permanent(errors.New("boom")), PullRequestCheck{}, domain.CauseUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := ownedCIEnv()
			e.ci.mergeErr, e.ci.check = tc.err, tc.check
			task, a := e.opened(t)
			e.ci.set("h1", CIStatus{State: domain.CIPassed})
			e.ciEvent(t, a, "d1")
			got := e.artifact(t, task.ID)
			if got.Merge != domain.MergeFailed || got.MergeCause != tc.want {
				t.Fatalf("merge %s cause %q, want %q (%s)", got.Merge, got.MergeCause, tc.want, got.MergeError)
			}
			if _, err := e.svc.RetryMergeAs(t.Context(), owner, task.ID); err != nil {
				t.Fatal(err)
			}
			if got := e.artifact(t, task.ID); got.MergeCause != "" {
				t.Errorf("retried, still %q", got.MergeCause)
			}
		})
	}
}

// KIN-528: a conflict the agent stopped on is the cause "conflict".
func TestAStoppedConflictIsTheCause(t *testing.T) {
	t.Parallel()
	e := newConflictEnv()
	task, a := e.conflicting(t)
	e.ciEvent(t, a, "d1")
	e.resolveRound(t, task, []domain.ConflictFile{{Path: ".github/workflows/ci.yml", Lines: 3}}, "", nil)
	if got := e.artifact(t, task.ID); got.MergeCause != domain.CauseConflict {
		t.Fatalf("cause %q", got.MergeCause)
	}
}

// KIN-528 review: a closed pull request, or one that targets another branch now, is refused by its cause at once: no
// conflict resolution against the wrong base, no endless "GitHub is still computing".
func TestAClosedOrRetargetedPullRequestIsNeverAskedAboutConflicts(t *testing.T) {
	t.Parallel()
	for _, cause := range []domain.MergeCause{domain.CauseClosed, domain.CauseBaseChanged} {
		for name, check := range map[string]PullRequestCheck{"conflict": {Conflict: true}, "unknown": {Unknown: true}} {
			t.Run(string(cause)+" "+name, func(t *testing.T) {
				t.Parallel()
				e := newCIEnv()
				e.ci.mergeErr = &RefusedMerge{Cause: cause, Err: messaging.Permanent(ErrNotMergeable)}
				e.ci.check = check
				task, a := e.opened(t)
				e.ci.set("h1", CIStatus{State: domain.CIPassed})
				e.ciEvent(t, a, "d1")
				tk, ex := e.state(t, task.ID)
				if got := e.artifact(t, task.ID); tk.State != domain.TaskBlocked || got.MergeCause != cause || ex.Steps[0].ConflictRound != 0 {
					t.Fatalf("task %s cause %q round %d", tk.State, got.MergeCause, ex.Steps[0].ConflictRound)
				}
			})
		}
	}
}

var closedChecks = map[domain.MergeCause]PullRequestCheck{
	domain.CauseClosed:      {Closed: true, Conflict: true},
	domain.CauseBaseChanged: {BaseChanged: true, Unknown: true},
}

// The same when GitHub's view is read before the merge: unattended, and before the first of several repositories.
func TestAClosedOrRetargetedPullRequestFoundBeforeTheMergeIsRefused(t *testing.T) {
	t.Parallel()
	for cause, check := range closedChecks {
		t.Run("unattended "+string(cause), func(t *testing.T) {
			t.Parallel()
			e := ownedCIEnv()
			e.gate.autonomy = &Allowance{By: "max", At: t0}
			e.ci.check = check
			task, a := e.opened(t)
			e.ci.set("h1", CIStatus{State: domain.CIPassed})
			e.ciEvent(t, a, "d1")
			tk, ex := e.state(t, task.ID)
			if got := e.artifact(t, task.ID); tk.State != domain.TaskBlocked || got.MergeCause != cause ||
				ex.Steps[0].ConflictRound != 0 || len(e.ci.merged()) != 0 {
				t.Fatalf("task %s cause %q merges %v", tk.State, got.MergeCause, e.ci.merged())
			}
		})
		t.Run("together "+string(cause), func(t *testing.T) {
			t.Parallel()
			e, task := togetherEnv(t)
			e.ci.checks = map[string]PullRequestCheck{"web": check, "api": {Clean: true}}
			e.bothGreen(t, task, "d1")
			tk, _ := e.state(t, task.ID)
			if got := e.art(t, task.ID, "web"); tk.State != domain.TaskBlocked || got.MergeCause != cause || e.mergedRepositories() != "" {
				t.Fatalf("task %s cause %q merged %q", tk.State, got.MergeCause, e.mergedRepositories())
			}
		})
	}
}

// KIN-528 review: "GitHub is still checking" held too long is not a red status: its cause is not known.
func TestStillCheckingIsNotAFailingStatus(t *testing.T) {
	t.Parallel()
	e, task := togetherEnv(t)
	e.ci.checks = map[string]PullRequestCheck{"web": {Unknown: true}, "api": {Clean: true}}
	e.bothGreen(t, task, "d1")
	e.clock.Add(domain.NoCIBlockAfter + time.Minute)
	e.bothGreen(t, task, "d2")
	if got := e.art(t, task.ID, "web"); got.MergeCause != domain.CauseUnknown {
		t.Fatalf("cause %q (%s)", got.MergeCause, got.MergeError)
	}
	if got := e.audit.last(KindMergeFailed); got.Details["reasonCode"] != ReasonStillChecking {
		t.Fatalf("audit %+v", got)
	}
}

func noRights() error {
	return &RefusedMerge{Cause: domain.CausePermission, Err: messaging.Permanent(errors.New("github: permission missing"))}
}

// KIN-528 review: missing rights block the task whichever call notices first, and "Retry merge" blocks it again until
// they are given.
func TestMissingRightsBlockTheTaskWhicheverCallNotices(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(e ciEnv, err error){
		"CI status": func(e ciEnv, err error) { e.ci.statErr = err },
		"the pull request before an unattended merge": func(e ciEnv, err error) {
			e.gate.autonomy = &Allowance{By: "max", At: t0}
			e.ci.checkErrs = map[string]error{"api": err}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := ownedCIEnv()
			task, a := e.opened(t)
			e.ci.set("h1", CIStatus{State: domain.CIPassed})
			set(e, noRights())
			blocked := func() {
				t.Helper()
				tk, _ := e.state(t, task.ID)
				if got := e.artifact(t, task.ID); tk.State != domain.TaskBlocked || tk.BlockReason != domain.WaitCI ||
					got.Merge != domain.MergeFailed || got.MergeCause != domain.CausePermission || len(e.ci.merged()) != 0 {
					t.Fatalf("task %s merge %s %q", tk.State, got.Merge, got.MergeCause)
				}
			}
			e.ciEvent(t, a, "d1")
			blocked()
			if _, err := e.svc.RetryMergeAs(t.Context(), owner, task.ID); err != nil {
				t.Fatal(err)
			}
			if err := e.drain(t); err != nil {
				t.Fatal(err)
			}
			blocked()
			e.ci.statErr, e.ci.checkErrs = nil, nil
			e.ci.check = PullRequestCheck{Clean: true, HasCI: true}
			e.clock.Add(time.Second) // the next retry is another request than the last one
			if _, err := e.svc.RetryMergeAs(t.Context(), owner, task.ID); err != nil {
				t.Fatal(err)
			}
			if err := e.drain(t); err != nil {
				t.Fatal(err)
			}
			if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted {
				t.Fatalf("with the rights: %s %s", tk.State, tk.Reason.Detail)
			}
		})
	}
	t.Run("before the first of several repositories", func(t *testing.T) {
		t.Parallel()
		e, task := togetherEnv(t)
		e.ci.checkErrs = map[string]error{"web": noRights()}
		e.bothGreen(t, task, "d1")
		tk, _ := e.state(t, task.ID)
		if got := e.art(t, task.ID, "web"); tk.State != domain.TaskBlocked || got.MergeCause != domain.CausePermission || e.mergedRepositories() != "" {
			t.Fatalf("task %s cause %q merged %q", tk.State, got.MergeCause, e.mergedRepositories())
		}
	})
}

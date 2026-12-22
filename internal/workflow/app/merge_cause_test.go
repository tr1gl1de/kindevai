package app

import (
	"errors"
	"testing"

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

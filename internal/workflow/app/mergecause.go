package app

import (
	"context"
	"errors"

	"github.com/tr1gl1de/kindevai/internal/platform/messaging"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// RefusedMerge is a merge that failed for good with the cause the integrations context read from GitHub's answer
// (KIN-528); Err keeps what it is (ErrNotMergeable, permanent) and its text.
type RefusedMerge struct {
	Cause domain.MergeCause
	Err   error
}

func (r *RefusedMerge) Error() string { return r.Err.Error() }

// Unwrap keeps the errors behind it matchable.
func (r *RefusedMerge) Unwrap() error { return r.Err }

// mergeCause is why the merge was refused: what the error names, else what GitHub's view of the pull request says,
// else unknown.
func mergeCause(err error, view PullRequestCheck) domain.MergeCause {
	switch {
	case errors.Is(err, domain.ErrProtectedBranch): // the platform's own guard: the pull request now targets main/master
		return domain.CauseBaseChanged
	case errors.Is(err, ErrHeadMoved):
		return domain.CauseHeadMoved
	}
	if gone, _ := view.neverMergeable(); gone != "" {
		return gone
	}
	var r *RefusedMerge
	if errors.As(err, &r) && r.Cause != domain.CauseUnknown {
		return r.Cause
	}
	switch {
	case view.Draft:
		return domain.CauseDraft
	case view.Behind:
		return domain.CauseBehind
	case view.Blocked:
		return domain.CauseBlocked
	}
	return domain.CauseUnknown
}

// heldCause is the cause of a merge the platform gave up on after GitHub's view held it too long, by its reason code.
func heldCause(code string) domain.MergeCause {
	switch code {
	case ReasonDraft:
		return domain.CauseDraft
	case ReasonBranchBehind:
		return domain.CauseBehind
	case ReasonRequiredMissing:
		return domain.CauseBlocked
	case ReasonStatusNotGreen:
		return domain.CauseNotGreen
	}
	return domain.CauseUnknown
}

// neverMergeable reports a refusal that no view of the pull request changes: it is closed or targets another branch.
func neverMergeable(err error) bool {
	var r *RefusedMerge
	return errors.As(err, &r) && (r.Cause == domain.CauseClosed || r.Cause == domain.CauseBaseChanged)
}

// neverMergeable is the same as GitHub's view says it ("": it may be merged).
func (c PullRequestCheck) neverMergeable() (domain.MergeCause, string) {
	switch {
	case c.Closed:
		return domain.CauseClosed, "the pull request is closed on GitHub"
	case c.BaseChanged:
		return domain.CauseBaseChanged, "the pull request targets another branch on GitHub now"
	}
	return "", ""
}

// refusedRead takes the failure of a read the merge gate depends on (CI, GitHub's view of the pull request). One with
// a lasting cause (missing rights) is recorded and blocks the VERIFYING task; any other is returned to the outbox.
func (s *Service) refusedRead(ctx context.Context, executionID string, a domain.GitArtifact, err error) error {
	var r *RefusedMerge
	if !errors.As(err, &r) || !messaging.IsPermanent(err) {
		return err
	}
	return s.refuseMerge(ctx, executionID, a, r.Cause, err.Error())
}

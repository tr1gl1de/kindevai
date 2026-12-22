package app

import (
	"errors"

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

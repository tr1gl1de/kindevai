package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// MaxReworkComment bounds the Owner's rework comment (runes).
const MaxReworkComment = 4000

// ReworkInput is the Owner's rework of the pull request they reviewed: the revision and hash of the pending merge
// approval they saw, and the comment the agent is told.
type ReworkInput struct {
	Revision int
	PlanHash string
	Comment  string
}

// PendingMerge returns the task's pending integrate_dev approval of its plan (the one the review card decides).
func (s *Service) PendingMerge(ctx context.Context, taskID string) (domain.Approval, bool, error) {
	all, err := s.Repo.ForTask(ctx, taskID)
	if err != nil {
		return domain.Approval{}, false, fmt.Errorf("loading approvals: %w", err)
	}
	for _, a := range all {
		if a.Scope == domain.ScopeIntegrateDev && a.State == domain.StatePending && a.Reason == domain.ReasonPlan {
			return a, true, nil
		}
	}
	return domain.Approval{}, false, nil
}

// Rework is the Owner's "Rework" on the review card (KIN-516): the pending integrate_dev approval is closed
// (superseded: it is not a refusal of the plan, so the merge gate asks again once the reworked pull request is
// verified), the published step implements again with the comment as untrusted data, and the task leaves VERIFYING.
// One transaction. A second call finds nothing pending (domain.ErrNotReady): a double click makes one round. A
// stale revision or hash is domain.ErrStaleRevision; used-up rounds are domain.ErrReworkExhausted and the approval
// stays pending. The Owner's step-up is not needed: like a rejection it grants nothing.
func (s *Service) Rework(ctx context.Context, p auth.Principal, taskID string, in ReworkInput) (domain.Approval, error) {
	if !domain.CanDecide(p.Owner) {
		return domain.Approval{}, domain.ErrForbidden
	}
	comment := strings.TrimSpace(in.Comment)
	switch {
	case comment == "":
		return domain.Approval{}, &domain.ValidationError{Field: "comment", Code: "comment_required"}
	case utf8.RuneCountInString(comment) > MaxReworkComment:
		return domain.Approval{}, &domain.ValidationError{Field: "comment", Code: "comment_too_long"}
	}
	var a domain.Approval
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		var ok bool
		var err error
		if a, ok, err = s.PendingMerge(ctx, taskID); err != nil {
			return err
		}
		if !ok {
			if _, err := s.Workflow.Task(ctx, taskID); err != nil {
				return err
			}
			return domain.ErrNotReady
		}
		if a.Revision != in.Revision || a.PlanHash != in.PlanHash {
			return domain.ErrStaleRevision
		}
		now := s.now()
		a.Supersede(now)
		if err := s.Repo.Save(ctx, a); err != nil {
			return fmt.Errorf("closing approval %s: %w", a.ID, err)
		}
		if err := s.Workflow.ReopenForRework(ctx, taskID, a.Revision, comment); err != nil {
			return err
		}
		return s.record(ctx, auditapp.UserActor(p), KindReworked, a, map[string]string{"comment": cutComment(comment)})
	})
	if err != nil {
		return domain.Approval{}, err
	}
	return a, nil
}

func cutComment(s string) string {
	if r := []rune(s); len(r) > 500 {
		return string(r[:500]) + "…"
	}
	return s
}

// MergeReview is what the review card shows of the pending merge request (KIN-516): the fingerprint of the changes it
// shows (Merge sends it back, a changed diff is refused as stale), the effective risk of the merge, the sensitive
// paths the project's policy found and the changed files outside the plan's scope.
type MergeReview struct {
	Approval    domain.Approval
	Fingerprint string
	Risk        domain.Risk
	Sensitive   []string
	Outside     []string
}

const maxReviewPaths = 50

// MergeReview returns the task's pending merge request with what the Owner reviews it by.
func (s *Service) MergeReview(ctx context.Context, taskID string) (MergeReview, bool, error) {
	a, ok, err := s.PendingMerge(ctx, taskID)
	if err != nil || !ok {
		return MergeReview{}, false, err
	}
	ev, err := s.currentPlan(ctx, taskID)
	if err != nil {
		return MergeReview{}, false, err
	}
	st, err := s.mergeRisk(ctx, ev)
	if err != nil {
		return MergeReview{}, false, err
	}
	out := MergeReview{Approval: a, Fingerprint: st.Fingerprint, Risk: st.Risk}
	for _, f := range st.Findings {
		switch {
		case f.Pattern == domain.HiddenPathPattern: // quoted already
			out.Sensitive = append(out.Sensitive, f.Path)
		case f.Path != "":
			out.Sensitive = append(out.Sensitive, domain.DisplayPath(f.Path))
		}
	}
	changed, err := s.Workflow.ChangedFiles(ctx, taskID, ev.Revision)
	if err != nil {
		return MergeReview{}, false, err
	}
	for _, c := range changed {
		var scope []string
		for _, step := range ev.Plan.Steps {
			if step.Repository == c.Repository {
				scope = append(scope, step.Scope...)
			}
		}
		for _, f := range c.Files {
			if !domain.InScope(scope, f) {
				out.Outside = append(out.Outside, domain.DisplayPath(f))
			}
		}
	}
	out.Sensitive, out.Outside = capPaths(out.Sensitive), capPaths(out.Outside)
	return out, true, nil
}

func capPaths(ps []string) []string {
	slices.Sort(ps)
	ps = slices.Compact(ps)
	if len(ps) > maxReviewPaths {
		ps = append(ps[:maxReviewPaths], fmt.Sprintf("(+%d more)", len(ps)-maxReviewPaths))
	}
	return ps
}

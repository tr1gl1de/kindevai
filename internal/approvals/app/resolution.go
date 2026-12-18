package app

import (
	"context"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
)

// Conflict resolutions (KIN-389, KB KIN-A-20/KIN-A-21): when the agent resolved a merge conflict of a step with the
// integration branch, the resolution is new code. Its merge follows the task's autonomy as long as nothing else asks
// the Owner; otherwise the Owner approves this resolution (once per step and round), shown in plain words:
//   - the task's merges are the Owner's (KIN-291 "ask me", a member's task, KIN-384, or a risk the autonomy does not cover);
//   - the Owner approved the merge of the work before the conflict (the approval covered other code);
//   - a person let the agent resolve it beyond its limits.
// A resolution that left the step's approved scope was already held by the scope check (KIN-51) and approved there.

// ResolutionInput is a step's published conflict resolution.
type ResolutionInput struct {
	TaskID     string
	StepID     string
	StepKey    string
	Repository string
	Files      []string
	Resolution domain.Resolution
}

// Why a resolution's merge is held.
const (
	ResolutionWaits    = "the conflict resolution waits for the Owner's approval"
	ResolutionRejected = "the Owner rejected the conflict resolution"
)

// AuthorizeResolution decides, in the workflow's transaction, whether the resolution may be merged (ok), or why not;
// the Owner's approval is requested once, when it is needed and was not asked yet.
func (s *Service) AuthorizeResolution(ctx context.Context, in ResolutionInput) (ok bool, why string, err error) {
	ev, err := s.currentPlan(ctx, in.TaskID)
	if err != nil {
		return false, "", err
	}
	all, err := s.Repo.ForTask(ctx, in.TaskID)
	if err != nil {
		return false, "", fmt.Errorf("loading approvals: %w", err)
	}
	st, err := s.rulesFor(ctx, ev.ProjectID, ev.TaskID, ev.Plan)
	if err != nil {
		return false, "", err
	}
	ms, err := s.mergeRisk(ctx, ev)
	if err != nil {
		return false, "", err
	}
	if !in.Resolution.Beyond && !st.ownerMerges(ms.Risk) &&
		ownerAnswer(all, ev, domain.ScopeIntegrateDev, ms.Fingerprint) != domain.StateApproved {
		return true, "", nil // the task's autonomy merges it, as it would have merged the work before the conflict
	}
	for _, a := range all {
		if a.Reason != domain.ReasonConflictResolved || a.StepID != in.StepID || a.Revision != ev.Revision ||
			a.Resolution == nil || a.Resolution.Round != in.Resolution.Round {
			continue
		}
		switch a.State {
		case domain.StateApproved:
			return true, "", nil
		case domain.StateRejected:
			why := ResolutionRejected
			if a.Comment != "" {
				why += ": " + a.Comment
			}
			return false, why, nil
		case domain.StatePending:
			return false, ResolutionWaits, nil
		}
	}
	now := s.now()
	if err := s.supersede(ctx, in.TaskID, now, func(o domain.Approval) bool {
		return o.Reason == domain.ReasonConflictResolved && o.StepID == in.StepID // an earlier round's question is moot
	}); err != nil {
		return false, "", err
	}
	res := in.Resolution
	res.Repository = in.Repository
	err = s.request(ctx, domain.Request{ID: s.NewID(), ProjectID: ev.ProjectID, TaskID: ev.TaskID, TaskTitle: ev.TaskTitle,
		Revision: ev.Revision, PlanHash: ev.PlanHash, Scope: domain.ScopeIntegrateDev, Reason: domain.ReasonConflictResolved,
		StepKey: in.StepKey, StepID: in.StepID, Paths: in.Files, Risk: ev.Risk, Resolution: &res}, now, true)
	if err != nil {
		return false, "", err
	}
	return false, ResolutionWaits, nil
}

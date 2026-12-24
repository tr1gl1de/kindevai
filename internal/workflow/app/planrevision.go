package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// ReviseRunningPlan stores plan as the next revision of a RUNNING task and applies it to the running execution at
// once, with no approval (KIN-534, thin-client autonomy KIN-506). The point is safe by construction: only steps that
// have not started change, in one transaction with the claims, so a running step is never disturbed. Validation and
// the Policy Evaluator run as for any plan; the revision may not widen the approved plan (domain.CheckRevision) nor
// change its effective risk (a lower one would relax the later gates without an approval). The audit entry is
// written in the same transaction, so an applied revision is never unaudited. A violation is a *domain.ValidationError and changes nothing.
func (s *Service) ReviseRunningPlan(ctx context.Context, taskID string, plan domain.Plan, author, messageID string, base int) (domain.PlanRevision, error) {
	if s.Policy == nil {
		return domain.PlanRevision{}, errors.New("workflow: risk policy not configured")
	}
	var rev domain.PlanRevision
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, err := s.Repo.Task(ctx, taskID)
		if err != nil {
			return err
		}
		now := s.now()
		repos, err := s.Projects.Repositories(ctx, t.ProjectID)
		if err != nil {
			return fmt.Errorf("project %s: %w", t.ProjectID, err)
		}
		if t.State != domain.TaskRunning || t.PlanRevision == 0 {
			return fmt.Errorf("task %s: revise the plan in %s: %w", t.ID, t.State, domain.ErrInvalidTransition)
		}
		// KIN-582: a person confirmed against revision base (0: any); a later one is not replaced unseen.
		if base != 0 && t.PlanRevision != base {
			return fmt.Errorf("task %s: the plan is at revision %d, not %d: %w", t.ID, t.PlanRevision, base, domain.ErrInvalidTransition)
		}
		// KIN-533: a paused task keeps its place and gets nothing; a revision would promote steps under the pause.
		if paused, err := s.Repo.TaskPaused(ctx, t.ID); err != nil {
			return err
		} else if paused {
			return &domain.ValidationError{Field: "task", Code: "revision_while_paused"}
		}
		if err := domain.ValidatePlan(plan, repos); err != nil {
			return err
		}
		plan = plan.DropUnknownCapabilities(protocol.KnownStepCapability).Cleaned() // KIN-618: the policy judges what is seen
		cur, err := s.Repo.Revision(ctx, t.ID, t.PlanRevision)
		if err != nil {
			return fmt.Errorf("plan revision %d: %w", t.PlanRevision, err)
		}
		e, err := s.Repo.RunningExecution(ctx, t.ID)
		if err != nil {
			return fmt.Errorf("running execution of task %s: %w", t.ID, err)
		}
		if err := domain.CheckRevision(cur.Plan(), plan, e); err != nil {
			return err
		}
		risk, err := s.Policy.EffectiveRisk(ctx, t.ProjectID, plan.Normalize())
		if err != nil {
			return fmt.Errorf("evaluating plan risk: %w", err)
		}
		if risk != cur.Risk() {
			return &domain.ValidationError{Field: "risk", Code: "revision_changes_risk"}
		}
		if rev, err = domain.NewPlanRevision(t.ID, t.PlanRevision+1, plan, risk, repos, author, now); err != nil {
			return err
		}
		if err := s.Repo.CreateRevision(ctx, rev); err != nil {
			return err
		}
		if err := t.ReviseRunning(rev.Number(), now); err != nil {
			return err
		}
		if err := s.saveTask(ctx, &t); err != nil {
			return err
		}
		if err := e.ApplyRevision(rev, s.NewID); err != nil {
			return err
		}
		if err := s.Repo.SaveExecution(ctx, &e); err != nil {
			return err
		}
		if err := s.syncTask(ctx, &e, now); err != nil { // a revision that drops the last open step finishes the execution
			return err
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindDiscussionRevisionCreated,
			ProjectID: t.ProjectID, Subject: "task:" + t.ID, Details: map[string]string{"message": messageID,
				"revision": strconv.Itoa(rev.Number()), "risk": string(rev.Risk()), "planHash": rev.Hash(),
				"author": rev.CreatedBy(), "applied": "running"}})
	})
	if err != nil {
		return domain.PlanRevision{}, err
	}
	return rev, nil
}

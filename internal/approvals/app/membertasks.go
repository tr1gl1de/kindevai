package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
)

// Tasks started by members (KIN-384, KB KIN-A-21). A member may start an agent but approves nothing, so a task a member
// started or re-planned asks the Owner before work begins and before the merge, whatever its risk and the project's
// autonomy: otherwise an L0/L1 plan, or any plan of an autonomous project, would reach the integration branch with nobody
// but the member having seen it. The Owner lifts that with a permit of its own, which holds only while the member may
// still start agents. An approval binds to one plan revision, so nothing a member changes afterwards is covered by it.

// StarterRef is the projects context's answer about an account that starts an agent; the zero value is an account that is
// unknown, disabled or has no place in the project.
type StarterRef struct {
	Login    string
	Manager  bool // the Owner or the project's admin
	MayStart bool // now
}

// Starters is the projects context's API as this rule needs it.
type Starters interface {
	Starter(ctx context.Context, projectID, userID string) (StarterRef, error)
}

var errNoStarters = errors.New("approvals: starters not configured")

// TaskStarted is told, in the workflow's transaction, whoever starts, re-plans or retries a task or writes in its plan chat,
// before that has any effect. Anyone but the Owner and the project's admins is remembered with the task, for good: a later
// start by an admin works on what the member wrote.
func (s *Service) TaskStarted(ctx context.Context, projectID, taskID, userID string) error {
	if s.Autonomy == nil {
		return nil
	}
	if s.Starters == nil { // a wiring mistake must not silently lift the rule
		return errNoStarters
	}
	who, err := s.Starters.Starter(ctx, projectID, userID)
	if err != nil {
		return fmt.Errorf("resolving who starts the task: %w", err)
	}
	if who.Manager {
		return nil
	}
	if err := s.Autonomy.SetMemberTask(ctx, taskID, domain.Hold{ByID: userID, By: who.Login, At: s.now()}); err != nil {
		return fmt.Errorf("saving who started the task: %w", err)
	}
	return nil
}

// memberRule is the rule for the task now: held, or the permit it runs under. Neither for a task no member started.
func (s *Service) memberRule(ctx context.Context, projectID, taskID string) (permit *domain.Hold, held bool, err error) {
	m, err := s.Autonomy.MemberTask(ctx, taskID)
	if err != nil {
		return nil, false, fmt.Errorf("loading who started the task: %w", err)
	}
	if m == nil {
		return nil, false, nil
	}
	permit, err = s.Autonomy.MemberPermit(ctx, projectID)
	if err != nil {
		return nil, false, fmt.Errorf("loading the members' permit: %w", err)
	}
	if permit == nil || m.ByID == "" || s.Starters == nil {
		return nil, true, nil
	}
	who, err := s.Starters.Starter(ctx, projectID, m.ByID)
	if err != nil {
		return nil, false, fmt.Errorf("resolving who started the task: %w", err)
	}
	if !who.MayStart { // removed, disabled, or the project no longer lets members start agents
		return nil, true, nil
	}
	return permit, false, nil
}

func describePermit(h *domain.Hold) string {
	if h == nil {
		return "ask"
	}
	return "as everybody's"
}

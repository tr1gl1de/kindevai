package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Members start agents (KIN-384). The managers work on every task of their projects; a member, where the Owner allowed it,
// on the tasks they created. What the agent then does unasked is the approvals context's decision: it is told who starts
// a task before the start has any effect (starting).

// KindAgentStarted is the audit event of a person starting the agent on a task: the planner, a retry, or a tagged issue
// planned automatically on their behalf.
const KindAgentStarted = "task.agent_started"

// KindTaskCancelled is the audit event of a person cancelling a task.
const KindTaskCancelled = "task.cancelled"

// MemberStartsPerDay bounds the starts and retries of one member in one project within 24 hours: each spends the Owner's AI
// subscription. The Owner and the project's admins have no such limit.
const MemberStartsPerDay = 20

// Refusals of a member's start; both are ErrForbidden.
var (
	ErrMemberStartsOff = fmt.Errorf("the project does not let its members start agents: %w", ErrForbidden)
	ErrNotYourTask     = fmt.Errorf("a member works on the tasks they created: %w", ErrForbidden)
)

// Starter is an account's standing as somebody who starts agents in a project.
type Starter struct {
	Login    string
	Manager  bool // the Owner or the project's admin
	MayStart bool // now
	// MayBePlanned: what they queued may still run: whoever may start agents, and a member whose tagged issues the project
	// plans automatically.
	MayBePlanned bool
}

// WorkRefusal says why p may not work on a task ("": they may).
type WorkRefusal string

// Refusals.
const (
	RefusedStartsOff WorkRefusal = "member_starts_off" // the Owner has not let the project's members start agents
	RefusedNotYours  WorkRefusal = "not_your_task"     // a member works on the tasks they created
)

func isManager(p auth.Principal, role string) bool {
	return p.Owner || role == RoleOwner || role == RoleProjectAdmin
}

// mayStart: whoever may start agents in the project.
func (s *Service) mayStart(ctx context.Context, p auth.Principal, projectID string) error {
	err := s.mayManage(ctx, p, projectID)
	if !errors.Is(err, ErrForbidden) {
		return err
	}
	who, err := s.Access.Starter(ctx, projectID, p.UserID)
	if err != nil {
		return err
	}
	if !who.MayStart {
		return ErrMemberStartsOff
	}
	return nil
}

func (s *Service) workRefusal(ctx context.Context, p auth.Principal, role string, t domain.Task) (WorkRefusal, error) {
	return refuseWork(p, role, t, func() (Starter, error) { return s.Access.Starter(ctx, t.ProjectID, p.UserID) })
}

// refuseWork is the rule of workRefusal; standing is asked only of somebody who is no manager.
func refuseWork(p auth.Principal, role string, t domain.Task, standing func() (Starter, error)) (WorkRefusal, error) {
	if isManager(p, role) {
		return "", nil
	}
	who, err := standing()
	switch {
	case err != nil:
		return "", err
	case !who.MayStart:
		return RefusedStartsOff, nil
	case t.CreatedBy == "" || t.CreatedBy != p.UserID:
		return RefusedNotYours, nil
	}
	return "", nil
}

// mayWork: the managers, and the member who created the task while they may start agents.
func (s *Service) mayWork(ctx context.Context, p auth.Principal, t domain.Task) error {
	return s.workCheck(ctx, p)(t)
}

// workCheck is mayWork for one caller over many tasks: the caller's projects are read once, their standing once per
// project.
func (s *Service) workCheck(ctx context.Context, p auth.Principal) func(domain.Task) error {
	visible := sync.OnceValues(func() (map[string]string, error) { return s.visible(ctx, p) })
	standings := map[string]func() (Starter, error){}
	return func(t domain.Task) error {
		v, err := visible()
		if err != nil {
			return err
		}
		role, ok := v[t.ProjectID]
		if !ok {
			return domain.ErrNotFound
		}
		standing := standings[t.ProjectID]
		if standing == nil {
			standing = sync.OnceValues(func() (Starter, error) { return s.Access.Starter(ctx, t.ProjectID, p.UserID) })
			standings[t.ProjectID] = standing
		}
		switch why, err := refuseWork(p, role, t, standing); {
		case err != nil:
			return err
		case why == RefusedStartsOff:
			return ErrMemberStartsOff
		case why != "":
			return ErrNotYourTask
		}
		return nil
	}
}

// MayAnswer reports, by task id, the tasks whose agent's question p may answer: the rule AnswerDecision enforces
// (KIN-591). Of a task only ID, ProjectID and CreatedBy are read.
func (s *Service) MayAnswer(ctx context.Context, p auth.Principal, tasks []domain.Task) (map[string]bool, error) {
	check, out := s.workCheck(ctx, p), make(map[string]bool, len(tasks))
	for _, t := range tasks {
		switch err := check(t); {
		case err == nil:
			out[t.ID] = true
		case !errors.Is(err, ErrForbidden) && !errors.Is(err, domain.ErrNotFound):
			return nil, err
		}
	}
	return out, nil
}

// mayStop: the managers, and the member who created the task, also after the Owner stopped members' starts.
func (s *Service) mayStop(ctx context.Context, p auth.Principal, t domain.Task) error {
	err := s.mayManage(ctx, p, t.ProjectID)
	if errors.Is(err, ErrForbidden) && t.CreatedBy != "" && t.CreatedBy == p.UserID {
		return nil
	}
	return err
}

// starting is called in the transaction of every start, before it has any effect: it applies the member's daily limit
// (*domain.LimitError) and tells the approvals context who starts.
func (s *Service) starting(ctx context.Context, t domain.Task, userID string) error {
	if err := s.checkDailyStarts(ctx, t.ProjectID, userID); err != nil {
		return err
	}
	return s.startedBy(ctx, t, userID)
}

func (s *Service) startedBy(ctx context.Context, t domain.Task, userID string) error {
	if s.Starts == nil {
		return nil
	}
	return s.Starts.TaskStarted(ctx, t, userID)
}

func (s *Service) checkDailyStarts(ctx context.Context, projectID, userID string) error {
	if s.Planning == nil || s.Access == nil {
		return nil
	}
	who, err := s.Access.Starter(ctx, projectID, userID)
	if err != nil || who.Manager {
		return err
	}
	now := s.now()
	first, n, err := s.Planning.StartsSince(ctx, projectID, userID, now.Add(-24*time.Hour))
	if err != nil {
		return err
	}
	if n >= MemberStartsPerDay {
		return &domain.LimitError{Code: domain.LimitStartsPerDay, Limit: MemberStartsPerDay,
			RetryAfter: max(time.Minute, first.Add(24*time.Hour).Sub(now))}
	}
	return nil
}

// whyStarterGone is the reason of a planner run that did not start because of who asked for it.
const whyStarterGone = "the person who started this may no longer start agents in the project; the Owner or a project admin can start it again"

// stopForStarter ends a queued run whose requester lost their right since (removed, disabled, or members' starts were
// turned off), before it costs anything. A run that a runner already works on goes on.
func (s *Service) stopForStarter(ctx context.Context, run *domain.PlanningRun, now time.Time) (bool, error) {
	if s.Access == nil || run.CreatedBy == "" || run.State == domain.PlanningRunning {
		return false, nil
	}
	t, err := s.Repo.Task(ctx, run.TaskID)
	if err != nil || t.State.Terminal() {
		return false, err
	}
	who, err := s.Access.Starter(ctx, t.ProjectID, run.CreatedBy)
	if err != nil || who.MayBePlanned {
		return false, err
	}
	if run.Kind == domain.PlanningKindDiscussion {
		return true, s.failTurn(ctx, run, whyStarterGone, now)
	}
	if err := run.Cancel(whyStarterGone, now); err != nil {
		return false, err
	}
	if err := s.Planning.SavePlanningRun(ctx, run); err != nil {
		return false, err
	}
	return true, s.failPlanningTask(ctx, run.TaskID, whyStarterGone, now)
}

func (s *Service) recordStart(ctx context.Context, p auth.Principal, t domain.Task, how string) error {
	return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindAgentStarted, ProjectID: t.ProjectID,
		Subject: auditSubjectTaskPrefix + t.ID, Details: map[string]string{"how": how}})
}

// filesAtStart are the request's files the planner run gets. A file a member adds to a card after somebody else started the
// agent on it is not part of what was started: it waits for the next planning.
func (s *Service) filesAtStart(ctx context.Context, t domain.Task, run domain.PlanningRun) ([]domain.Attachment, error) {
	files, err := s.requestFiles(ctx, t)
	if err != nil || s.Access == nil {
		return files, err
	}
	manager := map[string]bool{run.CreatedBy: true}
	out := files[:0:0]
	for _, f := range files {
		if f.CreatedAt.After(run.CreatedAt) {
			known, ok := manager[f.UploadedBy]
			if !ok {
				who, err := s.Access.Starter(ctx, t.ProjectID, f.UploadedBy)
				if err != nil {
					return nil, err
				}
				known, manager[f.UploadedBy] = who.Manager, who.Manager
			}
			if !known {
				continue
			}
		}
		out = append(out, f)
	}
	return out, nil
}

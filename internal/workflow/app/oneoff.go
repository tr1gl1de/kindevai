package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// One-off read-only runs (KIN-539): a run that belongs to a project, not to a task — the project orchestrator's turn.
// It is an execution.assign with Role RoleChat, so the runner runs the CLI read-only whatever the prompt says (no
// write, commit, push or bypass) and only a runner that advertised execution.assign.chat gets it. Routing, the answer
// time limit and the token cap are the task chat's. Fencing, state and the answer are the caller's (the orchestrator's);
// the runners context records the run's events under (StepID, Fence), so the tool calls can be read live (ToolCallsSince).

// OneOffRun is a read-only run to place on a runner of the project.
type OneOffRun struct {
	ProjectID string
	StepID    string // unique per run, never a plan step's, a chat turn's or a planning run's
	Fence     int64
	Prompt    string
	// Resume is the CLI session to continue; it is used only when the run lands on the runner and CLI that held it.
	Resume       string
	ResumeRunner string
	ResumeAgent  string
}

// OneOffPlacement says where a run was sent.
type OneOffPlacement struct {
	RunnerID string
	Agent    string
	Resumed  bool
	// Waiting is why nothing could take the run (placed false).
	Waiting domain.ChatWait
	// Timeout is the run's time limit (the task chat's answer limit).
	Timeout int64 // seconds
}

// PlaceOneOff routes the run to a runner and sends it. ok is false (nothing sent) when no runner can take it now.
func (s *Service) PlaceOneOff(ctx context.Context, r OneOffRun) (OneOffPlacement, bool, error) {
	if s.Discussion == nil || s.Dispatcher == nil {
		return OneOffPlacement{}, false, nil
	}
	var out OneOffPlacement
	var placed bool
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		t := domain.Task{ProjectID: r.ProjectID}
		sess := chatSession{Session: r.Resume, RunnerID: r.ResumeRunner, Agent: r.ResumeAgent}
		cand, choice, why, ok, err := s.routeChat(ctx, t, sess)
		if err != nil || !ok {
			if err == nil {
				out.Waiting, err = s.oneOffWait(ctx, r.ProjectID, why)
			}
			return err
		}
		resume := ""
		if r.Resume != "" && r.ResumeRunner == cand.ID && r.ResumeAgent == choice.Agent {
			resume = r.Resume
		}
		repos, err := s.repositories(ctx, r.ProjectID)
		if err != nil {
			return err
		}
		start := ""
		if len(repos) > 0 {
			start = domain.StartRepository(repos, "")
		}
		lim, err := s.Discussion.DiscussionLimits(ctx)
		if err != nil {
			return err
		}
		if err := s.Dispatcher.Assign(ctx, cand.ID, Assignment{StepID: r.StepID, StepKey: chatStepKey, Fence: r.Fence,
			ExecutionID: r.StepID, ProjectID: r.ProjectID, Repository: start, Agent: choice.Agent, Model: choice.Model,
			Role: RoleChat, Prompt: r.Prompt, Resume: resume, Timeout: lim.ChatAnswerTimeout,
			MaxTokens: int64(lim.ChatAnswerTokens)}); err != nil {
			return fmt.Errorf("sending the run: %w", err)
		}
		out = OneOffPlacement{RunnerID: cand.ID, Agent: choice.Agent, Resumed: resume != "", Timeout: int64(lim.ChatAnswerTimeout.Seconds())}
		placed = true
		return nil
	})
	return out, placed, err
}

// oneOffWait words routing's reason for a run nothing could take. Routing names a held CLI before a full runner; here a
// runner that could answer once a slot is free counts first (KIN-576), as the run then waits for that, not for the CLI.
func (s *Service) oneOffWait(ctx context.Context, projectID string, why domain.Reason) (domain.ChatWait, error) {
	if why.Code != domain.WaitCLILimit {
		return domain.ChatWaitFor(1, true, why), nil
	}
	route, err := s.Agents.Route(ctx, projectID, RoleTaskChat, "")
	if err != nil {
		return "", fmt.Errorf("routing the task chat: %w", err)
	}
	all, err := s.Runners.Candidates(ctx, projectID)
	if err != nil {
		return "", fmt.Errorf("runners of project %s: %w", projectID, err)
	}
	held, err := s.chatHeld(ctx)
	if err != nil {
		return "", err
	}
	for _, c := range chatCandidates(all) {
		for _, choice := range route.Chain {
			cooling := false
			if route.Cooling != nil {
				_, cooling = route.Cooling(c.ID, choice.Agent)
			}
			if !cooling && c.EligibleForCLI(choice.Agent, nil) && c.Full(held[c.ID]) {
				return domain.ChatWaitBusy, nil
			}
		}
	}
	return domain.ChatWaitCLILimit, nil
}

// CancelOneOff asks the runner to stop the run's CLI.
func (s *Service) CancelOneOff(ctx context.Context, runnerID, stepID string, fence int64, reason string) error {
	if s.Dispatcher == nil {
		return ErrNoDispatcher
	}
	return s.Dispatcher.Cancel(ctx, runnerID, stepID, fence, reason)
}

// OneOffToolCalls returns the run's tool calls the reader has not seen (cursor: the Next of the previous read, 0 at
// first), bounded like the task chat's (KIN-540). nil when none. The text is the CLI's untrusted output, masked and
// cut by the domain.
func (s *Service) OneOffToolCalls(ctx context.Context, stepID string, fence, cursor int64, running bool) (calls *domain.ToolCalls, next int64, capped bool, err error) {
	all, err := s.toolCalls(ctx, stepID, fence, running)
	if err != nil || all == nil {
		return nil, cursor, false, err
	}
	fresh, c := all.Since(cursor, domain.MaxLiveToolBytes)
	if len(fresh.Calls) == 0 {
		return nil, c.Next, c.Capped, nil
	}
	return &fresh, c.Next, c.Capped, nil
}

// PlanStepsJSON is the running task's current plan steps as canonical JSON ("" when it has no plan or the steps do not
// fit max bytes): what the orchestrator shows the model to revise. Read-only; for the project's tasks the caller lists.
func (s *Service) PlanStepsJSON(ctx context.Context, taskID string, max int) (string, error) {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return "", err
	}
	if t.State != domain.TaskRunning || t.PlanRevision == 0 {
		return "", nil
	}
	rev, err := s.Repo.Revision(ctx, t.ID, t.PlanRevision)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(rev.Plan().Steps)
	if err != nil || len(b) > max {
		return "", err
	}
	return string(b), nil
}

// CurrentSteps is the running task's current plan and its revision (0: no plan that can be revised), for what a proposed
// revision changes (KIN-582). Read-only; for the project's tasks the caller lists.
func (s *Service) CurrentSteps(ctx context.Context, taskID string) (int, []domain.PlanStep, error) {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return 0, nil, err
	}
	if t.State != domain.TaskRunning || t.PlanRevision == 0 {
		return 0, nil, nil
	}
	rev, err := s.Repo.Revision(ctx, t.ID, t.PlanRevision)
	if err != nil {
		return 0, nil, err
	}
	return rev.Number(), rev.Plan().Normalize().Steps, nil
}

// ReviseStepsAs replaces the steps of a RUNNING task's current plan with the given JSON steps (strict: no unknown field)
// as the next revision, on behalf of p, who must be allowed to work on the task. Everything else of the plan stays, and
// ReviseRunningPlan (KIN-534) applies every one of its checks: no widening, no change of the effective risk, the policy,
// paused tasks refused. The steps are the model's untrusted text, so a violation is only a refusal.
func (s *Service) ReviseStepsAs(ctx context.Context, p auth.Principal, taskID string, steps json.RawMessage, messageID string, base int) (domain.PlanRevision, error) {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return domain.PlanRevision{}, err
	}
	if err := s.mayWork(ctx, p, t); err != nil {
		return domain.PlanRevision{}, err
	}
	if t.State != domain.TaskRunning || t.PlanRevision == 0 {
		return domain.PlanRevision{}, fmt.Errorf("task %s: revise the plan in %s: %w", t.ID, t.State, domain.ErrInvalidTransition)
	}
	rev, err := s.Repo.Revision(ctx, t.ID, t.PlanRevision)
	if err != nil {
		return domain.PlanRevision{}, err
	}
	plan := rev.Plan()
	dec := json.NewDecoder(bytes.NewReader(steps))
	dec.DisallowUnknownFields()
	var next []domain.PlanStep
	if err := dec.Decode(&next); err != nil || dec.More() {
		return domain.PlanRevision{}, &domain.ValidationError{Field: "steps", Code: "invalid"}
	}
	// A retry of the same revision (the executor is idempotent) finds the steps in place and adds no revision.
	cur, proposed := plan, plan
	proposed.Steps = next
	if was, err := cur.Normalize().CanonicalJSON(); err == nil {
		if now, err := proposed.Normalize().CanonicalJSON(); err == nil && bytes.Equal(was, now) {
			return rev, nil
		}
	}
	// KIN-582: the person confirmed against revision base; a later one is not replaced unseen.
	if base != 0 && rev.Number() != base {
		return domain.PlanRevision{}, fmt.Errorf("task %s: the plan is at revision %d, not %d: %w", t.ID, rev.Number(), base, domain.ErrInvalidTransition)
	}
	plan.Steps = next
	return s.ReviseRunningPlan(ctx, taskID, plan, p.UserID, messageID)
}

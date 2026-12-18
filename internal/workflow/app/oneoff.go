package app

import (
	"context"
	"fmt"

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
	// Waiting is the routing's reason when nothing could take the run (placed false).
	Waiting string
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
			out.Waiting = string(why.Code) // says why nothing was sent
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

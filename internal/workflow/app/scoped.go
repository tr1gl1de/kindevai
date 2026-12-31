package app

import (
	"context"
	"fmt"
	"slices"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// A one-off read-only run over several projects (KIN-653, the main chat). It has no checkout and no repository token.
// The runner is chosen first and the prompt is composed for the projects it covers, so nothing of a project reaches a
// runner, a CLI or a network profile that project does not allow (domain.PickCover).

// ScopedRun is such a run to place.
type ScopedRun struct {
	// OwnerID names the run's pseudo-task on the runner: its CLI sessions are the person's own.
	OwnerID  string
	Projects []string
	StepID   string
	Fence    int64
	// PrevRunner and PrevAgent ran the previous turn.
	PrevRunner, PrevAgent string
	// Compose writes the prompt for the runner chosen, and names the CLI session to continue ("" for a fresh one). ok
	// false: the caller does not want the run sent after all.
	Compose func(t ScopedTarget) (prompt, resume string, ok bool)
	// Attachments are files the run's CLI gets to read, as for a one-off run: the person's own, sent with their messages.
	Attachments []domain.Attachment
}

// ScopedTarget is where a run is about to go, and the projects it may be told of.
type ScopedTarget struct {
	RunnerID, Agent string
	Projects        []string
}

// ScopedPlacement says where the run was sent and which projects are not covered.
type ScopedPlacement struct {
	RunnerID, Agent string
	Projects        []string
	Uncovered       map[string]domain.UncoveredReason
	// Waiting is why nothing could take the run (placed false).
	Waiting domain.ChatWait
	Timeout int64 // seconds
}

// PlaceScoped routes the run to the runner that may serve the most of its projects and sends it. ok is false (nothing
// sent) when none can take it now.
func (s *Service) PlaceScoped(ctx context.Context, r ScopedRun) (ScopedPlacement, bool, error) {
	if s.Discussion == nil || s.Dispatcher == nil || s.Runners == nil || s.Agents == nil || r.Compose == nil {
		return ScopedPlacement{}, false, nil
	}
	var out ScopedPlacement
	var placed bool
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		in := domain.CoverInput{PrevRunner: r.PrevRunner, PrevAgent: r.PrevAgent}
		var cooling []func(string, string) (domain.Cooling, bool)
		var near []func(string, string) bool
		for _, id := range r.Projects {
			route, err := s.Agents.Route(ctx, id, RoleTaskChat, "")
			if err != nil {
				return fmt.Errorf("routing the task chat: %w", err)
			}
			all, err := s.Runners.Candidates(ctx, id)
			if err != nil {
				return fmt.Errorf("runners of project %s: %w", id, err)
			}
			if route.Cooling != nil {
				cooling = append(cooling, route.Cooling)
			}
			if route.NearLimit != nil {
				near = append(near, route.NearLimit)
			}
			in.Projects = append(in.Projects, domain.CoverProject{ID: id, Chain: route.Chain, Runners: chatCandidates(all)})
		}
		in.Cooling = func(runner, agent string) bool {
			return slices.ContainsFunc(cooling, func(f func(string, string) (domain.Cooling, bool)) bool {
				_, held := f(runner, agent)
				return held
			})
		}
		in.NearLimit = func(runner, agent string) bool {
			return slices.ContainsFunc(near, func(f func(string, string) bool) bool { return f(runner, agent) })
		}
		if s.EgressGroups != nil {
			group, err := s.EgressGroups(ctx)
			if err != nil {
				return fmt.Errorf("reading the network profiles: %w", err)
			}
			in.Group = group
		}
		var err error
		if in.Held, err = s.chatHeld(ctx); err != nil {
			return err
		}
		cover, uncovered := domain.PickCover(in)
		out.Uncovered = uncovered
		switch {
		case len(cover.Projects) == 0:
			out.Waiting = domain.ChatWaitNoRunner
			for _, why := range uncovered {
				if why == domain.UncoveredNoAgent {
					out.Waiting = domain.ChatWaitNoAgent
				}
			}
			return nil
		case cover.Full:
			out.Waiting = domain.ChatWaitBusy
			return nil
		}
		lim, err := s.Discussion.DiscussionLimits(ctx)
		if err != nil {
			return err
		}
		agent := cover.Choice.Agent
		prompt, resume, ok := r.Compose(ScopedTarget{RunnerID: cover.Runner.ID, Agent: agent, Projects: cover.Projects})
		if !ok {
			return nil
		}
		if err := s.Dispatcher.Assign(ctx, cover.Runner.ID, Assignment{StepID: r.StepID, StepKey: chatStepKey, Fence: r.Fence,
			ExecutionID: r.StepID, ProjectID: cover.Representative, ChatOwner: r.OwnerID, Agent: agent,
			Model: cover.Choice.Model, Role: RoleChat, Prompt: prompt, Resume: resume, Timeout: lim.ChatAnswerTimeout,
			MaxTokens: int64(lim.ChatAnswerTokens), Attachments: r.Attachments}); err != nil {
			return fmt.Errorf("sending the run: %w", err)
		}
		out.RunnerID, out.Agent, out.Projects, out.Timeout = cover.Runner.ID, agent, cover.Projects,
			int64(lim.ChatAnswerTimeout.Seconds())
		placed = true
		return nil
	})
	return out, placed, err
}

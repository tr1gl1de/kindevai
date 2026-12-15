package app

import (
	"context"
	"errors"
	"slices"
	"strings"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
)

// Starting the agent from an issue's card (KIN-379). It is the intake without the tag: the same task, in the name of the
// person who pressed the button, at once and in one transaction, because the copy already has the issue. The tag may come
// before, after or never: the issue has one task either way.

// ErrPlannerUnavailable: nothing can plan tasks in this process.
var ErrPlannerUnavailable = errors.New("the planner is not available")

// ErrStartLimit: the member started agents in the project as often as they may for now (KIN-384).
var ErrStartLimit = errors.New("the member's daily starts are used up")

// IssueStart asks the workflow to start the agent for an issue.
type IssueStart struct {
	ProjectID, IssueID, Title string
	Repository, Agent         string
	Plan                      bool // the person may have tasks planned
	Actor                     auth.Principal
	RequestKey                string // the run's key (KIN-397): a retry gets the task the first try created
}

// IssueStarted is what came of it.
type IssueStarted struct {
	TaskID  string
	Created bool
	Planned bool // planning started
	Active  bool // the issue's task was under way already and nothing changed
	Waits   bool // it has a task that a project admin has to plan; nothing changed
	// Replaced is the finished task the new one follows.
	Replaced string
	// Again: an earlier try with the same key created the task (KIN-397); nothing changed now.
	Again bool
}

// AgentOffer is an AI CLI a person may choose, or why not.
type AgentOffer struct {
	Agent     string
	Available bool
	Reason    string
}

// IssueStarter is the workflow context as a run needs it; StartIssue joins the caller's transaction.
type IssueStarter interface {
	StartIssue(ctx context.Context, s IssueStart) (IssueStarted, error)
	AgentOffers(ctx context.Context, projectID string) ([]AgentOffer, error)
}

// IssueRuns starts the agent for issues of the board.
type IssueRuns struct {
	Boards *Boards
	Intake *Intake
	Tasks  IssueStarter
}

// RunChoices is what a person may choose before a run.
type RunChoices struct {
	Agents []AgentOffer
	Plans  bool // a run starts planning; otherwise somebody who may start agents does it
}

// Choices says what there is to choose (anybody who may start AI in the project).
func (r *IssueRuns) Choices(ctx context.Context, actor auth.Principal, projectID string) (RunChoices, error) {
	if _, err := r.Boards.open(ctx, actor, projectID); err != nil {
		return RunChoices{}, err
	}
	if err := r.Intake.mayRun(ctx, actor, projectID); err != nil {
		return RunChoices{}, err
	}
	starts, err := r.Intake.Access.CanStartAgent(ctx, projectID, actor.UserID)
	if err != nil {
		return RunChoices{}, err
	}
	byTag, err := r.Intake.Access.CanStartByTag(ctx, projectID, actor.UserID)
	if err != nil {
		return RunChoices{}, err
	}
	b, err := r.Intake.Store.Binding(ctx, projectID)
	if err != nil {
		return RunChoices{}, err
	}
	agents, err := r.Tasks.AgentOffers(ctx, projectID)
	return RunChoices{Agents: agents, Plans: starts || b.AutoPlan && byTag}, err
}

// Run starts the agent for an issue the person sees. repository and agent are optional; requestKey is the run's key
// (KIN-397): a retry with it whose first answer was lost gets the task the first try created, and records nothing again.
func (r *IssueRuns) Run(ctx context.Context, actor auth.Principal, projectID, issueID, repository, agent, requestKey string) (IssueStarted, error) {
	in := r.Intake
	if requestkey.Valid(requestKey) != nil {
		return IssueStarted{}, &domain.ValidationError{Field: "requestKey", Code: "invalid"}
	}
	if _, _, err := r.Boards.issue(ctx, actor, projectID, issueID); err != nil {
		return IssueStarted{}, err
	}
	if err := in.mayRun(ctx, actor, projectID); err != nil {
		return IssueStarted{}, err
	}
	if agent != "" {
		if err := r.offered(ctx, projectID, agent); err != nil {
			return IssueStarted{}, err
		}
	}
	var out IssueStarted
	err := in.Integrations.inTx(ctx, func(ctx context.Context) error {
		// Again in the transaction: the board may have been closed, the project have left YouTrack, or the issue the copy.
		_, issue, err := r.Boards.issue(ctx, actor, projectID, issueID)
		if err != nil {
			return err
		}
		b, err := in.Store.Binding(ctx, projectID)
		if err != nil {
			return err
		}
		if repository, err = r.repository(ctx, projectID, repository); err != nil {
			return err
		}
		starts, err := in.Access.CanStartAgent(ctx, projectID, actor.UserID)
		if err != nil {
			return err
		}
		title := domain.IssueSnapshot{ID: issue.ID, Summary: issue.Summary}.TaskTitle()
		if out, err = r.Tasks.StartIssue(ctx, IssueStart{ProjectID: projectID, IssueID: issue.ID, Title: title, Repository: repository,
			Agent: agent, Plan: starts, Actor: actor, RequestKey: requestKey}); err != nil {
			return err
		}
		if out.Active || out.Waits || out.Again {
			return nil
		}
		details := map[string]string{"issue": issue.ID, "initiator": actor.UserID, "channel": domain.ChannelManual}
		if repository != "" {
			details["repository"] = repository
		}
		if agent != "" {
			details["agent"] = agent
		}
		if out.Replaced != "" {
			details["replaces"] = out.Replaced
		}
		rec := domain.IntakeRecord{ProjectID: projectID, IssueID: issue.ID, IssueUpdated: issue.Updated, Outcome: domain.OutcomeUnchanged,
			Initiator: actor.UserID, TaskID: out.TaskID, Channel: domain.ChannelManual, ProcessedAt: in.now()}
		kind := KindYouTrackRunRequested
		if out.Created {
			rec.Outcome, kind = domain.OutcomeCreated, KindYouTrackTaskCreated
		}
		if prev, seen, err := in.Store.IntakeRecord(ctx, projectID, issue.ID); err != nil {
			return err
		} else if seen {
			rec.Reporter, rec.IssueUpdated = prev.Reporter, max(prev.IssueUpdated, issue.Updated)
		}
		if err := in.Store.SaveIntakeRecord(ctx, rec); err != nil {
			return err
		}
		if err := in.Integrations.record(ctx, auditapp.UserActor(actor), kind, projectID, "task:"+out.TaskID, details); err != nil {
			return err
		}
		if !out.Created || out.Planned || !b.AutoPlan {
			return nil
		}
		// A member's run goes on as a tagged issue does: planned at once only if the project says so.
		outcome, err := in.autoPlan(ctx, projectID, out.TaskID, issue.ID, actor.UserID)
		out.Planned = outcome == AutoPlanStarted
		return err
	})
	if err != nil {
		return IssueStarted{}, err
	}
	return out, nil
}

// offered refuses an AI CLI that cannot be chosen now, with the reason as the code.
func (r *IssueRuns) offered(ctx context.Context, projectID, agent string) error {
	offers, err := r.Tasks.AgentOffers(ctx, projectID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(offers, func(o AgentOffer) bool { return o.Agent == agent })
	switch {
	case i < 0:
		return &domain.ValidationError{Field: "agent", Code: "agent_unknown"}
	case !offers[i].Available:
		return &domain.ValidationError{Field: "agent", Code: "agent_" + offers[i].Reason}
	}
	return nil
}

// repository returns the project's repository with the name as it is registered; "" stays "".
func (r *IssueRuns) repository(ctx context.Context, projectID, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	rs, err := r.Intake.Integrations.RepositoriesOf(ctx, projectID)
	if err != nil {
		return "", err
	}
	for _, x := range rs {
		if strings.EqualFold(x.FullName(), name) {
			return x.FullName(), nil
		}
	}
	return "", &domain.ValidationError{Field: "repository", Code: "repository_not_in_project"}
}

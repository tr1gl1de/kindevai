package workflow

import (
	"context"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// TaskBlockers is the workflow's blockers read model (workflowapp.TaskBlockers).
type TaskBlockers interface {
	Blockers(ctx context.Context, projectIDs []string) ([]workflowapp.TaskBlocker, error)
}

// Rights is the workflow's rule of who may answer an agent's question (workflowapp.Service).
type Rights interface {
	MayAnswer(ctx context.Context, p auth.Principal, tasks []domain.Task) (map[string]bool, error)
}

// Blockers gives the tracker what holds the workflow's tasks (KIN-244).
type Blockers struct {
	Tasks  TaskBlockers
	Rights Rights
}

var _ trackerapp.WorkBlockers = Blockers{}

// WorkBlockers implements trackerapp.WorkBlockers.
func (b Blockers) WorkBlockers(ctx context.Context, projectIDs []string) ([]trackerapp.WorkBlocker, error) {
	list, err := b.Tasks.Blockers(ctx, projectIDs)
	if err != nil {
		return nil, err
	}
	out := make([]trackerapp.WorkBlocker, 0, len(list))
	for _, x := range list {
		issue := x.Task.Issue()
		var sdk *trackerapp.BlockerSDK
		if x.SDK != nil {
			sdk = &trackerapp.BlockerSDK{Name: x.SDK.Name, Version: x.SDK.Version, Code: x.SDK.Code}
		}
		out = append(out, trackerapp.WorkBlocker{ID: x.ID, SDK: sdk, Kind: trackerapp.BlockerKind(x.Kind), ProjectID: x.Task.ProjectID,
			TaskID: x.Task.ID, TaskTitle: x.Task.Title, TaskState: string(x.Task.State), IssueProvider: string(issue.Provider),
			IssueKey: issue.Key, CardID: x.Task.LocalIssueID, TaskCreatedBy: x.Task.CreatedBy, StepKey: x.StepKey, StepTitle: x.StepTitle,
			ApprovalID: x.ApprovalID, RunnerID: x.RunnerID, Agent: x.Agent, Since: x.Since, Detail: x.Detail, RetryAt: x.RetryAt,
			NeedsOwner: x.NeedsOwner, Planned: x.Planned, MissingTools: x.MissingTools, LackingRunners: lackingRunners(x.LackingRunners)})
	}
	return out, nil
}

// Answerable implements trackerapp.WorkBlockers.
func (b Blockers) Answerable(ctx context.Context, a projects.Actor, blockers []trackerapp.WorkBlocker) (map[string]bool, error) {
	tasks := make([]domain.Task, 0, len(blockers))
	for _, x := range blockers {
		tasks = append(tasks, domain.Task{ID: x.TaskID, ProjectID: x.ProjectID, CreatedBy: x.TaskCreatedBy})
	}
	return b.Rights.MayAnswer(ctx, auth.Principal{UserID: a.UserID, Login: a.Login, Owner: a.Owner}, tasks)
}

func lackingRunners(rs []workflowapp.LackingRunner) []trackerapp.BlockerRunner {
	if len(rs) == 0 {
		return nil
	}
	out := make([]trackerapp.BlockerRunner, 0, len(rs))
	for _, r := range rs {
		out = append(out, trackerapp.BlockerRunner{ID: r.ID, Name: r.Name, Missing: r.Missing, OS: r.OS, WSL: r.WSL})
	}
	return out
}

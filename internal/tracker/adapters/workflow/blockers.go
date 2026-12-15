package workflow

import (
	"context"

	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// TaskBlockers is the workflow's blockers read model (workflowapp.TaskBlockers).
type TaskBlockers interface {
	Blockers(ctx context.Context, projectIDs []string) ([]workflowapp.TaskBlocker, error)
}

// Blockers gives the tracker what holds the workflow's tasks (KIN-244).
type Blockers struct{ Tasks TaskBlockers }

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
		out = append(out, trackerapp.WorkBlocker{ID: x.ID, Kind: trackerapp.BlockerKind(x.Kind), ProjectID: x.Task.ProjectID,
			TaskID: x.Task.ID, TaskTitle: x.Task.Title, TaskState: string(x.Task.State), IssueProvider: string(issue.Provider),
			IssueKey: issue.Key, CardID: x.Task.LocalIssueID, StepKey: x.StepKey, StepTitle: x.StepTitle,
			ApprovalID: x.ApprovalID, RunnerID: x.RunnerID, Agent: x.Agent, Since: x.Since, Detail: x.Detail, RetryAt: x.RetryAt,
			NeedsOwner: x.NeedsOwner, Planned: x.Planned, MissingTools: x.MissingTools, LackingRunners: lackingRunners(x.LackingRunners)})
	}
	return out, nil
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

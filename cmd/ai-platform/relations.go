package main

import (
	"context"

	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// taskRelations answers the task list with the links of the tasks' cards (KIN-688): one query of each tracker, whatever the
// number of tasks.
type taskRelations struct {
	local  *trackerapp.Service
	boards *integrationsapp.Boards
}

func (r taskRelations) Relations(ctx context.Context, p auth.Principal, tasks []workflow.Task) (map[string]workflow.Relations, error) {
	var cards []string
	var keys []integrations.IssueKey
	for _, t := range tasks {
		switch {
		case t.LocalIssueID != "":
			cards = append(cards, t.LocalIssueID)
		case t.YouTrackIssue != "":
			keys = append(keys, integrations.IssueKey{ProjectID: t.ProjectID, IssueID: t.YouTrackIssue})
		}
	}
	out := map[string]workflow.Relations{}
	if len(cards) > 0 {
		by, err := r.local.CardRelations(ctx, cards)
		if err != nil {
			return nil, err
		}
		for _, t := range tasks {
			if x, ok := by[t.LocalIssueID]; ok {
				out[t.ID] = workflow.Relations(x)
			}
		}
	}
	by, err := r.boards.Relations(ctx, keys, p.Owner)
	if err != nil {
		return nil, err
	}
	for _, t := range tasks {
		if x, ok := by[integrations.IssueKey{ProjectID: t.ProjectID, IssueID: t.YouTrackIssue}]; ok {
			out[t.ID] = workflow.Relations(x)
		}
	}
	return out, nil
}

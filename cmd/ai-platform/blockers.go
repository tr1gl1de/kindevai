package main

import (
	"context"
	"database/sql"

	approvalswf "github.com/tr1gl1de/kindevai/internal/approvals/adapters/workflow"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	trackerhttp "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
	trackerdb "github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	trackerwf "github.com/tr1gl1de/kindevai/internal/tracker/adapters/workflow"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// wireBlockers serves GET /api/blockers (KIN-244) and puts the blockers on the board's cards: the workflow's part over
// its tables, the pending approvals and the runners' directory (KIN-243), the cards' part over the tracker's.
func wireBlockers(d *sql.DB, trk *trackerModule, apv *approvalsModule, runners workflowapp.RunnerDirectory) *trackerhttp.BlockersHandler {
	b := &trackerapp.Blockers{Repo: trackerdb.New(d), Projects: trk.Projects, People: trk.Projects, Now: trk.Service.Now,
		Work: trackerwf.Blockers{Tasks: &workflowapp.TaskBlockers{Service: apv.Workflow, Repo: workflowdb.New(d),
			Runners: runners, Approvals: approvalswf.Pending{Svc: apv.Approvals}}, Rights: apv.Workflow}}
	trk.Service.Blockers = b
	apv.Workflow.Holds = b // KIN-627: the task list's groups are told by the same holds
	return &trackerhttp.BlockersHandler{Blockers: b, Handler: trk.API}
}

// VisibleProjects implements trackerapp.ProjectLister.
func (p trackerProjects) VisibleProjects(ctx context.Context, a projects.Actor) ([]trackerapp.VisibleProject, error) {
	ps, err := p.svc.List(ctx, a)
	if err != nil {
		return nil, err
	}
	out := make([]trackerapp.VisibleProject, 0, len(ps))
	for _, v := range ps {
		out = append(out, trackerapp.VisibleProject{ID: v.Project.ID, Name: string(v.Project.Name),
			Manager: a.Owner || v.MyRole == string(projects.RoleProjectAdmin)})
	}
	return out, nil
}

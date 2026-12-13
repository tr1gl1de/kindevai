package main

import (
	"context"
	"errors"

	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	identityapp "github.com/tr1gl1de/kindevai/internal/identity/app"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// guideRepository finds the setup guide's repository in the integrations context (KIN-162, KIN-282).
type guideRepository struct{ db *integrationsdb.Repository }

func (s guideRepository) GuideRepository(ctx context.Context) (*identityapp.GuideRepository, error) {
	r, err := s.db.FirstRepository(ctx)
	if errors.Is(err, integrations.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &identityapp.GuideRepository{ProjectID: r.ProjectID, FullName: r.FullName(), Branch: r.IntegrationBranch,
		Ready: r.GitHub.Sync.Status == integrations.CheckOK && !r.GitHub.BranchMissing}, nil
}

// sampleTasks starts the setup guide's first task (KIN-282): the tracker's card and run, held for the Owner by the
// approvals context.
type sampleTasks struct {
	samples *trackerapp.Samples
	wf      *workflowapp.Service
}

// wireSampleTask gives the setup guide its first task. Call it after wireTrackerWorkflow.
func wireSampleTask(guide *identityapp.SetupGuideService, trk *trackerModule, tasks *workflowdb.Repository, wf *workflowapp.Service,
	apv *approvalsapp.Service) {
	guide.Tasks = tasks
	trk.Runs.CarryHold = apv.CarryAskMe // also for cards whose task the Owner holds on the task's page
	guide.Samples = sampleTasks{wf: wf, samples: &trackerapp.Samples{Cards: trk.Service, Runs: trk.Runs, Tx: trk.Service.Tx,
		Hold: func(ctx context.Context, a projects.Actor, taskID string) error {
			_, err := apv.SetAskMe(ctx, auth.Principal{UserID: a.UserID, Login: a.Login, Owner: a.Owner}, taskID, true)
			return err
		}}}
}

func (s sampleTasks) Start(ctx context.Context, p auth.Principal, projectID, language string) (string, error) {
	r, err := s.samples.Start(ctx, projects.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner}, projectID, language)
	switch {
	case errors.Is(err, tracker.ErrNotLocalTracker):
		return "", identityapp.ErrSampleTracker
	case errors.Is(err, trackerapp.ErrAgentUnavailable):
		return "", identityapp.ErrSampleUnavailable
	}
	return r.TaskID, err
}

func (s sampleTasks) Open(ctx context.Context, taskID string) (bool, error) {
	t, err := s.wf.Task(ctx, taskID)
	if errors.Is(err, workflow.ErrNotFound) {
		return false, nil
	}
	return err == nil && !t.State.Terminal(), err
}

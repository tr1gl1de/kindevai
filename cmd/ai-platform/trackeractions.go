package main

import (
	"context"

	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// wireTrackerActions takes the tracker actions of the agents (KIN-477): a report of an attempt is stored and enqueued in
// one transaction; the outbox delivery checks the issue in YouTrack and the evidence commit on GitHub and hands the
// accepted writes to the write-back sync; Recheck (run by the retention sweep) takes up the actions waiting for their
// commit to be merged. Called by wireWriteBack, before msg.start.
func wireTrackerActions(wf *workflowapp.Service, inst *bootstrap.Installation, msg *messagingModule, integ *integrationsModule,
	sync *integrationsapp.IssueSync) *integrationsapp.TrackerActions {
	t := &integrationsapp.TrackerActions{Connection: integ.Service, Store: integrationsdb.New(inst.DB), Issues: &youtrack.Client{},
		Commits: integ.GitHub, Writer: sync, Outbox: msg.Outbox, Audit: integ.Service.Audit, Tx: db.Transactor{DB: inst.DB}}
	msg.Outbox.Handle(integrationsapp.TopicTrackerAction, t.HandleTrackerAction)
	msg.Outbox.OnDead(integrationsapp.TopicTrackerAction, t.HandleDead)
	tx := db.Transactor{DB: inst.DB}
	wf.TrackerActionsSeen = func(ctx context.Context, run workflowapp.TrackerRun, raw []byte) error {
		return tx.InTx(ctx, func(ctx context.Context) error {
			_, err := t.Submit(ctx, integrationsapp.TrackerRun{TaskID: run.TaskID, StepID: run.StepID, Fence: run.Fence,
				RunnerID: run.RunnerID, ProjectID: run.ProjectID, Repository: run.Repository, OwnIssue: run.OwnIssue}, raw)
			return err
		})
	}
	return t
}

// recheckOnly runs a sweep that removes nothing (the retention sweep logs counts as removals).
func recheckOnly(f func(context.Context) (int, error)) func(context.Context) (int, error) {
	return func(ctx context.Context) (int, error) {
		_, err := f(ctx)
		return 0, err
	}
}

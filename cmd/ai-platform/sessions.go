package main

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// wireSessionPurge has the runners remove a finished task's CLI sessions (KIN-239) in the attachment sweep, after the
// attachments' retention periods.
func wireSessionPurge(wf *workflowapp.Service, inst *bootstrap.Installation, ch *runnersapp.Channel) {
	wf.SessionPurges = workflowdb.New(inst.DB)
	wf.RunnerSessions = runnerSessions{runners: runnersdb.New(inst.DB), ch: ch}
}

// runnerSessions queues sessions.purge in the command logs: an offline runner gets it when it connects again.
type runnerSessions struct {
	runners interface {
		Runners(ctx context.Context) ([]runners.Runner, error)
	}
	ch *runnersapp.Channel
}

// PurgeSessions tells every runner that may hold a session of the task: those known to have worked on it, and those
// of its project (a planning run names only the last runner it was on). A runner without such a session does nothing;
// one whose agent predates the command is skipped and keeps its 30-day expiry.
func (r runnerSessions) PurgeSessions(ctx context.Context, t workflow.Task, ranOn []string) error {
	all, err := r.runners.Runners(ctx)
	if err != nil {
		return err
	}
	for _, x := range all {
		if x.Status != runners.StatusApproved && x.Status != runners.StatusDisabled ||
			!slices.Contains(ranOn, x.ID) && !slices.Contains(x.ProjectIDs, t.ProjectID) {
			continue
		}
		err := r.ch.Send(ctx, x.ID, fmt.Sprintf("sessions-purge/%s/%d", t.ID, t.Version), protocol.CommandSessionsPurge,
			protocol.SessionsPurge{Project: t.ProjectID, Task: t.ID})
		if err != nil && !errors.Is(err, protocol.ErrAgentUpdateRequired) {
			return err
		}
	}
	return nil
}

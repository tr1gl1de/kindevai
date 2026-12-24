package main

import (
	"context"
	"log/slog"
	"testing"
	"time"

	orchhttp "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/httpapi"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// recoverySpy reports the recovery's first question to the database.
type recoverySpy struct {
	orchapp.Repository
	asked chan struct{}
}

func (s recoverySpy) ProjectsWithUnanswered(context.Context) ([]string, error) {
	s.asked <- struct{}{}
	return nil, nil
}

// KIN-635: the runs' recovery places runs through the workflow, whose routing, runners and discussion are wired after
// this call: it may only start once serve has everything together.
func TestOrchestratorRunsStartOnlyWhenTold(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	spy := recoverySpy{asked: make(chan struct{}, 1)}
	logger := slog.New(slog.DiscardHandler)
	svc := &orchapp.Service{Repo: spy, Now: time.Now, Logger: logger}
	wf := &workflowapp.Service{}
	ch := &runnersapp.Channel{Executions: runnerExecutions{wf}}
	start := wireOrchestratorRuns(d, nil, svc, &orchhttp.Handler{}, wf, ch, logger)
	select {
	case <-spy.asked:
		t.Fatal("the recovery ran while the dependencies were still being wired")
	case <-time.After(100 * time.Millisecond):
	}
	stop := start(t.Context())
	defer stop()
	select {
	case <-spy.asked:
	case <-time.After(30 * time.Second): // t.Context ends only after the test: a bound of its own
		t.Fatal("no recovery after start")
	}
}

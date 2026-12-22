package main

import (
	"context"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
)

// recoverEnv is the orchestrator on the real workflow and database, with an executor.
func recoverEnv(t *testing.T) (*controlPlane, *orchapp.Service) {
	t.Helper()
	cp, _ := plannerCP(t, plannerRouter{agent: "claude", model: "opus"})
	logger := slog.New(slog.DiscardHandler)
	projects := &projectsapp.Service{Repo: projectsdb.New(cp.inst.DB), Users: userDirectory{identitydb.NewUserRepository(cp.inst.DB)}}
	_, svc := newOrchestrator(cp.inst.DB, projects, newAudit(cp.inst, logger), logger)
	svc.Executor = orchestratorExecutor{cp.wf}
	return cp, svc
}

func (cp *controlPlane) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := cp.inst.DB.ExecContext(t.Context(), q, args...); err != nil {
		t.Fatal(err)
	}
}

func (cp *controlPlane) count(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := cp.inst.DB.QueryRowContext(t.Context(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// submitted runs an action and puts its row back to what a process that stopped before storing the outcome leaves.
func submitted(t *testing.T, cp *controlPlane, svc *orchapp.Service, payload string) orchdomain.ActionRecord {
	t.Helper()
	rec, err := svc.Submit(t.Context(), ownerP, "p1", "", []byte(payload))
	if err != nil || rec.Status != orchdomain.StatusApplied {
		t.Fatalf("%+v %v", rec, err)
	}
	cp.exec(t, "UPDATE orchestrator_actions SET status = 'accepted', result = '', task_id = '' WHERE id = ?", rec.ID)
	return rec
}

func (cp *controlPlane) recoverNow(t *testing.T, svc *orchapp.Service) {
	t.Helper()
	if err := svc.RecoverActions(t.Context(), orchestratorActors{shareAccounts{identitydb.NewUserRepository(cp.inst.DB)}}); err != nil {
		t.Fatal(err)
	}
}

func action(t *testing.T, svc *orchapp.Service, id string) orchdomain.ActionRecord {
	t.Helper()
	a, err := svc.Repo.Action(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// KIN-592: the types domain.ActionType.Repeatable names really are harmless to repeat on the real workflow: one task, one
// planning run, one note.
func TestRecoveredActionsTakeEffectOnce(t *testing.T) {
	t.Parallel()
	cp, svc := recoverEnv(t)
	create := submitted(t, cp, svc, `{"type":"create_task","title":"Fix login","text":"please"}`)
	cp.recoverNow(t, svc)
	if a := action(t, svc, create.ID); a.Status != orchdomain.StatusApplied || a.TaskID != create.TaskID {
		t.Fatalf("%+v, want the task %s", a, create.TaskID)
	}
	if tasks, runs := cp.count(t, "SELECT count(*) FROM tasks"), cp.count(t, "SELECT count(*) FROM planning_runs"); tasks != 1 || runs != 1 {
		t.Fatalf("%d tasks, %d planning runs", tasks, runs)
	}

	cp.exec(t, "UPDATE tasks SET state = 'RUNNING' WHERE id = ?", create.TaskID)
	note := submitted(t, cp, svc, `{"type":"note_task","taskId":"`+create.TaskID+`","text":"use the new API"}`)
	cp.recoverNow(t, svc)
	if a := action(t, svc, note.ID); a.Status != orchdomain.StatusApplied || cp.count(t, "SELECT count(*) FROM agent_notes") != 1 {
		t.Fatalf("%+v, %d notes", a, cp.count(t, "SELECT count(*) FROM agent_notes"))
	}
}

// KIN-592 AC2: an account disabled since does not act any more.
func TestRecoveryRefusesADisabledAccount(t *testing.T) {
	t.Parallel()
	cp, svc := recoverEnv(t)
	rec := submitted(t, cp, svc, `{"type":"create_task","title":"Fix login"}`)
	cp.exec(t, "DELETE FROM tasks")
	cp.exec(t, "UPDATE users SET disabled_at = '2026-12-01T00:00:00Z' WHERE id = ?", ownerP.UserID)
	cp.recoverNow(t, svc)
	if a := action(t, svc, rec.ID); a.Status != orchdomain.StatusFailed || a.Reason != orchdomain.ReasonForbidden || cp.count(t, "SELECT count(*) FROM tasks") != 0 {
		t.Fatalf("%+v", a)
	}
}

type switchPause struct {
	on    atomic.Bool
	asked atomic.Int32
}

func (p *switchPause) SchedulingPaused(context.Context) (bool, error) {
	p.asked.Add(1)
	return p.on.Load(), nil
}

// KIN-592 AC1: the start decides what a restart left, but not while maintenance mode refuses changes.
func TestStartRecoversActionsOnceMaintenanceIsOver(t *testing.T) {
	t.Parallel()
	cp, svc := recoverEnv(t)
	rec := submitted(t, cp, svc, `{"type":"create_task","title":"Fix login"}`)
	pause := &switchPause{}
	pause.on.Store(true)
	defer startOrchestratorRecovery(t.Context(), svc, identitydb.NewUserRepository(cp.inst.DB), pause, 5*time.Millisecond, slog.New(slog.DiscardHandler))()
	waitFor(t, "a second try", func() (bool, string) { return pause.asked.Load() > 1, "" })
	if a := action(t, svc, rec.ID); a.Status != orchdomain.StatusAccepted {
		t.Fatalf("decided in maintenance mode: %+v", a)
	}
	pause.on.Store(false)
	waitFor(t, "the action to end", func() (bool, string) {
		a := action(t, svc, rec.ID)
		return a.Status == orchdomain.StatusApplied, string(a.Status)
	})
}

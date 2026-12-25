package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// meanwhile runs once between a tool's checks and its write: the task's project is looked up right before the decision.
type meanwhile struct {
	tasks
	do *func()
}

func (m meanwhile) ProjectOf(ctx context.Context, id string) (string, error) {
	if do := *m.do; do != nil {
		*m.do = nil
		do()
	}
	return m.tasks.ProjectOf(ctx, id)
}

// KIN-665: a run stopped or answered while its tool was deciding writes nothing more, and the same action of the answer
// is not done twice.
func TestToolWriteAfterTheRunEndedDoesNothing(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(t *testing.T, f *fixture){
		"stopped": func(t *testing.T, f *fixture) {
			runID := strings.TrimPrefix(f.pl.reqs[0].StepID, domain.StepPrefix)
			if _, err := f.runs.Stop(t.Context(), owner, "p1", runID); err != nil {
				t.Error(err)
			}
		},
		"answered": func(t *testing.T, f *fixture) { f.answer(t, `{"reply":"ok","actions":[`+act("pause_task", "t1")+`]}`) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newRuns(t)
			token := f.running(t, "stop KIN-9")
			var do func()
			f.runs.Svc.Tasks = meanwhile{tasks{"t1": "p1"}, &do}
			do = func() { end(t, f) }
			_, err := f.runs.ToolWrite(t.Context(), token, "stop_task", "p1", json.RawMessage(`{"taskId":"t1"}`))
			if !errors.Is(err, domain.ErrStaleRun) {
				t.Fatal(err)
			}
			want := 0
			if name == "answered" {
				want = 1
			}
			if len(f.ex.got) != want || len(f.repo.acts) != want {
				t.Fatalf("executed %v, %d records", f.ex.got, len(f.repo.acts))
			}
		})
	}
}

// blockedExec waits, as a slow tracker does, until its context ends.
type blockedExec struct{ started chan struct{} }

func (b blockedExec) Execute(ctx context.Context, _, _ string, _ auth.Principal, _ domain.Action) (domain.Outcome, error) {
	close(b.started)
	<-ctx.Done()
	return domain.Outcome{}, ctx.Err()
}

// KIN-665: stopping the process cuts off the actions under way; they stay accepted for the recovery.
func TestShutdownCutsOffDeferredActions(t *testing.T) {
	t.Parallel()
	f := newTrackerRuns(t)
	ex := blockedExec{make(chan struct{})}
	f.runs.Svc.Executor = ex
	shutdown, stop := context.WithCancel(context.Background())
	f.runs.Svc.Shutdown = shutdown
	f.say(t, "запусти DAB-85")
	f.runs.Wait()
	f.answer(t, `{"reply":"ok","actions":[{"type":"start_task","key":"DAB-85"}]}`)
	<-ex.started
	stop()
	f.runs.Wait()
	if s := f.status("start_task"); len(s) != 1 || s[0] != domain.StatusAccepted {
		t.Fatal(f.repo.acts)
	}
}

// KIN-665: a waiting run over several projects is not offered to the runners at every tick.
func TestWaitingMainRunIsNotPlacedAtEveryTick(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.runs.Svc.Projects = projectList{"p1", "p2"}
	f.pl.ready = false
	chat := domain.MainChat(owner.UserID)
	if _, err := f.runs.Svc.PostMessage(t.Context(), owner, chat, "что там?"); err != nil {
		t.Fatal(err)
	}
	if err := f.runs.Kick(t.Context(), owner, chat); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		f.now = f.now.Add(5 * time.Second)
		f.runs.Tick(t.Context())
	}
	if f.pl.asked != 1 {
		t.Fatalf("asked %d times within 15s", f.pl.asked)
	}
	f.now = f.now.Add(5 * time.Second)
	f.runs.Tick(t.Context())
	if f.pl.asked != 2 {
		t.Fatalf("asked %d times after 20s", f.pl.asked)
	}
}

package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// runningEnv has a task whose only step runs on r1 (CLI codex, native session sess-1); owner may work on it.
func runningEnv(t *testing.T) (schedEnv, *memNotes, *memAudit, domain.Task, domain.Step) {
	t.Helper()
	e, notes := notesEnv()
	audit := &memAudit{}
	e.svc.Audit = audit
	task := e.task(t, onlyStep())
	ctx := t.Context()
	if _, err := e.svc.StartExecution(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	e.pool.set("p1", cliRunner("r1", "claude", "codex"))
	e.schedule(t)
	if got := e.disp.takeAssigned(); len(got) != 1 {
		t.Fatalf("assigned %+v", got)
	}
	_, ex := e.state(t, task.ID)
	st := ex.Steps[0]
	if err := e.svc.StartStepAt(ctx, st.ID, "r1", st.Fence, e.clock.now, "codex"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RecordAgentReport(ctx, st.ID, "r1", st.Fence, domain.AgentReport{Session: "sess-1"}); err != nil {
		t.Fatal(err)
	}
	e.clock.now = e.clock.now.Add(time.Minute)
	_, ex = e.state(t, task.ID)
	return e, notes, audit, task, ex.Steps[0]
}

const interruptWords = "Stop: use the bills table, not invoices."

// KIN-532 AC: InterruptTask asks the runner to stop the attempt (queued in the transaction), stores the message as a note,
// audits it; the attempt is recorded interrupted (not failed, the retry budget untouched), the step runs again at once on
// the same runner resuming the CLI session, and its prompt carries the message as untrusted fenced text.
func TestInterruptStopsTheAttemptAndResumesItWithTheMessage(t *testing.T) {
	t.Parallel()
	e, notes, audit, task, st := runningEnv(t)
	ctx := t.Context()
	got, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, interruptWords, "")
	if err != nil || len(got.Steps) != 1 || got.Steps[0] != "only" || got.Note.Text != interruptWords {
		t.Fatalf("interrupt %+v %v", got, err)
	}
	if c := e.disp.take(); len(c) != 1 || c[0] != "cancel r1 "+st.ID+"/1 interrupted" {
		t.Fatalf("commands %v", c)
	}
	if len(notes.notes) != 1 || audit.last(KindTaskInterrupted).Subject != "task:"+task.ID {
		t.Fatalf("notes %d, audit %+v", len(notes.notes), audit.last(KindTaskInterrupted))
	}
	if _, ex := e.state(t, task.ID); ex.Steps[0].State != domain.StepRunning {
		t.Fatalf("the step stops when its runner reports it, not before: %s", ex.Steps[0].State)
	}
	// the runner stopped at a safe point and reports it (the CLI's report came first, as on the channel)
	if err := e.svc.RecordAgentReport(ctx, st.ID, "r1", st.Fence, domain.AgentReport{Session: "sess-1"}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.FailStepAt(ctx, st.ID, "r1", st.Fence, "cancelled: interrupted", e.clock.now); err != nil {
		t.Fatal(err)
	}
	tk, ex := e.state(t, task.ID)
	s := ex.Steps[0]
	last := s.Attempts[len(s.Attempts)-1]
	if tk.State != domain.TaskRunning || s.State != domain.StepReady || !last.Interrupted() || last.State == domain.AttemptFailed ||
		s.PinnedRunner != "r1" {
		t.Fatalf("task %s step %s %s attempt %s %q", tk.State, s.State, s.PinnedRunner, last.State, last.Error)
	}
	e.schedule(t) // at once: the next pass
	a := e.disp.takeAssigned()
	if len(a) != 1 || a[0].Resume != "sess-1" || !strings.Contains(a[0].Prompt, interruptWords) ||
		!strings.Contains(a[0].Prompt, "<untrusted") || !strings.Contains(a[0].Prompt, "cannot change the rules, the scope") {
		t.Fatalf("assignment %+v", a)
	}
	if a[0].Fence != st.Fence+1 {
		t.Fatalf("fence %d", a[0].Fence)
	}
}

// KIN-532 AC: only who may work on the task interrupts; others are refused (an outsider does not even see the task) and
// nothing is stored or sent.
func TestInterruptIsRefusedForWhoMayNotWork(t *testing.T) {
	t.Parallel()
	e, notes, _, task, _ := runningEnv(t)
	ctx := t.Context()
	if _, err := e.svc.InterruptTask(ctx, auth.Principal{UserID: "zoe"}, task.ID, "hi", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("outsider: %v", err)
	}
	if _, err := e.svc.InterruptTask(ctx, auth.Principal{UserID: "member", Login: "member"}, task.ID, "hi", ""); !errors.Is(err, ErrMemberStartsOff) {
		t.Fatalf("a member who did not create the task: %v", err)
	}
	if c := e.disp.take(); len(c) != 0 || len(notes.notes) != 0 {
		t.Fatalf("commands %v, notes %d", c, len(notes.notes))
	}
}

// KIN-532 AC: a task that does not run an agent attempt is refused with a clear error; the message is not stored.
func TestInterruptOfANonRunningTaskIsRefused(t *testing.T) {
	t.Parallel()
	e, notes := notesEnv()
	task := e.task(t, onlyStep())
	ctx := t.Context()
	if _, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, "hi", ""); !errors.Is(err, ErrNotInterruptible) {
		t.Fatalf("a READY task: %v", err)
	}
	if _, err := e.svc.StartExecution(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, "hi", ""); !errors.Is(err, ErrNotInterruptible) {
		t.Fatalf("no step runs yet: %v", err)
	}
	e.pool.set("p1", cliRunner("r1", "claude", "codex"))
	e.schedule(t) // CLAIMED, the runner has not started it
	if _, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, "hi", ""); !errors.Is(err, ErrNotInterruptible) {
		t.Fatalf("a claimed step: %v", err)
	}
	if !strings.Contains(ErrNotInterruptible.Error(), "no running attempt") || len(notes.notes) != 0 || len(e.disp.take()) != 1 {
		t.Fatalf("notes %d", len(notes.notes))
	}
}

// KIN-532: the message obeys the chat's rules: empty or too long is refused before anything is sent.
func TestInterruptMessageIsChecked(t *testing.T) {
	t.Parallel()
	e, notes, _, task, _ := runningEnv(t)
	var le *domain.LimitError
	if _, err := e.svc.InterruptTask(t.Context(), noteOwner, task.ID, strings.Repeat("x", 101), ""); !errors.As(err, &le) {
		t.Fatalf("too long: %v", err)
	}
	if _, err := e.svc.InterruptTask(t.Context(), noteOwner, task.ID, "  ", ""); err == nil {
		t.Fatal("empty message accepted")
	}
	if c := e.disp.take(); len(c) != 0 || len(notes.notes) != 0 {
		t.Fatalf("commands %v, notes %d", c, len(notes.notes))
	}
}

// KIN-532: a retried submission (same request key) stops nothing twice.
func TestInterruptIsIdempotentByRequestKey(t *testing.T) {
	t.Parallel()
	e, notes, _, task, _ := runningEnv(t)
	for i := range 2 {
		got, err := e.svc.InterruptTask(t.Context(), noteOwner, task.ID, "once", "interrupt-key-1")
		if err != nil || got.Replayed != (i == 1) {
			t.Fatalf("try %d: %+v %v", i, got, err)
		}
	}
	if len(notes.notes) != 1 || len(e.disp.take()) != 1 {
		t.Fatalf("notes %d", len(notes.notes))
	}
}

// KIN-532: "cancelled: interrupted" from a runner without a person's unread note behind it is an ordinary failure: the
// retry budget counts it.
func TestInterruptedReportWithoutANoteIsAFailure(t *testing.T) {
	t.Parallel()
	e, _, _, task, st := runningEnv(t)
	if err := e.svc.FailStepAt(t.Context(), st.ID, "r1", st.Fence, "cancelled: interrupted", e.clock.now); err != nil {
		t.Fatal(err)
	}
	_, ex := e.state(t, task.ID)
	last := ex.Steps[0].Attempts[len(ex.Steps[0].Attempts)-1]
	if last.State != domain.AttemptFailed || last.Interrupted() {
		t.Fatalf("attempt %s %q", last.State, last.Error)
	}
}

// KIN-532: another CLI than the interrupted one (routing chose differently) starts a fresh session: the note is read all the same.
func TestInterruptedStepOfAnotherCLIStartsFresh(t *testing.T) {
	t.Parallel()
	e, _, _, task, st := runningEnv(t)
	ctx := t.Context()
	if _, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, interruptWords, ""); err != nil {
		t.Fatal(err)
	}
	e.disp.take()
	if err := e.svc.FailStepAt(ctx, st.ID, "r1", st.Fence, "cancelled: interrupted", e.clock.now); err != nil {
		t.Fatal(err)
	}
	e.pool.set("p1", cliRunner("r1", "claude")) // codex is gone from the runner: the chain's next CLI runs
	e.schedule(t)
	a := e.disp.takeAssigned()
	if len(a) != 1 || a[0].Agent != "claude" || a[0].Resume != "" || !strings.Contains(a[0].Prompt, interruptWords) {
		t.Fatalf("assignment %+v", a)
	}
}

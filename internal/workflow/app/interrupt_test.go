package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// interruptEnv has a task whose only step runs on r1 (CLI codex, native session sess-1); owner may work on it.
func interruptEnv(t *testing.T) (schedEnv, *memNotes, *memAudit, domain.Task, domain.Step) {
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
	e, notes, audit, task, st := interruptEnv(t)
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
	e, notes, _, task, _ := interruptEnv(t)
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

// KIN-532 AC: a task that does not work is refused with a clear error and the message is not stored; one that works but runs
// no attempt at this moment (nothing started yet, a claimed step) keeps the message for its next attempt ("queued", no cancel).
func TestInterruptOfANonRunningTaskIsRefused(t *testing.T) {
	t.Parallel()
	e, notes := notesEnv()
	task := e.task(t, onlyStep())
	ctx := t.Context()
	if _, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, "hi", ""); !errors.Is(err, ErrNotInterruptible) {
		t.Fatalf("a READY task: %v", err)
	}
	if len(notes.notes) != 0 {
		t.Fatal("a refused interrupt stored its message")
	}
	if _, err := e.svc.StartExecution(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	e.pool.set("p1", cliRunner("r1", "claude", "codex"))
	if got, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, "hi", ""); err != nil || got.Status != InterruptQueued {
		t.Fatalf("no attempt yet: %+v %v", got, err)
	}
	if len(notes.notes) != 1 {
		t.Fatalf("notes %d", len(notes.notes))
	}
	if _, err := e.svc.CancelTask(ctx, task.ID, "stop"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, "late", ""); !errors.Is(err, ErrNotInterruptible) {
		t.Fatalf("a cancelled task: %v", err)
	}
}

// KIN-532: the step between attempts after an interrupt (READY) takes the next message as a note too: it is read by the
// next attempt, nothing is sent to a runner.
func TestInterruptInTheGapIsQueued(t *testing.T) {
	t.Parallel()
	e, notes, _, task, st := interruptEnv(t)
	ctx := t.Context()
	if _, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, "first", ""); err != nil {
		t.Fatal(err)
	}
	e.disp.take()
	if err := e.svc.FailStepAt(ctx, st.ID, "r1", st.Fence, "cancelled: interrupted", e.clock.now); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, "second", "")
	if err != nil || got.Status != InterruptQueued {
		t.Fatalf("%+v %v", got, err)
	}
	e.schedule(t)
	a := e.disp.takeAssigned()
	if len(a) != 1 || !strings.Contains(a[0].Prompt, "first") || !strings.Contains(a[0].Prompt, "second") || len(notes.notes) != 2 {
		t.Fatalf("assignment %+v", a)
	}
}

// KIN-532: no dispatcher is checked first: nothing is stored.
func TestInterruptWithoutADispatcherStoresNothing(t *testing.T) {
	t.Parallel()
	e, notes, _, task, _ := interruptEnv(t)
	e.svc.Dispatcher = nil
	if _, err := e.svc.InterruptTask(t.Context(), noteOwner, task.ID, "hi", ""); !errors.Is(err, ErrNoDispatcher) || len(notes.notes) != 0 {
		t.Fatalf("%v, notes %d", err, len(notes.notes))
	}
}

// KIN-532: the message obeys the chat's rules: empty or too long is refused before anything is sent.
func TestInterruptMessageIsChecked(t *testing.T) {
	t.Parallel()
	e, notes, _, task, _ := interruptEnv(t)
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
	e, notes, _, task, _ := interruptEnv(t)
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

// KIN-532: "cancelled: interrupted" from a runner that no interrupt asked to stop is an ordinary failure, charged to the
// retry budget — also when a plain note of the person waits unread.
func TestForgedInterruptedReportIsAFailure(t *testing.T) {
	t.Parallel()
	e, _, _, task, st := interruptEnv(t)
	ctx := t.Context()
	if _, err := e.svc.PostAgentNote(ctx, noteOwner, task.ID, "just a note"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.FailStepAt(ctx, st.ID, "r1", st.Fence, "cancelled: interrupted", e.clock.now); err != nil {
		t.Fatal(err)
	}
	_, ex := e.state(t, task.ID)
	last := ex.Steps[0].Attempts[len(ex.Steps[0].Attempts)-1]
	if last.State != domain.AttemptFailed || last.Interrupted() {
		t.Fatalf("attempt %s %q", last.State, last.Error)
	}
}

// KIN-532: an interrupt marks the attempts it stops, not the task's others: a runner of step B cannot end its attempt as
// interrupted because step A was interrupted.
func TestInterruptOfOneStepDoesNotCoverAnother(t *testing.T) {
	t.Parallel()
	e, _ := notesEnv()
	plan := domain.Plan{Risk: domain.RiskL1, MaxParallel: 2, Summary: "s", Steps: []domain.PlanStep{
		{Key: "a", Title: "A", Repository: "api", Scope: []string{"src/"}}, {Key: "b", Title: "B", Repository: "web", Scope: []string{"web/"}}}}
	task := e.task(t, plan)
	ctx := t.Context()
	if _, err := e.svc.StartExecution(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	e.pool.set("p1", cliRunner("r1", "claude", "codex"), cliRunner("r2", "claude", "codex"))
	e.schedule(t)
	e.disp.take()
	_, ex := e.state(t, task.ID)
	for _, st := range ex.Steps {
		if err := e.svc.StartStepAt(ctx, st.ID, st.RunnerID, st.Fence, e.clock.now, "codex"); err != nil {
			t.Fatal(err)
		}
	}
	// the owner interrupts; then step A alone has the interrupt on its attempt, a forged report of step B is a failure
	if _, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, "now", ""); err != nil {
		t.Fatal(err)
	}
	_, ex = e.state(t, task.ID)
	for _, st := range ex.Steps {
		if a := st.Attempts[len(st.Attempts)-1]; a.Error != domain.InterruptRequestedMark {
			t.Fatalf("step %s attempt %q: both running attempts are asked to stop", st.Key, a.Error)
		}
	}
	// a step B whose attempt was not running when asked (claimed only) is not marked: a new env step
	e2, _ := notesEnv()
	task2 := e2.task(t, plan)
	if _, err := e2.svc.StartExecution(ctx, task2.ID); err != nil {
		t.Fatal(err)
	}
	e2.pool.set("p1", cliRunner("r1", "claude", "codex"), cliRunner("r2", "claude", "codex"))
	e2.schedule(t)
	_, ex2 := e2.state(t, task2.ID)
	a, b := ex2.Steps[0], ex2.Steps[1]
	if err := e2.svc.StartStepAt(ctx, a.ID, a.RunnerID, a.Fence, e2.clock.now, "codex"); err != nil { // only A runs
		t.Fatal(err)
	}
	if _, err := e2.svc.InterruptTask(ctx, noteOwner, task2.ID, "now", ""); err != nil {
		t.Fatal(err)
	}
	// B was only claimed: its claim was taken back; it is claimed again and starts after the request
	e2.schedule(t)
	_, ex2 = e2.state(t, task2.ID)
	b = ex2.Steps[1]
	if b.State != domain.StepClaimed {
		t.Fatalf("step b %s", b.State)
	}
	if err := e2.svc.StartStepAt(ctx, b.ID, b.RunnerID, b.Fence, e2.clock.now, "codex"); err != nil {
		t.Fatal(err)
	}
	if err := e2.svc.FailStepAt(ctx, b.ID, b.RunnerID, b.Fence, "cancelled: interrupted", e2.clock.now); err != nil {
		t.Fatal(err)
	}
	_, ex2 = e2.state(t, task2.ID)
	if last := ex2.Steps[1].Attempts[len(ex2.Steps[1].Attempts)-1]; last.State != domain.AttemptFailed {
		t.Fatalf("step B's forged end: %s %q", last.State, last.Error)
	}
}

// KIN-532: the runner that holds the interrupted step is disabled or revoked: the step is released like any pinned
// step, starts on another runner without the session, and its prompt still carries the message.
func TestInterruptedStepOfAReleasedRunnerStartsElsewhere(t *testing.T) {
	t.Parallel()
	e, _, _, task, st := interruptEnv(t)
	ctx := t.Context()
	if _, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, interruptWords, ""); err != nil {
		t.Fatal(err)
	}
	e.disp.take()
	if err := e.svc.FailStepAt(ctx, st.ID, "r1", st.Fence, "cancelled: interrupted", e.clock.now); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ReleaseRunner(ctx, "r1", ReleaseDisabled); err != nil {
		t.Fatal(err)
	}
	_, ex := e.state(t, task.ID)
	if ex.Steps[0].PinnedRunner != "" || ex.Steps[0].State != domain.StepReady {
		t.Fatalf("step %s pinned %q", ex.Steps[0].State, ex.Steps[0].PinnedRunner)
	}
	e.pool.set("p1", cliRunner("r2", "claude", "codex"))
	e.schedule(t)
	a := e.disp.takeAssigned()
	if len(a) != 1 || a[0].Resume != "" || !strings.Contains(a[0].Prompt, interruptWords) {
		t.Fatalf("assignment %+v", a)
	}
}

// KIN-532: the runner goes away before it reports the stop: the attempt is released with it (a lost attempt, as for any
// attempt), the step is not stuck, and the message is read by the next attempt wherever it runs.
func TestRunnerLostBeforeItReportsTheStop(t *testing.T) {
	t.Parallel()
	e, _, _, task, _ := interruptEnv(t)
	ctx := t.Context()
	if _, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, interruptWords, ""); err != nil {
		t.Fatal(err)
	}
	e.disp.take()
	if err := e.svc.ReleaseRunner(ctx, "r1", ReleaseRevoked); err != nil {
		t.Fatal(err)
	}
	_, ex := e.state(t, task.ID)
	if s := ex.Steps[0]; s.State != domain.StepReady || s.RunnerID != "" || s.PinnedRunner != "" {
		t.Fatalf("step %s runner %q pinned %q", s.State, s.RunnerID, s.PinnedRunner)
	}
	e.pool.set("p1", cliRunner("r2", "claude", "codex"))
	e.schedule(t)
	if a := e.disp.takeAssigned(); len(a) != 1 || !strings.Contains(a[0].Prompt, interruptWords) {
		t.Fatalf("assignment %+v", a)
	}
}

// KIN-532: another CLI than the interrupted one (routing chose differently) starts a fresh session: the note is read all the same.
func TestInterruptedStepOfAnotherCLIStartsFresh(t *testing.T) {
	t.Parallel()
	e, _, _, task, st := interruptEnv(t)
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

// KIN-532: an interrupt of a CLAIMED step (the prompt is sent, the attempt has not started) takes the claim back and cancels
// it, so the next claim's prompt carries the message: the correction is not lost when the attempt then succeeds.
func TestInterruptOfAClaimedStepReachesTheNextAttempt(t *testing.T) {
	t.Parallel()
	e, notes := notesEnv()
	task := e.task(t, onlyStep())
	ctx := t.Context()
	if _, err := e.svc.StartExecution(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	e.pool.set("p1", cliRunner("r1", "claude", "codex"))
	e.schedule(t)
	_, ex := e.state(t, task.ID)
	claimed := ex.Steps[0]
	if first := e.disp.takeAssigned(); len(first) != 1 || strings.Contains(first[0].Prompt, interruptWords) {
		t.Fatalf("first assignment %+v", first)
	}
	got, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, interruptWords, "")
	if err != nil || got.Status != InterruptStopping || len(got.Steps) != 1 {
		t.Fatalf("interrupt %+v %v", got, err)
	}
	if c := e.disp.take(); len(c) != 1 || !strings.HasPrefix(c[0], "cancel r1 "+claimed.ID+"/1 ") {
		t.Fatalf("commands %v", c)
	}
	if _, ex = e.state(t, task.ID); ex.Steps[0].State != domain.StepReady || ex.Steps[0].RunnerID != "" {
		t.Fatalf("step %s runner %q", ex.Steps[0].State, ex.Steps[0].RunnerID)
	}
	// the old claim is stale: a late start of the first attempt is refused
	if err := e.svc.StartStepAt(ctx, claimed.ID, "r1", claimed.Fence, e.clock.now, "codex"); err == nil {
		t.Fatal("the released claim started")
	}
	e.schedule(t)
	a := e.disp.takeAssigned()
	if len(a) != 1 || a[0].Fence != claimed.Fence+1 || !strings.Contains(a[0].Prompt, interruptWords) || len(notes.notes) != 1 {
		t.Fatalf("assignment %+v", a)
	}
}

// KIN-532 + KIN-533: an interrupted step on a paused task stays held (the pause hands out nothing), and after the resume it
// continues the CLI session with the message.
func TestInterruptedStepOnAPausedTaskStaysHeld(t *testing.T) {
	t.Parallel()
	e, _, _, task, st := interruptEnv(t)
	ctx := t.Context()
	if _, err := e.svc.InterruptTask(ctx, noteOwner, task.ID, interruptWords, ""); err != nil {
		t.Fatal(err)
	}
	e.disp.take()
	if _, err := e.svc.PauseTaskAs(ctx, noteOwner, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.FailStepAt(ctx, st.ID, "r1", st.Fence, "cancelled: interrupted", e.clock.now); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	if a := e.disp.takeAssigned(); len(a) != 0 {
		t.Fatalf("a paused task was handed work: %+v", a)
	}
	if _, ex := e.state(t, task.ID); ex.Steps[0].State != domain.StepReady {
		t.Fatalf("step %s", ex.Steps[0].State)
	}
	if _, err := e.svc.ResumeTaskAs(ctx, noteOwner, task.ID); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	a := e.disp.takeAssigned()
	if len(a) != 1 || a[0].Resume != "sess-1" || !strings.Contains(a[0].Prompt, interruptWords) {
		t.Fatalf("assignment %+v", a)
	}
}

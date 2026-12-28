package app_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

// runID is the id of the run live shows to the owner.
func (f *fixture) runID(t *testing.T) string {
	t.Helper()
	l, err := f.runs.Live(t.Context(), owner, "p1", app.LiveCursors{})
	if err != nil {
		t.Fatal(err)
	}
	return l.RunID
}

func (f *fixture) auditKinds() map[string]int {
	out := map[string]int{}
	for _, e := range f.au.entries {
		out[e.Kind]++
	}
	return out
}

// notices counts the chat's messages with the code.
func (f *fixture) notices(c domain.NoticeCode) int {
	n := 0
	for _, m := range f.repo.msgs {
		if m.Notice.Code == c {
			n++
		}
	}
	return n
}

// KIN-576 AC1, AC4: a running run ends, its runner is told to stop, the chat and the audit say who did it.
func TestStopEndsARunningRun(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.say(t, "x")
	id, r := f.runID(t), f.pl.reqs[0]
	m, err := f.runs.Stop(t.Context(), owner, "p1", id)
	if err != nil {
		t.Fatal(err)
	}
	if m.Notice.Code != domain.NoticeStopped || m.Role != domain.RoleAssistant || m.Text == "" || f.notices(domain.NoticeStopped) != 1 {
		t.Fatalf("message %+v", m)
	}
	if fmt.Sprint(f.pl.cancels) != "["+r.StepID+":stopped]" {
		t.Fatalf("cancels %v", f.pl.cancels)
	}
	l, _ := f.runs.Live(t.Context(), owner, "p1", app.LiveCursors{})
	if l.RunID != id || l.State != domain.RunStopped || l.Running {
		t.Fatalf("live %+v", l)
	}
	if len(f.au.entries) != 1 {
		t.Fatalf("audit %+v", f.au.entries)
	}
	if e := f.au.entries[0]; e.Kind != app.KindRunStopped || e.ProjectID != "p1" || e.Subject != "orchestrator_run:"+id || e.Actor.ID != owner.UserID {
		t.Fatalf("audit %+v", e)
	}
	// AC3: the runner's late answer is refused by the fence: nothing is said and nothing runs.
	err = f.runs.Complete(t.Context(), r.StepID, "r1", r.Fence, `{"reply":"late","actions":[`+act("pause_task", "t1")+`]}`, "")
	if !errors.Is(err, domain.ErrStaleRun) || len(f.ex.got) != 0 || lastRole(f, domain.RoleAssistant) == "late" {
		t.Fatalf("late answer: %v, ran %v", err, f.ex.got)
	}
	if err := f.runs.Fail(t.Context(), r.StepID, "r1", r.Fence, "cancelled"); !errors.Is(err, domain.ErrStaleRun) || f.notices(domain.NoticeRunFailed) != 0 {
		t.Fatalf("the cancelled CLI's failure: %v", err)
	}
}

// KIN-576 AC1: a run that still waits for a runner ends too; there is no runner to tell and it is never placed later.
func TestStopEndsAWaitingRun(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.pl.ready = false
	f.say(t, "x")
	if _, err := f.runs.Stop(t.Context(), owner, "p1", f.runID(t)); err != nil {
		t.Fatal(err)
	}
	f.pl.ready = true
	f.runs.Tick(t.Context())
	if len(f.pl.cancels) != 0 || len(f.pl.reqs) != 0 || f.notices(domain.NoticeStopped) != 1 {
		t.Fatalf("cancels %v placed %d", f.pl.cancels, len(f.pl.reqs))
	}
}

// KIN-576 AC1: another, ended or already stopped run is refused and nothing changes.
func TestStopRefusesARunThatIsNotCurrent(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	stop := func(id string) error { _, err := f.runs.Stop(t.Context(), owner, "p1", id); return err }
	if err := stop(""); !errors.Is(err, domain.ErrRunOver) {
		t.Fatalf("no run: %v", err)
	}
	f.say(t, "x")
	first := f.runID(t)
	for _, id := range []string{"", "other"} {
		if err := stop(id); !errors.Is(err, domain.ErrRunOver) {
			t.Fatalf("%q: %v", id, err)
		}
	}
	f.answer(t, `{"reply":"a"}`)
	if err := stop(first); !errors.Is(err, domain.ErrRunOver) {
		t.Fatalf("answered run: %v", err)
	}
	f.say(t, "y")
	if err := stop(first); !errors.Is(err, domain.ErrRunOver) { // a slow tap on the old run must not end the new one
		t.Fatalf("earlier run: %v", err)
	}
	second := f.runID(t)
	if err := stop(second); err != nil {
		t.Fatal(err)
	}
	if err := stop(second); !errors.Is(err, domain.ErrRunOver) {
		t.Fatalf("stopped twice: %v", err)
	}
	if f.notices(domain.NoticeStopped) != 1 || f.auditKinds()[app.KindRunStopped] != 1 || len(f.pl.cancels) != 1 {
		t.Fatalf("%v %v", f.auditKinds(), f.pl.cancels)
	}
}

// KIN-576 AC2: nothing answers the stopped message by itself, not even a new process; the next message is answered as usual.
func TestStoppedRunIsNotRepeated(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.say(t, "alpha")
	if _, err := f.runs.Stop(t.Context(), owner, "p1", f.runID(t)); err != nil {
		t.Fatal(err)
	}
	f.runs.Tick(t.Context())
	n := int64(500)
	again := &app.Runs{Svc: f.runs.Svc, Placer: f.pl, Brief: brief{}, Actors: resolver{owner.UserID: owner}, NewFence: func() int64 { n++; return n }}
	if err := again.Recover(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(f.pl.reqs) != 1 {
		t.Fatalf("the stopped message ran again: %d runs", len(f.pl.reqs))
	}
	f.runs = again
	f.say(t, "beta")
	if len(f.pl.reqs) != 2 {
		t.Fatal("the next message is not answered")
	}
	f.answer(t, `{"reply":"b"}`)
	if got := lastRole(f, domain.RoleAssistant); got != "b" {
		t.Fatalf("reply %q", got)
	}
}

// KIN-576: a message written after the stopped run started is not lost: it is the next message, answered as usual.
func TestStopAnswersTheMessagesQueuedBehindTheRun(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.say(t, "alpha")
	first := f.runID(t)
	f.say(t, "beta")
	if _, err := f.runs.Stop(t.Context(), owner, "p1", first); err != nil {
		t.Fatal(err)
	}
	if len(f.pl.reqs) != 2 || f.runID(t) == first {
		t.Fatalf("runs %d", len(f.pl.reqs))
	}
	f.answer(t, `{"reply":"b"}`)
	if len(f.pl.reqs) != 2 {
		t.Fatal("the stopped message ran again")
	}
}

// KIN-576: when the stop cannot be stored, the run goes on: it is never ended without the chat and the audit saying so.
func TestStopThatIsNotStoredChangesNothing(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.say(t, "x")
	id := f.runID(t)
	working := f.runs.Svc.Tx
	f.runs.Svc.Tx = failingTx{working}
	if _, err := f.runs.Stop(t.Context(), owner, "p1", id); err == nil || errors.Is(err, domain.ErrRunOver) {
		t.Fatalf("err %v", err)
	}
	f.runs.Svc.Tx = working
	if len(f.pl.cancels) != 0 {
		t.Fatal("cancelled a run that goes on")
	}
	f.answer(t, `{"reply":"a"}`)
	if got := lastRole(f, domain.RoleAssistant); got != "a" {
		t.Fatalf("reply %q", got)
	}
}

type failingTx struct{ app.TxRunner }

func (failingTx) InTx(context.Context, func(context.Context) error) error {
	return errors.New("storage down")
}

// KIN-576: once tapped, the stop is carried through even if the client disconnects.
func TestStopOutlivesItsRequest(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.say(t, "x")
	id := f.runID(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.runs.Stop(ctx, owner, "p1", id); err != nil || len(f.pl.cancels) != 1 {
		t.Fatalf("%v, cancels %v", err, f.pl.cancels)
	}
}

// KIN-576 AC4: whoever may not write to the chat is told the project does not exist, and the run goes on.
func TestStopNeedsTheRightToWrite(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.say(t, "x")
	id := f.runID(t)
	if _, err := f.runs.Stop(t.Context(), member, "p1", id); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("member: %v", err)
	}
	if _, err := f.runs.Stop(t.Context(), owner, "p2", id); !errors.Is(err, domain.ErrRunOver) { // another project's run
		t.Fatalf("other project: %v", err)
	}
	if len(f.pl.cancels) != 0 || f.runID(t) != id || len(f.au.entries) != 0 {
		t.Fatal("a refused stop had an effect")
	}
}

// KIN-576: stopping while the answer's actions run is too late: the stop waits for the answer's transaction, its actions
// finish and no task is touched.
func TestStopWhileActionsRunIsRefused(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.say(t, "pause t1")
	id := f.runID(t)
	stopped := make(chan error, 1)
	f.ex.hook = func() {
		go func() { _, err := f.runs.Stop(t.Context(), owner, "p1", id); stopped <- err }()
	}
	f.answer(t, `{"reply":"ok","actions":[`+act("pause_task", "t1")+`]}`)
	if err := <-stopped; !errors.Is(err, domain.ErrRunOver) {
		t.Fatalf("stop: %v", err)
	}
	if f.statuses()[domain.StatusApplied] != 1 || f.notices(domain.NoticeStopped) != 0 || len(f.pl.cancels) != 0 {
		t.Fatalf("%v, cancels %v", f.statuses(), f.pl.cancels)
	}
}

// KIN-576 AC3: an answer and two stops at the same moment have exactly one outcome.
func TestStopRacesTheAnswer(t *testing.T) {
	t.Parallel()
	for i := range 50 {
		f := newRuns(t)
		var ids atomic.Int64
		f.runs.Svc.NewID = func() string { return fmt.Sprint("id", ids.Add(1)) } // the answer is stored outside the loop's lock
		f.say(t, "pause t1")
		id, r := f.runID(t), f.pl.reqs[0]
		var answered error
		var stopped [2]error
		var wg sync.WaitGroup
		start := make(chan struct{})
		race := func(fn func()) { wg.Go(func() { <-start; fn() }) }
		race(func() {
			answered = f.runs.Complete(t.Context(), r.StepID, "r1", r.Fence, `{"reply":"ok","actions":[`+act("pause_task", "t1")+`]}`, "")
		})
		for n := range stopped {
			race(func() { _, stopped[n] = f.runs.Stop(t.Context(), owner, "p1", id) })
		}
		close(start)
		wg.Wait()
		won := 0
		for _, err := range []error{answered, stopped[0], stopped[1]} {
			switch {
			case err == nil:
				won++
			case !errors.Is(err, domain.ErrStaleRun) && !errors.Is(err, domain.ErrRunOver):
				t.Fatal(err)
			}
		}
		replies, ran := 0, len(f.ex.got)
		for _, m := range f.repo.msgs {
			if m.Role == domain.RoleAssistant {
				replies++
			}
		}
		if won != 1 || replies != 1 || (answered == nil) != (ran == 1) || (answered == nil) == (f.notices(domain.NoticeStopped) == 1) || len(f.pl.reqs) != 1 {
			t.Fatalf("round %d: %d outcomes, %d replies, %d actions, %d runs", i, won, replies, ran, len(f.pl.reqs))
		}
	}
}

// KIN-576 AC5: live says why a run waits, as the last try to place it found, and only while it waits.
func TestLiveSaysWhyTheRunWaits(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	wait := func() domain.WaitReason {
		t.Helper()
		l, err := f.runs.Live(t.Context(), owner, "p1", app.LiveCursors{})
		if err != nil {
			t.Fatal(err)
		}
		return l.Wait
	}
	f.pl.ready, f.pl.wait = false, domain.WaitNoRunner
	f.say(t, "x")
	if w := wait(); w != domain.WaitNoRunner {
		t.Fatalf("wait %q", w)
	}
	for _, w := range []domain.WaitReason{domain.WaitRunnersBusy, domain.WaitNoAgent} {
		f.pl.wait = w
		f.runs.Tick(t.Context())
		if got := wait(); got != w {
			t.Fatalf("wait %q, want %q", got, w)
		}
	}
	f.pl.err = errors.New("storage down") // the reason is not known now
	f.runs.Tick(t.Context())
	if w := wait(); w != "" {
		t.Fatalf("wait %q after an error", w)
	}
	f.pl.err = nil
	f.runs.Tick(t.Context())
	if _, err := f.runs.Stop(t.Context(), owner, "p1", f.runID(t)); err != nil {
		t.Fatal(err)
	}
	if w := wait(); w != "" {
		t.Fatalf("a stopped run waits for %q", w)
	}
	f.pl.ready = true
	f.say(t, "y")
	if w := wait(); w != "" {
		t.Fatalf("a running run waits for %q", w)
	}
}

package app_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

// commitTx is a transaction whose commit fails while fail is set: what the messages, the actions and the placer got is
// taken back.
type commitTx struct {
	tx
	fail bool
}

func newCommitRuns(t *testing.T) (*fixture, *commitTx) {
	t.Helper()
	f := newRuns(t)
	c := &commitTx{}
	var msgs []domain.Message
	var acts []domain.ActionRecord
	var placed, cancels int
	c.begin = func() {
		msgs, acts, placed, cancels = slices.Clone(f.repo.msgs), slices.Clone(f.repo.acts), len(f.pl.reqs), len(f.pl.cancels)
	}
	c.commit = func() error {
		if c.fail {
			return errors.New("commit failed")
		}
		return nil
	}
	c.undo = func() {
		f.repo.msgs, f.repo.acts, f.pl.reqs, f.pl.cancels = msgs, acts, f.pl.reqs[:placed], f.pl.cancels[:cancels]
	}
	f.runs.Svc.Tx = c
	return f, c
}

func (f *fixture) live(t *testing.T) app.Live {
	t.Helper()
	l, err := f.runs.Live(t.Context(), owner, "p1", app.LiveCursors{})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func (f *fixture) post(t *testing.T, text string) {
	t.Helper()
	if _, err := f.runs.Svc.PostMessage(t.Context(), owner, "p1", text); err != nil {
		t.Fatal(err)
	}
}

// ticksPlaceOnce ticks three times and wants n assignments in all.
func (f *fixture) ticksPlaceOnce(t *testing.T, n int) {
	t.Helper()
	f.runs.Tick(t.Context())
	if l := f.live(t); len(f.pl.reqs) != n || l.State != domain.RunRunning {
		t.Fatalf("the next tick: placed %d, want %d, %+v", len(f.pl.reqs), n, l)
	}
	f.runs.Tick(t.Context())
	f.runs.Tick(t.Context())
	if len(f.pl.reqs) != n {
		t.Fatalf("placed again: %d", len(f.pl.reqs))
	}
}

// KIN-576: a run whose assignment was not committed is not running; the next tick places it once.
func TestFailedCommitOfAKickLeavesTheRunWaiting(t *testing.T) {
	t.Parallel()
	f, tx := newCommitRuns(t)
	f.post(t, "x")
	tx.fail = true
	if err := f.runs.Kick(t.Context(), owner, "p1"); err == nil {
		t.Fatal("the failure is not reported")
	}
	if l := f.live(t); l.State != domain.RunWaiting || l.Running || l.Wait != "" {
		t.Fatalf("live %+v", l)
	}
	tx.fail = false
	f.ticksPlaceOnce(t, 1)
}

func TestFailedCommitOfATickLeavesTheRunWaiting(t *testing.T) {
	t.Parallel()
	f, tx := newCommitRuns(t)
	f.pl.ready = false
	f.say(t, "x")
	id := f.runID(t)
	f.pl.ready, tx.fail = true, true
	f.runs.Tick(t.Context())
	if l := f.live(t); l.State != domain.RunWaiting || l.RunID != id || len(f.pl.reqs) != 0 {
		t.Fatalf("live %+v", l)
	}
	tx.fail = false
	f.ticksPlaceOnce(t, 1)
}

// KIN-576: a timeout whose notice and retry were not committed is ended again by the next tick, with both.
func TestFailedCommitOfATimeoutIsRepeated(t *testing.T) {
	t.Parallel()
	f, tx := newCommitRuns(t)
	f.say(t, "x")
	id := f.runID(t)
	f.now = f.now.Add(time.Minute + app.Grace + time.Second)
	tx.fail = true
	f.runs.Tick(t.Context())
	if l := f.live(t); l.State != domain.RunRunning || l.RunID != id || len(f.pl.reqs) != 1 {
		t.Fatalf("live %+v", l)
	}
	tx.fail = false
	f.ticksPlaceOnce(t, 2)
	if f.notices(domain.NoticeRunFailed) != 1 || len(f.pl.cancels) != 1 || f.runID(t) == id {
		t.Fatalf("notices %d cancels %v", f.notices(domain.NoticeRunFailed), f.pl.cancels)
	}
	if m := f.repo.msgs[len(f.repo.msgs)-1]; m.Notice.Params.Retrying == nil || !*m.Notice.Params.Retrying {
		t.Fatalf("the lost try counted: %+v", m.Notice)
	}
}

// ctxAccess answers as the database does: not at all under a cancelled context, and not while err is set.
type ctxAccess struct {
	access
	err error
}

func (a *ctxAccess) CanManage(ctx context.Context, p, u string) (bool, error) {
	if err := errors.Join(ctx.Err(), a.err); err != nil {
		return false, err
	}
	return a.access.CanManage(ctx, p, u)
}

// KIN-576: a phone that disconnects right after its message was stored still gets an answer; the right is still checked.
func TestKickOutlivesItsRequest(t *testing.T) {
	t.Parallel()
	f, _ := newCommitRuns(t)
	f.runs.Svc.Access = &ctxAccess{access: access{"p1/u-owner": true}}
	f.post(t, "x")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := f.runs.Kick(ctx, member, "p1"); !errors.Is(err, domain.ErrNotFound) || len(f.pl.reqs) != 0 {
		t.Fatalf("member: %v", err)
	}
	if err := f.runs.Kick(ctx, owner, "p1"); err != nil || len(f.pl.reqs) != 1 {
		t.Fatalf("%v, placed %d", err, len(f.pl.reqs))
	}
}

// KIN-576: a run that could not even be prepared (the database failed) is started by a later tick, once, and only while
// the author may still use the project.
func TestTickStartsWhatAKickCouldNot(t *testing.T) {
	t.Parallel()
	for name, allowed := range map[string]bool{"allowed": true, "revoked": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, _ := newCommitRuns(t)
			acc := &ctxAccess{access: access{"p1/u-owner": true}}
			f.runs.Svc.Access, f.runs.Actors = acc, resolver{owner.UserID: owner}
			f.post(t, "x")
			acc.err = errors.New("storage down")
			if err := f.runs.Kick(t.Context(), owner, "p1"); err == nil {
				t.Fatal("the failure is not reported")
			}
			f.runs.Tick(t.Context())
			if len(f.pl.reqs) != 0 {
				t.Fatal("started without the access check")
			}
			acc.err = nil
			if !allowed {
				acc.access = access{}
				f.runs.Tick(t.Context())
				if len(f.pl.reqs) != 0 {
					t.Fatal("started for someone without the right")
				}
				return
			}
			f.ticksPlaceOnce(t, 1)
		})
	}
}

// KIN-576: the message queued behind a stopped run is answered even when its run could not start right after the stop.
func TestTickStartsWhatAStopCouldNot(t *testing.T) {
	t.Parallel()
	f, _ := newCommitRuns(t)
	b := &failingBrief{}
	f.runs.Brief = b
	f.say(t, "alpha")
	id := f.runID(t)
	f.say(t, "beta")
	b.err = errors.New("storage down")
	if _, err := f.runs.Stop(t.Context(), owner, "p1", id); err != nil {
		t.Fatal(err)
	}
	f.runs.Tick(t.Context())
	if len(f.pl.reqs) != 1 {
		t.Fatalf("placed %d", len(f.pl.reqs))
	}
	b.err = nil
	f.ticksPlaceOnce(t, 2)
}

type failingBrief struct {
	brief
	err error
}

func (b *failingBrief) Tasks(ctx context.Context, p string) ([]domain.TaskLine, error) {
	if b.err != nil {
		return nil, b.err
	}
	return b.brief.Tasks(ctx, p)
}

// KIN-596: an answer whose commit was lost costs nothing of the hourly limit of actions that run on their own.
func TestLostAnswersDoNotUseUpTheHourlyLimit(t *testing.T) {
	t.Parallel()
	f, tx := newCommitRuns(t)
	f.say(t, "pause t1")
	r := f.pl.reqs[0]
	complete := func() error {
		return f.runs.Complete(t.Context(), r.StepID, "r1", r.Fence, `{"reply":"ok","actions":[`+act("pause_task", "t1")+`]}`, "")
	}
	tx.fail = true
	for range app.MaxAutoPerHour + 1 {
		if err := complete(); err == nil {
			t.Fatal("the failure is not reported")
		}
	}
	tx.fail = false
	if err := complete(); err != nil {
		t.Fatal(err)
	}
	if got := f.statuses(); fmt.Sprint(got) != fmt.Sprint(map[domain.Status]int{domain.StatusApplied: 1}) {
		t.Fatalf("%v", got)
	}
}

// KIN-596: a failure whose commit was lost does not count as one of the tries.
func TestLostFailuresDoNotUseUpTheRetries(t *testing.T) {
	t.Parallel()
	f, tx := newCommitRuns(t)
	f.say(t, "x")
	r := f.pl.reqs[0]
	tx.fail = true
	for range app.MaxAttempts + 1 {
		if err := f.runs.Fail(t.Context(), r.StepID, "r1", r.Fence, "boom"); err == nil {
			t.Fatal("the failure is not reported")
		}
	}
	tx.fail = false
	if err := f.runs.Fail(t.Context(), r.StepID, "r1", r.Fence, "boom"); err != nil || len(f.pl.reqs) != 2 || f.notices(domain.NoticeRunFailed) != 1 {
		t.Fatalf("%v, placed %d, notices %d", err, len(f.pl.reqs), f.notices(domain.NoticeRunFailed))
	}
}

// KIN-596: a reply at the length limit is stored with the note about dropped actions: refused, it would be sent for ever.
func TestLongestReplyWithDroppedActionsIsStored(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.say(t, "x")
	acts := strings.TrimSuffix(strings.Repeat(act("answer", "t1")+",", domain.MaxActionsPerRun+1), ",")
	f.answer(t, `{"reply":"`+strings.Repeat("a", domain.MaxReplyLen)+`","actions":[`+acts+`]}`)
	if got := lastRole(f, domain.RoleAssistant); len(got) > domain.MaxTextLen || !strings.Contains(got, "a\n\n[…]\n\n(1 more") || !strings.HasSuffix(got, "per answer.)") {
		t.Fatalf("%d bytes, ...%q", len(got), got[max(len(got)-90, 0):])
	}
}

// KIN-596: a message that arrives during the last try is answered by a run of its own, also when its Kick failed between
// the last report's work and its commit. Whatever a run took up already is not run again by the ticks.
func TestMessageDuringARunIsNeitherLostNorRunTwice(t *testing.T) {
	t.Parallel()
	fail := func(t *testing.T, f *fixture) {
		t.Helper()
		r := f.pl.reqs[len(f.pl.reqs)-1]
		if err := f.runs.Fail(t.Context(), r.StepID, "r1", r.Fence, "boom"); err != nil {
			t.Fatal(err)
		}
	}
	untilLast := func(t *testing.T, f *fixture) {
		t.Helper()
		for range app.MaxAttempts - 1 {
			fail(t, f)
		}
	}
	// lostKick has the next commit meet a message whose Kick cannot reach the database.
	lostKick := func(t *testing.T, f *fixture, tx *commitTx) {
		t.Helper()
		f.post(t, "second")
		acc, commit := &ctxAccess{access: access{"p1/u-owner": true}, err: errors.New("storage busy")}, tx.commit
		tx.commit = func() error {
			tx.commit = commit
			good := f.runs.Svc.Access
			f.runs.Svc.Access = acc
			if err := f.runs.Kick(t.Context(), owner, "p1"); err == nil {
				t.Error("the kick did not fail")
			}
			f.runs.Svc.Access = good
			return commit()
		}
	}
	for name, c := range map[string]struct {
		do   func(t *testing.T, f *fixture, tx *commitTx)
		runs int // in all, after some ticks
	}{
		"kick lost during the last failure": {func(t *testing.T, f *fixture, tx *commitTx) {
			untilLast(t, f)
			lostKick(t, f, tx)
			fail(t, f)
		}, app.MaxAttempts + 1},
		"kick during the last try": {func(t *testing.T, f *fixture, _ *commitTx) {
			untilLast(t, f)
			f.say(t, "second")
			fail(t, f)
		}, app.MaxAttempts + 1},
		"the retry took it up, then all tries fail": {func(t *testing.T, f *fixture, tx *commitTx) {
			lostKick(t, f, tx)
			untilLast(t, f)
			fail(t, f)
		}, app.MaxAttempts},
		"kick lost during the answer": {func(t *testing.T, f *fixture, tx *commitTx) {
			lostKick(t, f, tx)
			f.answer(t, `{"reply":"a"}`)
			r := f.pl.reqs[len(f.pl.reqs)-1]
			if err := f.runs.Complete(t.Context(), r.StepID, "r1", r.Fence, `{"reply":"b"}`, ""); err != nil {
				t.Fatal(err)
			}
		}, 2},
		"stop with nothing queued": {func(t *testing.T, f *fixture, _ *commitTx) {
			if _, err := f.runs.Stop(t.Context(), owner, "p1", f.runID(t)); err != nil {
				t.Fatal(err)
			}
		}, 1},
		"stop with a message queued": {func(t *testing.T, f *fixture, _ *commitTx) {
			f.say(t, "second")
			for range 2 {
				if _, err := f.runs.Stop(t.Context(), owner, "p1", f.runID(t)); err != nil {
					t.Fatal(err)
				}
			}
		}, 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f, tx := newCommitRuns(t)
			f.say(t, "first")
			c.do(t, f, tx)
			for range 3 {
				f.runs.Tick(t.Context())
			}
			if len(f.pl.reqs) != c.runs {
				t.Fatalf("%d runs, want %d", len(f.pl.reqs), c.runs)
			}
			if c.runs == app.MaxAttempts+1 {
				if !strings.Contains(f.pl.reqs[app.MaxAttempts].Prompt, "second") {
					t.Fatal("the run is not about the new message")
				}
				for range app.MaxAttempts { // it fails too, as often as any other (KIN-607): that was all
					fail(t, f)
				}
				for range 3 {
					f.runs.Tick(t.Context())
				}
				if len(f.pl.reqs) != 2*app.MaxAttempts {
					t.Fatalf("%d runs after the last failure", len(f.pl.reqs))
				}
			}
		})
	}
}

package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

// commitTx is a transaction whose commit fails while fail is set: what the messages and the placer got is taken back. A
// nested call joins the outer one, as in the database.
type commitTx struct {
	f    *fixture
	fail bool
}

type commitKey struct{}

func (c *commitTx) InTx(ctx context.Context, fn func(context.Context) error) error {
	if ctx.Value(commitKey{}) != nil {
		return fn(ctx)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	msgs, placed, cancels := len(c.f.repo.msgs), len(c.f.pl.reqs), len(c.f.pl.cancels)
	err := fn(context.WithValue(ctx, commitKey{}, true))
	if err == nil && c.fail {
		err = errors.New("commit failed")
	}
	if err != nil {
		c.f.repo.msgs, c.f.pl.reqs, c.f.pl.cancels = c.f.repo.msgs[:msgs], c.f.pl.reqs[:placed], c.f.pl.cancels[:cancels]
	}
	return err
}

func newCommitRuns(t *testing.T) (*fixture, *commitTx) {
	t.Helper()
	f := newRuns(t)
	c := &commitTx{f: f}
	f.runs.Svc.Tx = c
	return f, c
}

func (f *fixture) live(t *testing.T) app.Live {
	t.Helper()
	l, err := f.runs.Live(t.Context(), owner, "p1", 0)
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

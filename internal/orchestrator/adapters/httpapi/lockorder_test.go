package httpapi_test

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

// firstPlacer has a runner for project p1 only.
type firstPlacer struct{ req app.PlaceRequest }

func (p *firstPlacer) Place(_ context.Context, r app.PlaceRequest) (app.Placement, bool, error) {
	if r.ProjectID != "p1" {
		return app.Placement{Wait: domain.WaitNoRunner}, false, nil
	}
	p.req = r
	return app.Placement{RunnerID: "r1", Agent: "claude", Timeout: time.Hour}, true, nil
}
func (*firstPlacer) Cancel(context.Context, string, string, int64, string) error { return nil }

// KIN-576: the runner channel applies an answer inside its own transaction, which holds the database's only connection. A
// stop, a new message or a tick at that moment waits for the connection; it must not hold the runs' lock meanwhile, or
// both wait for each other and the whole server stands still.
func TestAnswerInATransactionDoesNotDeadlockWithTheLoop(t *testing.T) {
	t.Parallel()
	owner := auth.Principal{UserID: "owner"}
	for name, op := range map[string]struct {
		do   func(ctx context.Context, r *app.Runs, runID string) error
		want error
	}{
		"stop": {func(ctx context.Context, r *app.Runs, id string) error {
			_, err := r.Stop(ctx, owner, "p1", id)
			return err
		}, domain.ErrRunOver},
		"kick": {func(ctx context.Context, r *app.Runs, _ string) error { return r.Kick(ctx, owner, "p3") }, nil},
		"tick": {func(ctx context.Context, r *app.Runs, _ string) error { r.Tick(ctx); return nil }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := dbtest.Open(t)
			var clock, ids atomic.Int64
			svc := &app.Service{Repo: sqlite.New(d), Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Tx: db.Transactor{DB: d},
				Access: access{}, Tasks: noTasks{}, Now: func() time.Time { return time.Unix(1_800_000_000+clock.Load(), 0) },
				NewID: func() string { return fmt.Sprint("id", ids.Add(1)) }}
			pl := &firstPlacer{}
			runs := &app.Runs{Svc: svc, Placer: pl, Brief: oneBrief{}}
			for _, p := range []string{"p1", "p2", "p3"} {
				if _, err := d.ExecContext(t.Context(), "INSERT INTO projects(id, slug, name, created_at) VALUES (?,?,?,'x')", p, p, p); err != nil {
					t.Fatal(err)
				}
				if _, err := svc.PostMessage(t.Context(), owner, p, "hi"); err != nil {
					t.Fatal(err)
				}
			}
			for _, p := range []string{"p1", "p2"} { // p1 runs, p2 waits, p3 has a message only
				if err := runs.Kick(t.Context(), owner, p); err != nil {
					t.Fatal(err)
				}
			}
			live, err := runs.Live(t.Context(), owner, "p1", app.LiveCursors{})
			if err != nil || live.State != domain.RunRunning {
				t.Fatalf("%+v %v", live, err)
			}
			clock.Add(int64((app.WaitLimit + time.Second).Seconds())) // the tick has p2's failure to post

			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			other := make(chan error, 1)
			err = db.Transactor{DB: d}.InTx(ctx, func(ctx context.Context) error {
				before := d.Stats().WaitCount
				go func() { other <- op.do(t.Context(), runs, live.RunID) }()
				for d.Stats().WaitCount == before { // until it waits for the connection this transaction holds
					select {
					case <-ctx.Done():
						return errors.New("the other call never needed the database")
					case <-time.After(time.Millisecond):
					}
				}
				done := make(chan error, 1)
				go func() { done <- runs.Complete(ctx, pl.req.StepID, "r1", pl.req.Fence, `{"reply":"a"}`, "") }()
				select {
				case err := <-done:
					return err
				case <-time.After(5 * time.Second):
					return errors.New("deadlock: the answer waits for the lock of a call that waits for the database")
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := <-other; !errors.Is(err, op.want) {
				t.Fatalf("%v, want %v", err, op.want)
			}
		})
	}
}

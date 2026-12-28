package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	orchdb "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runnersdomain "github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// lostCommit is the channel's transaction; while fail is set its COMMIT fails: the context ends right before it.
type lostCommit struct {
	db.Transactor
	fail   bool
	before func() // called at the end of the transaction, before the commit
}

type lostCommitKey struct{}

func (l *lostCommit) InTx(ctx context.Context, fn func(context.Context) error) error {
	if ctx.Value(lostCommitKey{}) != nil {
		return l.Transactor.InTx(ctx, fn) // nested: it has no commit of its own
	}
	ctx, cancel := context.WithCancel(context.WithValue(ctx, lostCommitKey{}, true))
	defer cancel()
	return l.Transactor.InTx(ctx, func(ctx context.Context) error {
		if err := fn(ctx); err != nil {
			return err
		}
		if l.before != nil {
			l.before()
		}
		if l.fail {
			cancel()
		}
		return nil
	})
}

// commitPlacer writes the assignment to the runner's command log, as the workflow does.
type commitPlacer struct{ ch *runnersapp.Channel }

func (p commitPlacer) Place(ctx context.Context, r orchapp.PlaceRequest) (orchapp.Placement, bool, error) {
	err := p.ch.Send(ctx, "r1", protocol.AssignCommandID(r.StepID, r.Fence), protocol.CommandAssign, protocol.Assign{Step: r.StepID, Fence: r.Fence})
	return orchapp.Placement{RunnerID: "r1", Agent: "claude", Timeout: time.Hour}, err == nil, err
}

func (p commitPlacer) Cancel(ctx context.Context, runnerID, step string, fence int64, reason string) error {
	return p.ch.Send(ctx, runnerID, protocol.CancelCommandID(step, fence), protocol.CommandCancel, protocol.Cancel{Step: step, Fence: fence, Reason: reason})
}

type commitBrief struct{}

func (commitBrief) Tasks(context.Context, string) ([]orchdomain.TaskLine, error) { return nil, nil }

// commitExecutor writes its effect on the transaction in ctx, as the workflow's commands do.
type commitExecutor struct{ d *sql.DB }

func (e commitExecutor) Execute(ctx context.Context, id, _ string, _ auth.Principal, _ orchdomain.Action) (orchdomain.Outcome, error) {
	_, err := db.Conn(ctx, e.d).ExecContext(ctx, "INSERT INTO effects(id) VALUES (?)", id)
	return orchdomain.Outcome{}, err
}

type commitFixture struct {
	d    *sql.DB
	tx   *lostCommit
	ch   *runnersapp.Channel
	runs *orchapp.Runs
}

// newCommitFixture has a running orchestrator run of project p1 on runner r1, behind the real channel and database.
func newCommitFixture(t *testing.T) *commitFixture {
	t.Helper()
	f := &commitFixture{d: dbtest.Open(t)}
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', 'x')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x')",
		"CREATE TABLE effects(id TEXT PRIMARY KEY)",
	} {
		if _, err := f.d.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	repo := runnersdb.New(f.d)
	tok, _, err := runnersdomain.NewEnrollmentToken(rand.Reader, "t1", "u1", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateToken(t.Context(), tok); err != nil {
		t.Fatal(err)
	}
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := runnersdomain.ParsePublicKey(base64.StdEncoding.EncodeToString(pub))
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateRunner(t.Context(), runnersdomain.Enroll("r1", tok, key,
		runnersdomain.Metadata{Hostname: "h", OS: "linux", Arch: "amd64"}, time.Now())); err != nil {
		t.Fatal(err)
	}
	f.tx = &lostCommit{Transactor: db.Transactor{DB: f.d}}
	f.ch = &runnersapp.Channel{Repo: repo, Tx: f.tx, Now: time.Now, NewID: rand.Text, Logger: slog.New(slog.DiscardHandler)}
	// Commands go through a channel with sound transactions: only the report's own commit is lost.
	sender := &runnersapp.Channel{Repo: repo, Tx: db.Transactor{DB: f.d}, Now: time.Now, NewID: rand.Text, Logger: f.ch.Logger}
	svc := &orchapp.Service{Repo: orchdb.New(f.d), Audit: &auditapp.Service{Repo: auditdb.New(f.d), Now: time.Now}, Tx: db.Transactor{DB: f.d},
		Access: orchAllow{}, Tasks: orchestratorTasks{f.d}, Executor: commitExecutor{f.d}, Now: time.Now, NewID: rand.Text}
	f.runs = &orchapp.Runs{Svc: svc, Placer: commitPlacer{sender}, Brief: commitBrief{}}
	f.ch.Executions = orchestratorExecutions{runs: f.runs}
	f.ch.Scope = orchestratorScope{runs: f.runs}
	if _, err := svc.PostMessage(t.Context(), asOwner, "p1", "create a task: tidy up"); err != nil {
		t.Fatal(err)
	}
	if err := f.runs.Kick(t.Context(), asOwner, "p1"); err != nil {
		t.Fatal(err)
	}
	return f
}

// assigned is the last committed assignment.
func (f *commitFixture) assigned(t *testing.T) (a protocol.Assign) {
	t.Helper()
	var body string
	if err := f.d.QueryRowContext(t.Context(), "SELECT body FROM runner_commands WHERE kind = ? ORDER BY seq DESC LIMIT 1",
		protocol.CommandAssign).Scan(&body); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(body), &a); err != nil {
		t.Fatal(err)
	}
	return a
}

func (f *commitFixture) count(t *testing.T, query string, args ...any) (n int) {
	t.Helper()
	if err := f.d.QueryRowContext(t.Context(), "SELECT count(*) FROM "+query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f *commitFixture) live(t *testing.T) orchapp.Live {
	t.Helper()
	l, err := f.runs.Live(t.Context(), asOwner, "p1", orchapp.LiveCursors{})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// report sends the runner's event about a as the runner does: the same event again until it is acknowledged.
func (f *commitFixture) report(t *testing.T, a protocol.Assign, kind string, body any) (acked bool) {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	p, err := json.Marshal(protocol.Event{Epoch: "e1", Seq: 1, Step: a.Step, Fence: a.Fence, AttemptSeq: 1, Kind: kind, At: time.Now().UnixMilli(), Body: b})
	if err != nil {
		t.Fatal(err)
	}
	s := runnersapp.Session{ID: "s1", RunnerID: "r1", Send: func(context.Context, string, any) error { acked = true; return nil }}
	if err := f.ch.Handle(t.Context(), s, protocol.Envelope{Type: protocol.TypeEvent, Payload: p}); err != nil {
		t.Fatal(err)
	}
	return acked
}

// KIN-596: a report whose commit fails changes nothing, in the database and in memory; sent again, it is applied once.
func TestOrchestratorReportSurvivesALostCommit(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		kind                          string
		body                          any
		state                         orchdomain.RunState
		text                          string
		assigns, effects, actionCount int
	}{
		"failed": {protocol.EventFailed, protocol.Failure{Reason: "out of memory"}, orchdomain.RunRunning,
			"The orchestrator could not answer: out of memory. Trying again.", 2, 0, 0},
		"changed files": {protocol.EventWorkspaceChanges, protocol.WorkspaceChanges{FilesTotal: 1}, orchdomain.RunRunning,
			"The orchestrator could not answer: the run changed files, which it may not. Trying again.", 2, 0, 0},
		"answered": {protocol.EventCompleted, protocol.Completed{Agent: &protocol.AgentReport{Result: `{"reply":"On it.","actions":[{"type":"create_task","title":"tidy up"}]}`}},
			orchdomain.RunAnswered, "On it.", 1, 1, 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newCommitFixture(t)
			a, before := f.assigned(t), f.live(t)
			f.tx.fail = true
			for range 2 {
				if f.report(t, a, c.kind, c.body) {
					t.Fatal("acknowledged what was not committed")
				}
				if l := f.live(t); l.RunID != before.RunID || l.State != orchdomain.RunRunning {
					t.Fatalf("memory left the database: %+v, was %+v", l, before)
				}
			}
			if n := f.count(t, "orchestrator_messages WHERE role = 'assistant'"); n != 0 {
				t.Fatalf("%d messages", n)
			}
			f.tx.fail = false
			for range 2 { // the second time its ACK was lost
				if !f.report(t, a, c.kind, c.body) {
					t.Fatal("not acknowledged")
				}
			}
			if l := f.live(t); l.State != c.state || (l.RunID != before.RunID) != (c.assigns == 2) {
				t.Fatalf("live %+v", l)
			}
			for what, n := range map[string][2]int{
				"messages": {f.count(t, "orchestrator_messages WHERE role = 'assistant'"), 1},
				"texts":    {f.count(t, "orchestrator_messages WHERE role = 'assistant' AND text = ?", c.text), 1},
				"assigns":  {f.count(t, "runner_commands WHERE kind = ?", protocol.CommandAssign), c.assigns},
				"actions":  {f.count(t, "orchestrator_actions WHERE status = 'applied'"), c.actionCount},
				"effects":  {f.count(t, "effects"), c.effects},
			} {
				if n[0] != n[1] {
					t.Errorf("%s: %d, want %d", what, n[0], n[1])
				}
			}
			if c.assigns == 2 { // the retry is live: memory and the command log name the same run
				if id, ok := orchdomain.RunIDOf(f.assigned(t).Step); !ok || id != f.live(t).RunID {
					t.Fatalf("the runner got %q, memory holds %q", id, f.live(t).RunID)
				}
			}
		})
	}
}

// KIN-596: a stop that waits for the connection while a report commits or fails to sees what the database holds, never the
// state in between: the run goes on after a lost commit and can be stopped; after a good one it is over.
func TestStopBehindAReportSeesTheCommittedRun(t *testing.T) {
	t.Parallel()
	for name, lost := range map[string]bool{"lost": true, "committed": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for range 5 {
				f := newCommitFixture(t)
				a, id := f.assigned(t), f.live(t).RunID
				stopped := make(chan error, 1)
				f.tx.fail = lost
				f.tx.before = func() {
					n := f.d.Stats().WaitCount
					go func() { _, err := f.runs.Stop(t.Context(), asOwner, "p1", id); stopped <- err }()
					for f.d.Stats().WaitCount == n { // until it waits for the connection this transaction holds
						if t.Context().Err() != nil {
							return
						}
						time.Sleep(time.Millisecond)
					}
				}
				f.report(t, a, protocol.EventFailed, protocol.Failure{Reason: "x"})
				err := <-stopped
				if lost && err != nil || !lost && !errors.Is(err, orchdomain.ErrRunOver) {
					t.Fatalf("stop: %v", err)
				}
			}
		})
	}
}

package sqlite_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	auditdomain "github.com/tr1gl1de/kindevai/internal/audit/domain"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/requestkey"
)

type allow struct{}

func (allow) CanManage(context.Context, string, string) (bool, error) { return true, nil }

type noTasks struct{}

func (noTasks) ProjectOf(context.Context, string) (string, error) { return "", domain.ErrNotFound }
func (noTasks) InProject(context.Context, string, []string, []string) ([]domain.TaskRef, error) {
	return nil, nil
}

// service builds a fresh Service (a "new session" of the process) on the same database.
func service(d *sql.DB, prefix string) *app.Service {
	n := 0
	return &app.Service{
		Repo:   sqlite.New(d),
		Audit:  &auditapp.Service{Repo: auditdb.New(d), Now: time.Now},
		Tx:     db.Transactor{DB: d},
		Access: allow{}, Tasks: noTasks{},
		Now:   time.Now,
		NewID: func() string { n++; return fmt.Sprintf("%s%d", prefix, n) },
	}
}

func TestChatAndActionsSurviveANewService(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(ctx, "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x'), ('p2','b','B','x')"); err != nil {
		t.Fatal(err)
	}
	p := auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	first := service(d, "a")
	if _, err := first.PostMessage(ctx, p, "p1", "plan the release"); err != nil {
		t.Fatal(err)
	}
	if _, err := first.PostMessage(ctx, p, "p2", "other project"); err != nil {
		t.Fatal(err)
	}
	rec, err := first.Submit(ctx, p, "p1", "", []byte(`{"type":"create_task","title":"Ship it"}`))
	if err != nil || rec.Status != domain.StatusAccepted {
		t.Fatalf("%+v %v", rec, err)
	}
	if rec, err = first.Submit(ctx, p, "p1", "", []byte(`{"type":"cancel_task","taskId":"x"}`)); err != nil || rec.Status != domain.StatusRejected {
		t.Fatalf("%+v %v", rec, err)
	}

	second := service(d, "b") // a restarted process, another browser: the chat is the project's
	msgs, _, err := second.Messages(ctx, p, "p1", 0, 10)
	if err != nil || len(msgs) != 1 || msgs[0].Text != "plan the release" || msgs[0].AuthorID != "u1" {
		t.Fatalf("messages %+v %v", msgs, err)
	}
	acts, _, err := second.Actions(ctx, p, "p1", 0, 1)
	if err != nil || len(acts) != 1 || acts[0].Status != domain.StatusRejected {
		t.Fatalf("actions %+v %v", acts, err)
	}
	if _, err := second.PostMessage(ctx, p, "p1", "again"); err != nil {
		t.Fatal(err)
	}
	var sessions int
	if err := d.QueryRowContext(ctx, "SELECT count(*) FROM orchestrator_sessions WHERE project_id = 'p1'").Scan(&sessions); err != nil || sessions != 1 {
		t.Fatalf("sessions %d %v", sessions, err)
	}

	events, err := auditdb.New(d).Query(ctx, auditdomain.Filter{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	var n int
	for _, e := range events {
		if string(e.Kind) == app.KindActionAccepted || string(e.Kind) == app.KindActionRejected {
			n++
			if e.Details["payload_hash"] == "" || e.ProjectID != "p1" || e.Actor.ID != "u1" {
				t.Fatalf("event %+v", e)
			}
		}
	}
	if n != 2 {
		t.Fatalf("audit entries %d", n)
	}
}

// KIN-539: what no reply answered survives a restart; a held action is claimed by exactly one decision.
func TestAnsweredPositionAndHeldActionClaims(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(ctx, "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x'), ('p2','b','B','x')"); err != nil {
		t.Fatal(err)
	}
	p := auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	svc := service(d, "a")
	for _, pid := range []string{"p1", "p2"} {
		if _, err := svc.PostMessage(ctx, p, pid, "hello"); err != nil {
			t.Fatal(err)
		}
	}
	repo := sqlite.New(d)
	got, err := repo.ProjectsWithUnanswered(ctx)
	if err != nil || len(got) != 2 {
		t.Fatalf("%v %v", got, err)
	}
	msgs, _ := repo.Messages(ctx, "p1", 0, 10)
	if _, err := svc.AddAssistantMessage(ctx, "p1", "hi", msgs[0].Seq); err != nil {
		t.Fatal(err)
	}
	if n, err := repo.AnsweredUpTo(ctx, "p1"); err != nil || n != msgs[0].Seq {
		t.Fatalf("answered %d %v", n, err)
	}
	if got, _ = repo.ProjectsWithUnanswered(ctx); len(got) != 1 || got[0] != "p2" {
		t.Fatalf("unanswered %v", got)
	}
	// A failure notice answers nothing.
	if _, err := svc.AddAssistantMessage(ctx, "p2", "could not", 0); err != nil {
		t.Fatal(err)
	}
	if got, _ = repo.ProjectsWithUnanswered(ctx); len(got) != 1 || got[0] != "p2" {
		t.Fatalf("a failure notice answered the messages: %v", got)
	}

	rec, err := svc.SubmitWith(ctx, p, "p1", "", []byte(`{"type":"create_task","title":"x"}`), func(*domain.Action) (app.Verdict, string) { return app.VerdictHold, "" })
	if err != nil || rec.Status != domain.StatusPending {
		t.Fatalf("%+v %v", rec, err)
	}
	if ok, err := repo.ClaimAction(ctx, rec.ID, domain.StatusPending, domain.StatusDismissed); err != nil || !ok {
		t.Fatalf("first claim %v %v", ok, err)
	}
	if ok, _ := repo.ClaimAction(ctx, rec.ID, domain.StatusPending, domain.StatusAccepted); ok {
		t.Fatal("two decisions on one held action")
	}
	if a, err := repo.Action(ctx, rec.ID); err != nil || a.Status != domain.StatusDismissed || a.Payload == "" {
		t.Fatalf("%+v %v", a, err)
	}
	if _, err := repo.Action(ctx, "nope"); err == nil {
		t.Fatal("unknown action")
	}
}

// KIN-592: who confirmed is stored with the claim, accepted rows are listed oldest first, and the first outcome stands.
func TestConfirmedByAcceptedListAndFirstOutcome(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(ctx, "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x'), ('p2','b','B','x')"); err != nil {
		t.Fatal(err)
	}
	p := auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	svc, repo := service(d, "a"), sqlite.New(d)
	create := []byte(`{"type":"create_task","title":"x"}`)
	held, err := svc.SubmitWith(ctx, p, "p1", "", create, func(*domain.Action) (app.Verdict, string) { return app.VerdictHold, "" })
	if err != nil {
		t.Fatal(err)
	}
	other, err := svc.Submit(ctx, p, "p2", "", create)
	if err != nil {
		t.Fatal(err)
	}
	if list, err := repo.AcceptedActions(ctx, 0, 10); err != nil || len(list) != 1 || list[0].ID != other.ID {
		t.Fatalf("%+v %v", list, err)
	}
	at := time.Date(2026, 12, 22, 10, 0, 0, 5, time.UTC)
	for i, want := range []bool{true, false} {
		if ok, err := repo.ConfirmAction(ctx, held.ID, fmt.Sprintf("c%d", i), at); err != nil || ok != want {
			t.Fatalf("confirm %d: %v %v", i, ok, err)
		}
	}
	list, err := repo.AcceptedActions(ctx, 0, 10)
	if err != nil || len(list) != 2 || list[0].ID != held.ID || list[0].ConfirmedBy != "c0" || !list[0].ConfirmedAt.Equal(at) || list[1].ConfirmedBy != "" {
		t.Fatalf("%+v %v", list, err)
	}
	if who, known := list[0].Authority(); who != "c0" || !known {
		t.Fatalf("authority %q %v", who, known)
	}
	if next, err := repo.AcceptedActions(ctx, list[0].Seq, 10); err != nil || len(next) != 1 || next[0].ID != other.ID {
		t.Fatalf("%+v %v", next, err)
	}
	if err := repo.SetActionOutcome(ctx, held.ID, domain.StatusFailed, domain.ReasonInterrupted, domain.Outcome{}); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetActionOutcome(ctx, held.ID, domain.StatusApplied, "", domain.Outcome{}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second outcome: %v", err)
	}
	if err := repo.SetActionOutcome(ctx, "nope", domain.StatusApplied, "", domain.Outcome{}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	if a, err := repo.Action(ctx, held.ID); err != nil || a.Status != domain.StatusFailed || a.Reason != domain.ReasonInterrupted {
		t.Fatalf("%+v %v", a, err)
	}
}

type brokenAudit struct{}

func (brokenAudit) Record(context.Context, auditapp.Entry) error { return errors.New("audit down") }

type noExec struct{ t *testing.T }

func (e noExec) Execute(context.Context, string, string, auth.Principal, domain.Action) (domain.Outcome, error) {
	e.t.Error("executed without an audited confirmation")
	return domain.Outcome{}, nil
}

// KIN-592: a confirmation and its audit entry are one: without the entry the action still waits.
func TestConfirmationIsStoredWithItsAudit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(ctx, "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x')"); err != nil {
		t.Fatal(err)
	}
	p := auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	svc := service(d, "a")
	held, err := svc.SubmitWith(ctx, p, "p1", "", []byte(`{"type":"create_task","title":"x"}`), func(*domain.Action) (app.Verdict, string) { return app.VerdictHold, "" })
	if err != nil {
		t.Fatal(err)
	}
	svc.Audit, svc.Executor = brokenAudit{}, noExec{t}
	if _, err := svc.Confirm(ctx, p, "p1", held.ID, app.Seen{PayloadHash: held.PayloadHash}); err == nil {
		t.Fatal("the failure is not reported")
	}
	if a, err := sqlite.New(d).Action(ctx, held.ID); err != nil || a.Status != domain.StatusPending || a.ConfirmedBy != "" {
		t.Fatalf("%+v %v", a, err)
	}
}

// KIN-580: a request key stands for one message of one project and author for requestkey.Window, also when two tries race.
func TestMessageRequestKey(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(ctx, "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x'), ('p2','b','B','x')"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	svc := service(d, "a")
	svc.Now = func() time.Time { return now }
	var mu sync.Mutex
	n := 0
	svc.NewID = func() string { mu.Lock(); defer mu.Unlock(); n++; return fmt.Sprint("id", n) }
	owner := auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	other := auth.Principal{UserID: "u2", Login: "bob", Owner: true}
	const key = "abcdef0123456789"
	post := func(p auth.Principal, project string) (string, bool) {
		m, replayed, err := svc.PostMessageKeyed(ctx, p, project, "hello", key)
		if err != nil {
			t.Error(err)
		}
		return m.ID, replayed
	}
	ids := make(chan string, 8)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			id, _ := post(owner, "p1")
			ids <- id
		})
	}
	wg.Wait()
	first := <-ids
	for range 7 {
		if id := <-ids; id != first {
			t.Fatalf("two messages: %s %s", first, id)
		}
	}
	if id, replayed := post(other, "p1"); replayed || id == first {
		t.Fatalf("another author got the first: %s", id)
	}
	if id, replayed := post(owner, "p2"); replayed || id == first {
		t.Fatalf("another project got the first: %s", id)
	}
	now = now.Add(requestkey.Window)
	if id, replayed := post(owner, "p1"); replayed || id == first {
		t.Fatalf("an expired key stood: %s", id)
	}
	if id, replayed := post(owner, "p1"); !replayed || id == first {
		t.Fatalf("the new message does not hold the key: %s %v", id, replayed)
	}
}

// KIN-702: where a message came from is stored and read back on every way to it; the chat is followed from a position.
func TestMessageOriginAndFollowing(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(ctx, "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x'), ('p2','b','B','x')"); err != nil {
		t.Fatal(err)
	}
	svc := service(d, "a")
	n := 0
	svc.NewID = func() string { n++; return fmt.Sprint("id", n) }
	owner := auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	first, err := svc.PostMessage(ctx, owner, "p1", "typed")
	if err != nil {
		t.Fatal(err)
	}
	const key = "abcdef0123456789"
	asked, _, err := svc.PostFromMCP(ctx, owner, "p1", "asked", key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PostMessage(ctx, owner, "p2", "elsewhere"); err != nil {
		t.Fatal(err)
	}
	if again, replayed, err := svc.PostFromMCP(ctx, owner, "p1", "asked", key); err != nil || !replayed || again.ID != asked.ID || again.Origin != domain.OriginMCP {
		t.Fatalf("%+v %v %v", again, replayed, err)
	}
	last, err := svc.AddAssistantMessage(ctx, "p1", "answer", asked.Seq)
	if err != nil {
		t.Fatal(err)
	}
	list, more, err := svc.MessagesAfter(ctx, owner, "p1", first.Seq, 1)
	if err != nil || !more || len(list) != 1 || list[0].ID != asked.ID || list[0].Origin != domain.OriginMCP {
		t.Fatalf("%+v %v %v", list, more, err)
	}
	list, more, err = svc.MessagesAfter(ctx, owner, "p1", asked.Seq, 1)
	if err != nil || more || len(list) != 1 || list[0].ID != last.ID {
		t.Fatalf("%+v %v %v", list, more, err)
	}
	list, more, err = svc.MessagesAfter(ctx, owner, "p1", 0, 2)
	if err != nil || !more || len(list) != 2 || list[0].ID != asked.ID || list[1].ID != last.ID {
		t.Fatalf("the newest: %+v %v %v", list, more, err)
	}
}

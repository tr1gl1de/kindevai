package sqlite_test

import (
	"context"
	"database/sql"
	"fmt"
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

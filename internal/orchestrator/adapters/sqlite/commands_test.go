package sqlite_test

import (
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

// A command is stored with its name and its reply; sent again under its request key it does nothing more, and it is
// never among the messages a run has to answer.
func TestCommandIsStoredOnceWithItsReply(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(ctx, "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x'), ('p2','b','B','x')"); err != nil {
		t.Fatal(err)
	}
	svc := service(d, "a")
	p := auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	const key = "abcdef0123456789"
	first, replayed, err := svc.PostMessageKeyed(ctx, p, "p1", "/new Fix the login", key)
	if err != nil || replayed || first.Command != "new" {
		t.Fatalf("%+v %v %v", first, replayed, err)
	}
	again, replayed, err := svc.PostMessageKeyed(ctx, p, "p1", "/new Fix the login", key)
	if err != nil || !replayed || again.ID != first.ID || again.Command != "new" {
		t.Fatalf("the repeat: %+v %v %v", again, replayed, err)
	}
	msgs, _, err := svc.Messages(ctx, p, "p1", 0, 10)
	if err != nil || len(msgs) != 2 {
		t.Fatalf("messages %+v %v", msgs, err)
	}
	if reply, typed := msgs[0], msgs[1]; typed.Command != "new" || typed.Text != "/new Fix the login" || reply.Role != domain.RoleSystem ||
		reply.Command != "" || reply.Notice.Code != domain.NoticeCommandHeld || reply.Notice.Params.Command != "new" {
		t.Fatalf("%+v / %+v", typed, reply)
	}
	acts, _, err := svc.Actions(ctx, p, "p1", 0, 10)
	if err != nil || len(acts) != 1 || acts[0].Status != domain.StatusPending || acts[0].MessageID != first.ID {
		t.Fatalf("the command ran twice, or not at all: %+v %v", acts, err)
	}
	if _, err := svc.PostMessage(ctx, p, "p1", "/tasks"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PostMessage(ctx, p, "p2", "an ordinary question"); err != nil {
		t.Fatal(err)
	}
	open, err := svc.Repo.ProjectsWithUnanswered(ctx)
	if err != nil || !slices.Equal(open, []string{"p2"}) {
		t.Fatalf("chats that wait for a run: %v %v", open, err)
	}
	list, _, err := svc.Messages(ctx, p, "p1", 0, 1)
	if err != nil || len(list) != 1 || list[0].Notice.Code != domain.NoticeCommandTasks {
		t.Fatalf("the list's reply: %+v %v", list, err)
	}
}

// The message and what answers it are one transaction: when the reply cannot be stored, the command is not in the chat
// either, so a retry runs it.
func TestCommandAndItsReplyAreStoredTogether(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(ctx, "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x')"); err != nil {
		t.Fatal(err)
	}
	svc := service(d, "a")
	p := auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	svc.Audit = brokenAudit{}
	if _, _, err := svc.PostMessageKeyed(ctx, p, "p1", "/new Fix the login", "abcdef0123456789"); err == nil {
		t.Fatal("the command was taken though its action could not be audited")
	}
	var n int
	if err := d.QueryRowContext(ctx, "SELECT (SELECT COUNT(*) FROM orchestrator_messages) + (SELECT COUNT(*) FROM orchestrator_actions)").Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d rows were left behind, %v", n, err)
	}
}

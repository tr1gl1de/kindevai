package sqlite_test

import (
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-421: an answer keeps whether its CLI started a fresh session (the one to resume was gone).
func TestChatAnswerFreshSessionStored(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	task, err := service(d, fixed).CreateTask(ctx, "p1", "Login", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	repo := sqlite.New(d)
	q := domain.ChatMessage{ID: "m1", TaskID: task.ID, Role: domain.RoleUser, Author: "u1", Text: "Why?", TurnID: "c1", CreatedAt: t0}
	turn := domain.NewChatTurn("c1", q, "u1", 1, t0)
	if err := repo.CreateChatMessage(ctx, q); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateChatTurn(ctx, &turn); err != nil {
		t.Fatal(err)
	}
	fresh := domain.NewChatAnswer("a1", turn, "claude", "opus", "Anew.", domain.AgentUsage{}, time.Second, t0.Add(time.Minute))
	fresh.FreshSession = true
	if err := repo.CreateChatMessage(ctx, fresh); err != nil {
		t.Fatal(err)
	}
	got, err := repo.ChatMessage(ctx, "a1")
	if err != nil || !got.FreshSession {
		t.Fatalf("fresh answer %+v %v", got, err)
	}
	if got, err := repo.ChatMessage(ctx, "m1"); err != nil || got.FreshSession {
		t.Fatalf("question %+v %v", got, err)
	}
}

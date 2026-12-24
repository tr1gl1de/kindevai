package sqlite_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-417: questions, answers and turns round-trip; a request key and an active turn are unique; a FAILED turn's next
// send becomes the question's current turn.
func TestTaskChatRoundTrip(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	task, err := service(d, fixed).CreateTask(ctx, "p1", "Login", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	repo := sqlite.New(d)
	q := domain.ChatMessage{ID: "m1", TaskID: task.ID, Role: domain.RoleUser, Author: "u1", Text: "Why?", RequestKey: "key-00001",
		TurnID: "c1", CreatedAt: t0}
	turn := domain.NewChatTurn("c1", q, "u1", 1, t0)
	if err := repo.CreateChatMessage(ctx, q); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateChatTurn(ctx, &turn); err != nil || turn.Version != 1 {
		t.Fatalf("turn %+v %v", turn, err)
	}
	dup := q
	dup.ID = "m2"
	if err := repo.CreateChatMessage(ctx, dup); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("same request key twice: %v", err)
	}
	got, err := repo.ChatQuestionByRequestKey(ctx, task.ID, "u1", "key-00001")
	if err != nil || got.ID != "m1" || got.TurnID != "c1" || got.Text != "Why?" || !got.CreatedAt.Equal(t0) {
		t.Fatalf("by key %+v %v", got, err)
	}
	if _, err := repo.ChatQuestionByRequestKey(ctx, task.ID, "u2", "key-00001"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another author's key: %v", err)
	}

	q2 := domain.ChatMessage{ID: "m3", TaskID: task.ID, Role: domain.RoleUser, Author: "u2", Text: "How?", TurnID: "c2", CreatedAt: t0.Add(time.Second)}
	second := domain.NewChatTurn("c2", q2, "u2", 1, t0.Add(time.Second))
	if err := repo.CreateChatMessage(ctx, q2); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateChatTurn(ctx, &second); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a second active turn of the task: %v", err)
	}
	active, err := repo.ActiveChatTurn(ctx, task.ID)
	if err != nil || active.ID != "c1" || active.State != domain.ChatQueued {
		t.Fatalf("active %+v %v", active, err)
	}

	if err := active.Start("r1", "claude", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveChatTurn(ctx, &active); err != nil || active.Version != 2 {
		t.Fatalf("save %+v %v", active, err)
	}
	stale := turn
	if err := repo.SaveChatTurn(ctx, &stale); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a stale version: %v", err)
	}
	if err := active.Fail("timeout", t0.Add(6*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveChatTurn(ctx, &active); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ActiveChatTurn(ctx, task.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("no active turn after the failure: %v", err)
	}
	next, err := active.Retry("c3", "u1", t0.Add(7*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateChatTurn(ctx, &next); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetChatQuestionTurn(ctx, "m1", "c3"); err != nil {
		t.Fatal(err)
	}
	loaded, err := repo.ChatTurn(ctx, "c1")
	if err != nil || loaded.State != domain.ChatFailed || loaded.Reason != "timeout" || loaded.RunnerID != "r1" || loaded.Fence != 1 ||
		loaded.StartedAt == nil || loaded.EndedAt == nil || loaded.Number != 1 || loaded.CreatedBy != "u1" {
		t.Fatalf("loaded %+v %v", loaded, err)
	}
	turns, err := repo.ChatTurnsOf(ctx, []string{"c1", "c3", "nope"})
	if err != nil || len(turns) != 2 || turns["c3"].Number != 2 || turns["c3"].State != domain.ChatQueued {
		t.Fatalf("turns %+v %v", turns, err)
	}
	times, err := repo.ChatTurnTimes(ctx, "u1", t0)
	if err != nil || len(times) != 2 {
		t.Fatalf("u1's sends %v %v", times, err)
	}

	a := domain.NewChatAnswer("a1", next, "claude", "opus", "Because.", domain.AgentUsage{InputTokens: 10, OutputTokens: 2}, 3*time.Second,
		t0.Add(8*time.Minute))
	if err := repo.CreateChatMessage(ctx, a); err != nil {
		t.Fatal(err)
	}
	again := a
	again.ID = "a2"
	if err := repo.CreateChatMessage(ctx, again); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("one answer per turn: %v", err)
	}
	msgs, err := repo.ChatMessages(ctx, task.ID, "", 2)
	if err != nil || len(msgs) != 2 || msgs[0].ID != "m3" || msgs[1].ID != "a1" || msgs[1].ReplyTo != "m1" ||
		msgs[1].Usage.InputTokens != 10 || msgs[1].Work != 3*time.Second || msgs[1].Agent != "claude" {
		t.Fatalf("messages %+v %v", msgs, err)
	}
	m, err := repo.ChatMessage(ctx, "m1")
	if err != nil || m.TurnID != "c3" {
		t.Fatalf("question %+v %v", m, err)
	}
	if err := repo.ForgetChatRequestKey(ctx, "m1"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ChatQuestionByRequestKey(ctx, task.ID, "u1", "key-00001"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a forgotten key: %v", err)
	}
	if _, err := repo.ChatMessage(ctx, "none"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown message: %v", err)
	}
}

// KIN-417: the per-answer cap is stored with the discussion limits.
func TestChatAnswerCapStored(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	repo := sqlite.New(d)
	l, err := repo.DiscussionLimits(ctx)
	if err != nil || l != domain.DefaultDiscussionLimits() {
		t.Fatalf("defaults %+v %v", l, err)
	}
	l.ChatAnswerTimeout, l.ChatAnswerTokens, l.ChatQueueTimeout = 7*time.Minute, 50_000, 2*time.Hour
	if err := repo.SetDiscussionLimits(ctx, l, "owner", t0); err != nil {
		t.Fatal(err)
	}
	got, err := repo.DiscussionLimits(ctx)
	if err != nil || got != l {
		t.Fatalf("stored %+v %v", got, err)
	}
}

type failingAudit struct{ fail bool }

func (a *failingAudit) Record(context.Context, auditapp.Entry) error {
	if a.fail {
		return errors.New("audit log down")
	}
	return nil
}

// KIN-417 AC: the question is stored in the same transaction as its outbox turn (and the audit entry): when any part
// fails nothing is stored; otherwise both are there, the turn QUEUED.
func TestAskTaskChatOneTransaction(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	svc := service(d, fixed)
	repo := sqlite.New(d)
	audit := &failingAudit{fail: true}
	svc.Chats, svc.Discussion, svc.Access, svc.Audit = repo, repo, allVisible{}, audit
	task, err := svc.CreateTask(ctx, "p1", "Login", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	p := auth.Principal{UserID: "u1"}
	if _, err := svc.AskTaskChat(ctx, p, task.ID, "Why?", "draft-0001"); err == nil {
		t.Fatal("the audit failure fails the question")
	}
	if msgs, _ := repo.ChatMessages(ctx, task.ID, "", 10); len(msgs) != 0 {
		t.Fatalf("a question without its turn was kept: %+v", msgs)
	}
	if _, err := repo.ActiveChatTurn(ctx, task.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a turn without its audit entry was kept: %v", err)
	}
	audit.fail = false
	got, err := svc.AskTaskChat(ctx, p, task.ID, "Why?", "draft-0001")
	if err != nil {
		t.Fatal(err)
	}
	active, err := repo.ActiveChatTurn(ctx, task.ID)
	if err != nil || active.ID != got.Turn.ID || active.State != domain.ChatQueued || active.MessageID != got.Message.ID {
		t.Fatalf("turn %+v %v", active, err)
	}
	again, err := svc.AskTaskChat(ctx, p, task.ID, "Why?", "draft-0001")
	if err != nil || !again.Replayed || again.Message.ID != got.Message.ID {
		t.Fatalf("replay %+v %v", again, err)
	}
	th, err := svc.TaskChat(ctx, p, task.ID)
	if err != nil || len(th.Messages) != 1 || th.Active == nil || th.Wait != domain.ChatWaitNoRunner {
		t.Fatalf("thread %+v %v", th, err)
	}
}

// KIN-417 review: the database refuses a question or an answer longer than the application's bounds.
func TestChatMessageTextBounded(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	task, err := service(d, fixed).CreateTask(ctx, "p1", "Login", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	repo := sqlite.New(d)
	q := func(id string, role domain.MessageRole, n int) domain.ChatMessage {
		return domain.ChatMessage{ID: id, TaskID: task.ID, Role: role, Author: "u1", Text: strings.Repeat("я", n), TurnID: "t-" + id, CreatedAt: t0}
	}
	if err := repo.CreateChatMessage(ctx, q("ok-q", domain.RoleUser, domain.MaxDiscussionMessageChars)); err != nil {
		t.Fatalf("a question at the bound: %v", err)
	}
	if err := repo.CreateChatMessage(ctx, q("long-q", domain.RoleUser, domain.MaxDiscussionMessageChars+1)); err == nil {
		t.Fatal("a question over the bound is stored")
	}
	if err := repo.CreateChatMessage(ctx, q("ok-a", domain.RoleAssistant, domain.MaxAnswerBytes)); err != nil {
		t.Fatalf("an answer at the bound: %v", err)
	}
	if err := repo.CreateChatMessage(ctx, q("long-a", domain.RoleAssistant, domain.MaxAnswerBytes+1)); err == nil {
		t.Fatal("an answer over the bound is stored")
	}
}

// KIN-419: the scheduler lists the active turns of every task, oldest first and bounded; an ended one is left out.
func TestActiveChatTurns(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	repo := sqlite.New(d)
	var turns []domain.ChatTurn
	for i, title := range []string{"A", "B", "C"} {
		task, err := service(d, fixed).CreateTask(ctx, "p1", title, "", "u1")
		if err != nil {
			t.Fatal(err)
		}
		at := t0.Add(time.Duration(3-i) * time.Second) // the last task asked first
		q := domain.ChatMessage{ID: "m" + title, TaskID: task.ID, Role: domain.RoleUser, Author: "u1", Text: "Why?",
			TurnID: "c" + title, CreatedAt: at}
		c := domain.NewChatTurn("c"+title, q, "u1", 1, at)
		if err := errors.Join(repo.CreateChatMessage(ctx, q), repo.CreateChatTurn(ctx, &c)); err != nil {
			t.Fatal(err)
		}
		turns = append(turns, c)
	}
	if err := turns[1].Start("r1", "claude", t0); err != nil {
		t.Fatal(err)
	}
	if err := turns[0].Cancel(t0); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		if err := repo.SaveChatTurn(ctx, &turns[i]); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.ActiveChatTurns(ctx, 10)
	if err != nil || len(got) != 2 || got[0].ID != "cC" || got[1].ID != "cB" || got[1].State != domain.ChatRunning ||
		got[1].RunnerID != "r1" || got[1].Fence != 1 {
		t.Fatalf("active %+v %v", got, err)
	}
	if got, err := repo.ActiveChatTurns(ctx, 1); err != nil || len(got) != 1 || got[0].ID != "cC" {
		t.Fatalf("bounded %+v %v", got, err)
	}
}

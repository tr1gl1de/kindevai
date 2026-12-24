package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// memChat is the task chat's repository in memory, with the database's unique rules.
type memChat struct {
	mu         sync.Mutex
	msgs       []domain.ChatMessage
	turns      []domain.ChatTurn
	failCreate int // the next failCreate inserts fail (a transaction that does not commit)
}

func (m *memChat) CreateChatMessage(_ context.Context, msg domain.ChatMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failCreate > 0 {
		m.failCreate--
		return errors.New("database is locked")
	}
	for _, x := range m.msgs {
		if msg.RequestKey != "" && x.TaskID == msg.TaskID && x.Author == msg.Author && x.RequestKey == msg.RequestKey ||
			msg.Role == domain.RoleAssistant && x.Role == domain.RoleAssistant && x.TurnID == msg.TurnID {
			return domain.ErrConflict
		}
	}
	m.msgs = append(m.msgs, msg)
	return nil
}

func (m *memChat) ChatMessage(_ context.Context, id string) (domain.ChatMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.msgs {
		if x.ID == id {
			return x, nil
		}
	}
	return domain.ChatMessage{}, domain.ErrNotFound
}

func (m *memChat) ChatMessages(_ context.Context, taskID, _ string, limit int) ([]domain.ChatMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.ChatMessage
	for _, x := range m.msgs {
		if x.TaskID == taskID {
			out = append(out, x)
		}
	}
	return out[max(0, len(out)-limit):], nil
}

func (m *memChat) ChatQuestionByRequestKey(_ context.Context, taskID, author, key string) (domain.ChatMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.msgs {
		if x.TaskID == taskID && x.Author == author && x.RequestKey == key {
			return x, nil
		}
	}
	return domain.ChatMessage{}, domain.ErrNotFound
}

func (m *memChat) ForgetChatRequestKey(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.msgs {
		if m.msgs[i].ID == id {
			m.msgs[i].RequestKey = ""
		}
	}
	return nil
}

func (m *memChat) SetChatQuestionTurn(_ context.Context, id, turnID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.msgs {
		if m.msgs[i].ID == id {
			m.msgs[i].TurnID = turnID
			return nil
		}
	}
	return domain.ErrConflict
}

func (m *memChat) CreateChatTurn(_ context.Context, c *domain.ChatTurn) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.turns {
		if x.TaskID == c.TaskID && x.State.Active() {
			return domain.ErrConflict
		}
	}
	c.Version = 1
	m.turns = append(m.turns, *c)
	return nil
}

func (m *memChat) ChatTurn(_ context.Context, id string) (domain.ChatTurn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.turns {
		if x.ID == id {
			return x, nil
		}
	}
	return domain.ChatTurn{}, domain.ErrNotFound
}

func (m *memChat) SaveChatTurn(_ context.Context, c *domain.ChatTurn) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.turns {
		if m.turns[i].ID == c.ID {
			if m.turns[i].Version != c.Version {
				return domain.ErrConflict
			}
			c.Version++
			m.turns[i] = *c
			return nil
		}
	}
	return domain.ErrConflict
}

func (m *memChat) ActiveChatTurn(_ context.Context, taskID string) (domain.ChatTurn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.turns {
		if x.TaskID == taskID && x.State.Active() {
			return x, nil
		}
	}
	return domain.ChatTurn{}, domain.ErrNotFound
}

func (m *memChat) ChatTurnsOf(_ context.Context, ids []string) (map[string]domain.ChatTurn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]domain.ChatTurn{}
	for _, x := range m.turns {
		if slices.Contains(ids, x.ID) {
			out[x.ID] = x
		}
	}
	return out, nil
}

func (m *memChat) ChatTurnTimes(_ context.Context, userID string, since time.Time) ([]time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []time.Time
	for _, x := range m.turns {
		if x.CreatedBy == userID && !x.CreatedAt.Before(since) {
			out = append(out, x.CreatedAt)
		}
	}
	return out, nil
}

func (m *memChat) ActiveChatTurns(_ context.Context, limit int) ([]domain.ChatTurn, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.ChatTurn
	for _, x := range m.turns {
		if x.State.Active() && len(out) < limit {
			out = append(out, x)
		}
	}
	return out, nil
}

// fail marks the task's active turn FAILED, as the dispatcher would (KIN-419).
func (m *memChat) fail(t *testing.T, taskID string) {
	t.Helper()
	c, err := m.ActiveChatTurn(t.Context(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Fail("the answer took longer than 5m0s", t0); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveChatTurn(t.Context(), &c); err != nil {
		t.Fatal(err)
	}
}

type chatEnv struct {
	schedEnv
	chat   *memChat
	router *fakeRouter
	audit  *memAudit
}

// newChatEnv: p1 with its owner, admin, member and a guest who sees it without a role; zoe sees only p2. The hourly
// budget is 3, the plan chat had one turn of the owner's this hour.
func newChatEnv() chatEnv {
	e, r := newRoutedEnv()
	r.set(func(r *fakeRouter) { r.chains[RolePlanner] = []domain.AgentChoice{{Agent: "claude"}} })
	c, a := &memChat{}, &memAudit{}
	e.svc.Chats, e.svc.Audit = c, a
	e.svc.Discussion = chatTurns{limitsOnly: limitsOnly{lim: domain.DiscussionLimits{MaxMessageChars: 100, MaxMessagesPerPlan: 20,
		MaxMessagesPerHour: 3, AnswerTimeout: time.Minute, ChatAnswerTimeout: 5 * time.Minute, ChatAnswerTokens: 200_000,
		ChatQueueTimeout: time.Hour}},
		turns: []time.Time{t0}}
	e.svc.Access = fakeAccess{"owner": {"p1": RoleOwner}, "admin": {"p1": RoleProjectAdmin}, "member": {"p1": "member"},
		"guest": {"p1": ""}, "zoe": {"p2": "member"}, "platform-owner": {"p1": ""}}
	return chatEnv{schedEnv: e, chat: c, router: r, audit: a}
}

var (
	chatOwner  = auth.Principal{UserID: "owner"}
	chatMember = auth.Principal{UserID: "member"}
	chatAdmin  = auth.Principal{UserID: "admin"}
)

// KIN-417 AC: a member who sees the task asks in any state; the question and its QUEUED turn are stored together and
// audited; a reader lists the history with the turn's state.
func TestAskTaskChat(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	task := e.task(t, onlyStep())
	ctx := t.Context()
	got, err := e.svc.AskTaskChat(ctx, chatMember, task.ID, "  Why the new table? ", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Message.Text != "Why the new table?" || got.Message.Author != "member" || got.Turn.State != domain.ChatQueued ||
		got.Turn.MessageID != got.Message.ID || got.Message.TurnID != got.Turn.ID || got.Turn.Number != 1 || got.Replayed {
		t.Fatalf("asked %+v", got)
	}
	if a := e.audit.last(KindTaskChatAsked); a.Subject != "task:"+task.ID || a.Details["message"] != got.Message.ID || a.ProjectID != "p1" {
		t.Fatalf("audit %+v", a)
	}
	th, err := e.svc.TaskChat(ctx, chatOwner, task.ID)
	if err != nil || len(th.Messages) != 1 || th.Messages[0].Turn == nil || th.Messages[0].Turn.State != domain.ChatQueued ||
		th.Active == nil || th.Active.ID != got.Turn.ID || !th.CanAsk || th.Limits.MaxMessageChars != 100 {
		t.Fatalf("thread %+v %v", th, err)
	}
	// Every state takes a question: a finished task too.
	if _, err := e.svc.CancelTask(ctx, task.ID, "done"); err != nil {
		t.Fatal(err)
	}
	e.chat.fail(t, task.ID)
	if _, err := e.svc.AskTaskChat(ctx, chatAdmin, task.ID, "What was left?", ""); err != nil {
		t.Fatalf("a cancelled task: %v", err)
	}
}

// KIN-417 AC: forbidden for a non-member, 404 for an invisible task (reading too).
func TestTaskChatAccess(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	task := e.task(t, onlyStep())
	ctx := t.Context()
	if _, err := e.svc.AskTaskChat(ctx, auth.Principal{UserID: "zoe"}, task.ID, "hi", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("invisible: %v", err)
	}
	if _, err := e.svc.TaskChat(ctx, auth.Principal{UserID: "zoe"}, task.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("invisible read: %v", err)
	}
	if _, err := e.svc.AskTaskChat(ctx, auth.Principal{UserID: "guest"}, task.ID, "hi", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("non-member: %v", err)
	}
	th, err := e.svc.TaskChat(ctx, auth.Principal{UserID: "guest"}, task.ID)
	if err != nil || th.CanAsk {
		t.Fatalf("a non-member reads but does not ask: %+v %v", th, err)
	}
	if _, err := e.svc.AskTaskChat(ctx, auth.Principal{UserID: "platform-owner", Owner: true}, task.ID, "the platform Owner asks", ""); err != nil {
		t.Fatalf("Owner: %v", err)
	}
}

// KIN-417 AC: the chat's length limit and the shared hourly limit (plan chat + task chat) refuse with an audit entry;
// one answer at a time per task.
func TestTaskChatLimits(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	task := e.task(t, onlyStep())
	ctx := t.Context()
	var le *domain.LimitError
	if _, err := e.svc.AskTaskChat(ctx, chatOwner, task.ID, stringOf('я', 101), ""); !errors.As(err, &le) || le.Code != domain.LimitMessageTooLong {
		t.Fatalf("too long: %v", err)
	}
	if a := e.audit.last(KindTaskChatLimitHit); a.Details["limit"] != domain.LimitMessageTooLong {
		t.Fatalf("audit %+v", a)
	}
	if _, err := e.svc.AskTaskChat(ctx, chatOwner, task.ID, "one", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AskTaskChat(ctx, chatOwner, task.ID, "two", ""); !errors.As(err, &le) || le.Code != domain.LimitAnswerInFlight {
		t.Fatalf("in flight: %v", err)
	}
	e.chat.fail(t, task.ID)
	if _, err := e.svc.AskTaskChat(ctx, chatOwner, task.ID, "two", ""); err != nil {
		t.Fatal(err)
	}
	e.chat.fail(t, task.ID)
	// The plan chat's turn and two questions: the hour's budget of 3 is spent.
	if _, err := e.svc.AskTaskChat(ctx, chatOwner, task.ID, "three", ""); !errors.As(err, &le) || le.Code != domain.LimitPerHour || le.RetryAfter <= 0 {
		t.Fatalf("hourly: %v", err)
	}
	if a := e.audit.last(KindTaskChatLimitHit); a.Details["limit"] != domain.LimitPerHour {
		t.Fatalf("audit %+v", a)
	}
	if _, err := e.svc.AskTaskChat(ctx, chatMember, task.ID, "someone else may", ""); err != nil {
		t.Fatalf("another user's budget: %v", err)
	}
}

func stringOf(r rune, n int) string {
	out := make([]rune, n)
	for i := range out {
		out[i] = r
	}
	return string(out)
}

// KIN-417 AC: a retry with the same request key gets the first question; nothing is stored twice.
func TestTaskChatRequestKey(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	task := e.task(t, onlyStep())
	ctx := t.Context()
	first, err := e.svc.AskTaskChat(ctx, chatMember, task.ID, "Why?", "draft-0001")
	if err != nil {
		t.Fatal(err)
	}
	again, err := e.svc.AskTaskChat(ctx, chatMember, task.ID, "Why?", "draft-0001")
	if err != nil || !again.Replayed || again.Message.ID != first.Message.ID || again.Turn.ID != first.Turn.ID {
		t.Fatalf("replay %+v %v", again, err)
	}
	if len(e.chat.msgs) != 1 || len(e.chat.turns) != 1 {
		t.Fatalf("stored twice: %d messages, %d turns", len(e.chat.msgs), len(e.chat.turns))
	}
	if _, err := e.svc.AskTaskChat(ctx, chatMember, task.ID, "Why?", "bad key!"); err == nil {
		t.Fatal("a malformed key is refused")
	}
	// Past its window the key creates anew.
	e.chat.fail(t, task.ID)
	e.clock.Add(25 * time.Hour)
	later, err := e.svc.AskTaskChat(ctx, chatMember, task.ID, "Why?", "draft-0001")
	if err != nil || later.Replayed || later.Message.ID == first.Message.ID {
		t.Fatalf("after the window %+v %v", later, err)
	}
}

// KIN-417 AC: a FAILED turn is sent again as the question's next turn (within the hourly limit); an answered or
// queued one is not; a question is cancelled by its author or a manager.
func TestTaskChatRetryAndCancel(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	ch := e.svc.Discussion.(chatTurns)
	ch.turns = nil // no plan chat turns this hour: the member's budget of 3 is the task chat's alone
	e.svc.Discussion = ch
	task := e.task(t, onlyStep())
	ctx := t.Context()
	q, err := e.svc.AskTaskChat(ctx, chatMember, task.ID, "Why?", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RetryTaskChat(ctx, chatMember, task.ID, q.Message.ID); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("a queued turn is not sent again: %v", err)
	}
	e.chat.fail(t, task.ID)
	r, err := e.svc.RetryTaskChat(ctx, chatMember, task.ID, q.Message.ID)
	if err != nil || r.Turn.Number != 2 || r.Turn.State != domain.ChatQueued || r.Message.TurnID != r.Turn.ID {
		t.Fatalf("retry %+v %v", r, err)
	}
	if a := e.audit.last(KindTaskChatRetried); a.Details["turn"] != r.Turn.ID {
		t.Fatalf("audit %+v", a)
	}
	if _, err := e.svc.CancelTaskChat(ctx, auth.Principal{UserID: "guest"}, task.ID, q.Message.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a non-member cancels: %v", err)
	}
	other := auth.Principal{UserID: "starter"}
	e.svc.Access.(fakeAccess)["starter"] = map[string]string{"p1": "member"}
	if _, err := e.svc.CancelTaskChat(ctx, other, task.ID, q.Message.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("another member cancels: %v", err)
	}
	c, err := e.svc.CancelTaskChat(ctx, chatAdmin, task.ID, q.Message.ID)
	if err != nil || c.State != domain.ChatCancelled {
		t.Fatalf("a manager cancels: %+v %v", c, err)
	}
	if e.audit.last(KindTaskChatCancelled).Details["turn"] != c.ID {
		t.Fatal("cancel not audited")
	}
	if _, err := e.svc.CancelTaskChat(ctx, chatMember, task.ID, q.Message.ID); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("cancelled twice: %v", err)
	}
	if _, err := e.svc.RetryTaskChat(ctx, chatMember, task.ID, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown question: %v", err)
	}
	// Retry is a send: the member's budget (3/hour) holds the ask, the retry and this one, then refuses.
	q2, err := e.svc.AskTaskChat(ctx, chatMember, task.ID, "And?", "")
	if err != nil {
		t.Fatal(err)
	}
	e.chat.fail(t, task.ID)
	var le *domain.LimitError
	if _, err := e.svc.RetryTaskChat(ctx, chatMember, task.ID, q2.Message.ID); !errors.As(err, &le) || le.Code != domain.LimitPerHour {
		t.Fatalf("retry over the hourly limit: %v", err)
	}
}

// KIN-417 AC: with no online runner the turn stays QUEUED and the API says why: no runner, the CLI's usage limit, busy
// runners, no CLI enabled.
func TestTaskChatWaitReason(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	task := e.task(t, onlyStep())
	ctx := t.Context()
	got, err := e.svc.AskTaskChat(ctx, chatMember, task.ID, "Why?", "")
	if err != nil || got.Wait != domain.ChatWaitNoRunner {
		t.Fatalf("no runner: %+v %v", got, err)
	}
	th, _ := e.svc.TaskChat(ctx, chatMember, task.ID)
	if th.Wait != domain.ChatWaitNoRunner || th.Active == nil || th.Active.State != domain.ChatQueued {
		t.Fatalf("thread wait %+v", th)
	}
	e.pool.set("p1", cliRunner("r1", "claude"))
	if th, _ = e.svc.TaskChat(ctx, chatMember, task.ID); th.Wait != domain.ChatWaitNone {
		t.Fatalf("a runner can answer: %q", th.Wait)
	}
	e.router.set(func(r *fakeRouter) { r.cooling = map[string]time.Time{"r1/claude": t0.Add(time.Hour)} })
	if th, _ = e.svc.TaskChat(ctx, chatAdmin, task.ID); th.Wait != domain.ChatWaitCLILimit || th.WaitDetail == "" {
		t.Fatalf("usage limit, a manager: %q %q", th.Wait, th.WaitDetail)
	}
	// KIN-417 review: routing's detail names runners: a member or a reader without a role gets the code alone.
	for _, who := range []auth.Principal{chatMember, {UserID: "guest"}} {
		if th, _ = e.svc.TaskChat(ctx, who, task.ID); th.Wait != domain.ChatWaitCLILimit || th.WaitDetail != "" {
			t.Fatalf("usage limit, %s: %q %q", who.UserID, th.Wait, th.WaitDetail)
		}
	}
	task2 := e.task(t, onlyStep())
	if got, err := e.svc.AskTaskChat(ctx, chatMember, task2.ID, "And this one?", ""); err != nil || got.Wait != domain.ChatWaitCLILimit ||
		got.WaitDetail != "" {
		t.Fatalf("a member's ask: %+v %v", got, err)
	}

	e.router.set(func(r *fakeRouter) { r.cooling = nil })
	busy := cliRunner("r1", "claude")
	busy.MaxParallel = 1
	e.pool.set("p1", busy)
	if _, err := e.svc.StartExecution(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	e.schedule(t) // the task's step takes r1's one slot
	if th, _ = e.svc.TaskChat(ctx, chatMember, task.ID); th.Wait != domain.ChatWaitBusy {
		t.Fatalf("busy: %q", th.Wait)
	}
	e.router.set(func(r *fakeRouter) { delete(r.chains, RolePlanner) })
	if th, _ = e.svc.TaskChat(ctx, chatMember, task.ID); th.Wait != domain.ChatWaitNoAgent {
		t.Fatalf("no CLI: %q", th.Wait)
	}
}

// KIN-417: the per-answer cap is set with the discussion limits; a client that does not know it keeps the stored one.
func TestChatAnswerCapKeptWhenNotSent(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	store := &limitsStore{lim: domain.DefaultDiscussionLimits()}
	store.lim.ChatAnswerTokens, store.lim.ChatQueueTimeout = 50_000, 2*time.Hour
	e.svc.Discussion, e.svc.Planning = store, newMemPlanning()
	l := domain.DefaultDiscussionLimits()
	l.ChatAnswerTimeout, l.ChatAnswerTokens, l.ChatQueueTimeout = 0, 0, 0
	l.MaxMessagesPerHour = 10
	got, err := e.svc.SetDiscussionLimits(t.Context(), auth.Principal{UserID: "o", Owner: true}, l)
	if err != nil || got.ChatAnswerTokens != 50_000 || got.ChatAnswerTimeout != 5*time.Minute || store.lim.MaxMessagesPerHour != 10 ||
		store.lim.ChatAnswerTokens != 50_000 || got.ChatQueueTimeout != 2*time.Hour {
		t.Fatalf("kept %+v %v (stored %+v)", got, err, store.lim)
	}
}

type limitsStore struct {
	DiscussionRepository
	lim domain.DiscussionLimits
}

func (l *limitsStore) DiscussionLimits(context.Context) (domain.DiscussionLimits, error) {
	return l.lim, nil
}

func (l *limitsStore) SetDiscussionLimits(_ context.Context, lim domain.DiscussionLimits, _ string, _ time.Time) error {
	l.lim = lim
	return nil
}

// planChatCounts is the plan chat's repository as far as a refused message needs it: no messages yet.
type planChatCounts struct{ chatTurns }

func (planChatCounts) CountUserMessages(context.Context, string) (int, error) { return 0, nil }

// KIN-417 review: one hourly budget both ways — task chat turns count against the plan chat and the notes to the
// agent, and notes count against the task chat.
func TestHourlyBudgetSharedBothWays(t *testing.T) {
	t.Parallel()
	e := newChatEnv()
	e.svc.Discussion = planChatCounts{chatTurns{limitsOnly: e.svc.Discussion.(chatTurns).limitsOnly}} // no plan chat turns
	e.svc.Planning = newMemPlanning()
	notes := &memNotes{}
	e.svc.AgentNotes = notes
	task := e.task(t, onlyStep())
	ctx := t.Context()
	for _, q := range []string{"one", "two", "three"} { // the budget of 3, spent on the task chat
		if _, err := e.svc.AskTaskChat(ctx, chatOwner, task.ID, q, ""); err != nil {
			t.Fatal(err)
		}
		e.chat.fail(t, task.ID)
	}
	var le *domain.LimitError
	if _, err := e.svc.PostMessage(ctx, chatOwner, task.ID, "about the plan"); !errors.As(err, &le) || le.Code != domain.LimitPerHour {
		t.Fatalf("a plan chat message after 3 task chat turns: %v", err)
	}
	if _, err := e.svc.StartExecution(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PostAgentNote(ctx, chatOwner, task.ID, "a note"); !errors.As(err, &le) || le.Code != domain.LimitPerHour {
		t.Fatalf("a note after 3 task chat turns: %v", err)
	}
	// The other way: the member's notes spend the member's budget for the task chat.
	for _, n := range []string{"n1", "n2", "n3"} {
		if err := notes.CreateAgentNote(ctx, domain.AgentNote{ID: n, TaskID: task.ID, Author: "member", Text: n, CreatedAt: t0}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.AskTaskChat(ctx, chatMember, task.ID, "why?", ""); !errors.As(err, &le) || le.Code != domain.LimitPerHour {
		t.Fatalf("a question after 3 notes: %v", err)
	}
}

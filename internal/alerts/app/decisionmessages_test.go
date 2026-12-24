package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/decisioncb"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

type memDecisionMessages struct {
	mu   sync.Mutex
	rows []app.DecisionMessage
}

func (m *memDecisionMessages) TrackDecisionMessage(_ context.Context, d app.DecisionMessage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.ContainsFunc(m.rows, func(r app.DecisionMessage) bool { return r.Key == d.Key }) {
		m.rows = append(m.rows, d)
	}
	return nil
}

func (m *memDecisionMessages) OpenDecisionMessages(_ context.Context, id string) ([]app.DecisionMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []app.DecisionMessage
	for _, r := range m.rows {
		if r.DecisionID == id && r.ClosedAt == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memDecisionMessages) CloseDecisionMessages(_ context.Context, id string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.rows {
		if m.rows[i].DecisionID == id && m.rows[i].ClosedAt == nil {
			m.rows[i].ClosedAt = &at
		}
	}
	return nil
}

func (m *memDecisionMessages) all() []app.DecisionMessage {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.rows)
}

type decisionStates map[string]bool

func (d decisionStates) DecisionOpen(_ context.Context, id string) (bool, error) { return d[id], nil }

var cbKey = []byte("0123456789abcdef0123456789abcdef")

const decID = "DEC0000000000000000000000A"

func decisionFixture(t *testing.T, inChat bool) (fixture, *memDecisionMessages) {
	t.Helper()
	f := newFixture()
	msgs := &memDecisionMessages{}
	f.svc.People = fakePeople{owners: []string{"owner"}, chats: map[string]int64{"owner": 100, "admin": 200}}
	f.svc.DecisionMessages, f.svc.DecisionStates, f.svc.CallbackKey = msgs, decisionStates{decID: true}, cbKey
	if err := f.svc.NotifyTaskEvent(t.Context(), event("T1", decID, domain.TaskEvent{Kind: domain.TaskEventDecision,
		Question: "SQLite or files?", DecisionID: decID, InChat: inChat,
		Options: []domain.DecisionOption{{ID: "sqlite", Label: "SQLite"}, {ID: "files", Label: "Plain files"}}})); err != nil {
		t.Fatal(err)
	}
	return f, msgs
}

func (o *outbox) topic(t *testing.T, topic string) []messaging.Message {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	var out []messaging.Message
	for _, m := range o.msgs {
		if m.Topic == topic {
			out = append(out, m)
		}
	}
	return out
}

func payloadOf[T any](t *testing.T, m messaging.Message) T {
	t.Helper()
	var p T
	if err := json.Unmarshal(m.Payload, &p); err != nil {
		t.Fatal(err)
	}
	return p
}

// AC (KIN-498): a decision answerable in the chat offers its options as buttons, one per row, each signed for that
// recipient's Telegram account and option only; the message is remembered (to be edited) and ordered in its chat.
func TestAnAnswerableDecisionOffersSignedButtonsToEachRecipient(t *testing.T) {
	t.Parallel()
	f, msgs := decisionFixture(t, true)
	if n := f.flushAfterWindow(t); n != 2 {
		t.Fatalf("sent %d", n)
	}
	sent := f.out.topic(t, app.TopicTelegramSend)
	for _, m := range sent {
		p := payloadOf[app.SendPayload](t, m)
		if !p.Stacked || len(p.Actions) != 2 || p.Actions[0].Text != "SQLite" || p.Actions[1].Text != "Plain files" ||
			!strings.Contains(p.Text, "choose an option below") || p.StartParam != "work_T1" || !p.Track {
			t.Fatalf("message %+v", p)
		}
		if m.OrderingKey != "tgchat/"+strconv.FormatInt(p.ChatID, 10) {
			t.Fatalf("ordering %q", m.OrderingKey)
		}
		other := map[int64]int64{100: 200, 200: 100}[p.ChatID]
		for i, a := range p.Actions {
			c, err := decisioncb.Parse(a.Data)
			opt := []string{"sqlite", "files"}[i]
			user := map[int64]string{100: "owner", 200: "admin"}[p.ChatID]
			if err != nil || c.DecisionID != decID || c.Option != i || !c.Verify(cbKey, opt, p.ChatID, user) {
				t.Fatalf("button %d: %q %+v %v", i, a.Data, c, err)
			}
			if c.Verify(cbKey, opt, other, user) || c.Verify(cbKey, opt, p.ChatID, "member") {
				t.Fatalf("button %d verifies for chat %d too", i, other)
			}
		}
	}
	rows := msgs.all()
	if len(rows) != 2 || rows[0].DecisionID != decID || rows[0].Key != sent[0].Key || rows[0].Chat == 0 || rows[0].ClosedAt != nil {
		t.Fatalf("tracked %+v", rows)
	}
}

// AC (KIN-498): a decision for the app (L2/L3, a confirmation) gets no option buttons — only the link to the task —
// and neither does any decision while no server key is configured.
func TestADecisionForTheAppOffersOnlyTheTask(t *testing.T) {
	t.Parallel()
	f, msgs := decisionFixture(t, false)
	f.flushAfterWindow(t)
	for _, p := range f.out.sent(t) {
		if len(p.Actions) != 0 || p.StartParam != "work_T1" || !strings.Contains(p.Text, "waits for your answer: open the task.") {
			t.Fatalf("message %+v", p)
		}
	}
	if len(msgs.all()) != 2 { // still edited when the request closes
		t.Fatalf("tracked %+v", msgs.all())
	}
	f2, _ := decisionFixture(t, true)
	f2.svc.CallbackKey = nil
	f2.flushAfterWindow(t)
	for _, p := range f2.out.sent(t) {
		if len(p.Actions) != 0 {
			t.Fatalf("buttons without a key: %+v", p)
		}
	}
}

// AC (KIN-498): a request that closed before its notice went out is not announced at all.
func TestADecisionClosedBeforeItsNoticeIsNotSent(t *testing.T) {
	t.Parallel()
	f, msgs := decisionFixture(t, true)
	f.svc.DecisionStates = decisionStates{}
	if n := f.flushAfterWindow(t); n != 0 || len(f.out.topic(t, app.TopicTelegramSend)) != 0 || len(msgs.all()) != 0 {
		t.Fatalf("sent %d, tracked %+v", n, msgs.all())
	}
}

// AC (KIN-498): when the request closes, each of its messages is edited once, in its chat's order after the message
// itself: the original text with who answered what, how and when below it, in the recipient's language.
func TestClosingADecisionEditsItsMessagesOnce(t *testing.T) {
	t.Parallel()
	f, msgs := decisionFixture(t, true)
	f.repo.prefs["admin"] = domain.Preferences{UserID: "admin", Language: domain.LangRU}
	f.flushAfterWindow(t)
	at := time.Date(2026, 11, 25, 10, 3, 0, 0, time.UTC)
	st := domain.DecisionStatus{State: "answered", Label: "Plain files", By: "owner", Channel: "telegram", At: at}
	if err := f.svc.DecisionClosed(t.Context(), decID, st); err != nil {
		t.Fatal(err)
	}
	edits := f.out.topic(t, app.TopicTelegramEditDecision)
	sent := f.out.topic(t, app.TopicTelegramSend)
	if len(edits) != 2 {
		t.Fatalf("edits %+v", edits)
	}
	for _, e := range edits {
		p := payloadOf[app.EditPayload](t, e)
		i := slices.IndexFunc(sent, func(m messaging.Message) bool { return m.Key == p.Key })
		if i < 0 || e.OrderingKey != sent[i].OrderingKey || e.Adapter != app.AdapterTelegram {
			t.Fatalf("edit %+v of %+v", e, sent)
		}
		orig := payloadOf[app.SendPayload](t, sent[i])
		want := "Answered: «Plain files» — owner, in Telegram, 2026-11-25 10:03 UTC."
		if orig.ChatID == 200 {
			want = "Ответ: «Plain files» — owner, в Telegram, 2026-11-25 10:03 UTC."
		}
		if p.Text != orig.Text+"\n\n"+want {
			t.Fatalf("edit text %q", p.Text)
		}
	}
	for _, r := range msgs.all() {
		if r.ClosedAt == nil {
			t.Fatalf("still open %+v", r)
		}
	}
	if err := f.svc.DecisionClosed(t.Context(), decID, st); err != nil {
		t.Fatal(err)
	}
	if n := len(f.out.topic(t, app.TopicTelegramEditDecision)); n != 2 {
		t.Fatalf("edited again: %d", n)
	}
	// A request nobody was told about edits nothing.
	if err := f.svc.DecisionClosed(t.Context(), "OTHER", st); err != nil {
		t.Fatal(err)
	}
}

// KIN-498: a decision event offers at most six options.
func TestADecisionEventWithTooManyOptionsIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture()
	opts := make([]domain.DecisionOption, domain.MaxDecisionButtons+1)
	for i := range opts {
		opts[i] = domain.DecisionOption{ID: "o" + strconv.Itoa(i), Label: "O"}
	}
	err := f.svc.NotifyTaskEvent(t.Context(), event("T1", decID, domain.TaskEvent{Kind: domain.TaskEventDecision,
		DecisionID: decID, InChat: true, Options: opts}))
	var v *domain.ValidationError
	if !errors.As(err, &v) || v.Field != "options" {
		t.Fatalf("err %v", err)
	}
}

func (m *memDecisionMessages) DeleteDecisionMessages(_ context.Context, before time.Time, limit int) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var n int64
	m.rows = slices.DeleteFunc(m.rows, func(r app.DecisionMessage) bool {
		del := r.CreatedAt.Before(before) && n < int64(limit)
		if del {
			n++
		}
		return del
	})
	return n, nil
}

// KIN-498: remembered decision messages are purged after DecisionMessageRetention.
func TestDecisionMessagesArePurged(t *testing.T) {
	t.Parallel()
	f, msgs := decisionFixture(t, true)
	f.flushAfterWindow(t)
	f.clock.add(app.DecisionMessageRetention - time.Hour)
	if _, err := f.svc.PurgeTaskNotices(t.Context()); err != nil || len(msgs.all()) != 2 {
		t.Fatalf("purged early: %v %d", err, len(msgs.all()))
	}
	f.clock.add(2 * time.Hour)
	if _, err := f.svc.PurgeTaskNotices(t.Context()); err != nil || len(msgs.all()) != 0 {
		t.Fatalf("kept: %v %d", err, len(msgs.all()))
	}
}

// KIN-498 review: two requests of one task waiting in the same window go out as two messages, each with its own
// buttons, each remembered for its own edit.
func TestTwoDecisionsInOneWindowAreTwoMessages(t *testing.T) {
	t.Parallel()
	f, msgs := decisionFixture(t, true)
	const second = "DEC0000000000000000000000B"
	f.svc.DecisionStates = decisionStates{decID: true, second: true}
	if err := f.svc.NotifyTaskEvent(t.Context(), event("T1", second, domain.TaskEvent{Kind: domain.TaskEventDecision,
		Question: "Which port?", DecisionID: second, InChat: true,
		Options: []domain.DecisionOption{{ID: "a", Label: "8080"}, {ID: "b", Label: "9090"}}})); err != nil {
		t.Fatal(err)
	}
	f.flushAfterWindow(t)
	seen := map[string]int{}
	for _, m := range f.out.topic(t, app.TopicTelegramSend) {
		p := payloadOf[app.SendPayload](t, m)
		if len(p.Actions) != 2 {
			t.Fatalf("message %+v", p)
		}
		c, err := decisioncb.Parse(p.Actions[0].Data)
		if err != nil {
			t.Fatal(err)
		}
		seen[c.DecisionID]++
	}
	if seen[decID] != 2 || seen[second] != 2 { // two recipients each
		t.Fatalf("buttons per decision %v", seen)
	}
	tracked := map[string]int{}
	for _, r := range msgs.all() {
		tracked[r.DecisionID]++
	}
	if tracked[decID] != 2 || tracked[second] != 2 {
		t.Fatalf("tracked %v", tracked)
	}
}

// KIN-498 review: once a flush that remembered decision messages commits, the Telegram update poller is woken so a
// press is handled promptly; a flush without one does not wake it.
func TestAFlushWithDecisionMessagesWakesThePoller(t *testing.T) {
	t.Parallel()
	f, _ := decisionFixture(t, true)
	var woken int
	f.svc.DecisionTracked = func() { woken++ }
	f.flushAfterWindow(t)
	if woken != 1 {
		t.Fatalf("woken %d", woken)
	}
	if err := f.svc.NotifyTaskEvent(t.Context(), event("T1", "pr", domain.TaskEvent{Kind: domain.TaskEventPROpened, PullRequest: 3})); err != nil {
		t.Fatal(err)
	}
	f.flushAfterWindow(t)
	if woken != 1 {
		t.Fatalf("woken %d after a flush without decisions", woken)
	}
}

func (m *memDecisionMessages) AnyOpenDecisionMessage(_ context.Context, since time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.ContainsFunc(m.rows, func(r app.DecisionMessage) bool { return r.ClosedAt == nil && !r.CreatedAt.Before(since) }), nil
}

// KIN-498 review: presses are awaited while an open decision message is younger than a request can live (72 h) plus
// slack, not for the whole retention.
func TestPressesAreAwaitedOnlyWhileARequestCanBeOpen(t *testing.T) {
	t.Parallel()
	f, _ := decisionFixture(t, true)
	if open, err := f.svc.DecisionPressesPending(t.Context()); err != nil || open {
		t.Fatalf("before any message: %v %v", open, err)
	}
	f.flushAfterWindow(t)
	if open, err := f.svc.DecisionPressesPending(t.Context()); err != nil || !open {
		t.Fatalf("after the message: %v %v", open, err)
	}
	f.clock.add(app.DecisionPollWindow + time.Minute)
	if open, err := f.svc.DecisionPressesPending(t.Context()); err != nil || open {
		t.Fatalf("past the window: %v %v", open, err)
	}
	if app.DecisionPollWindow < 72*time.Hour || app.DecisionPollWindow >= app.DecisionMessageRetention {
		t.Fatalf("window %s", app.DecisionPollWindow)
	}
}

package telegram_test

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

type memMessages struct {
	mu   sync.Mutex
	rows map[string]app.DecisionMessage
	sent map[string]int64
}

func (m *memMessages) DecisionMessage(_ context.Context, key string) (app.DecisionMessage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.rows[key]
	if !ok {
		return r, domain.ErrNotFound
	}
	return r, nil
}

func (m *memMessages) DecisionMessageSent(_ context.Context, key string, id int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.sent == nil {
		m.sent = map[string]int64{}
	}
	m.sent[key] = id
	return nil
}

func keyboard(t *testing.T, body map[string]any) [][]map[string]any {
	t.Helper()
	rm, _ := body["reply_markup"].(map[string]any)
	rows, _ := rm["inline_keyboard"].([]any)
	var out [][]map[string]any
	for _, r := range rows {
		var row []map[string]any
		for _, b := range r.([]any) {
			row = append(row, b.(map[string]any))
		}
		out = append(out, row)
	}
	return out
}

// AC (KIN-498): a decision's options are stacked one per row above the link buttons, and the delivered message's id
// is remembered so the message can be edited when the request closes.
func TestDeliverStacksDecisionOptionsAndRemembersTheMessage(t *testing.T) {
	t.Parallel()
	api := &fakeAPI{result: `{"message_id":77,"chat":{"id":42}}`}
	s, _ := newSender(t, api, bot{token: token})
	msgs := &memMessages{}
	s.Messages = msgs
	p := app.SendPayload{ChatID: 42, Text: "Which?", Button: "Open task", StartParam: "task_T1", Stacked: true, Track: true,
		Actions: []app.CallbackAction{{Text: "SQLite", Data: "dq:a"}, {Text: "Files", Data: "dq:b"}}}
	if err := s.Deliver(t.Context(), delivery(t, p)); err != nil {
		t.Fatal(err)
	}
	kb := keyboard(t, api.bodies[0])
	if len(kb) != 3 || len(kb[0]) != 1 || kb[0][0]["callback_data"] != "dq:a" || kb[1][0]["callback_data"] != "dq:b" ||
		kb[2][0]["url"] != "https://t.me/kin_bot/app?startapp=task_T1" {
		t.Fatalf("keyboard %v", kb)
	}
	if msgs.sent["k"] != 77 {
		t.Fatalf("remembered %v", msgs.sent)
	}
	// An untracked message is not remembered.
	api2 := &fakeAPI{result: `{"message_id":78}`}
	s2, _ := newSender(t, api2, bot{token: token})
	msgs2 := &memMessages{}
	s2.Messages = msgs2
	if err := s2.Deliver(t.Context(), delivery(t, app.SendPayload{ChatID: 42, Text: "x"})); err != nil || len(msgs2.sent) != 0 {
		t.Fatalf("%v %v", err, msgs2.sent)
	}
}

func editDelivery(t *testing.T, p app.EditPayload) messaging.Delivery {
	t.Helper()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	return messaging.Delivery{Topic: app.TopicTelegramEditDecision, Key: "tgedit/k", Payload: b, Attempt: 1}
}

// AC (KIN-498): the edit replaces the message's text and keeps only its link buttons: the options are gone.
func TestEditDecisionReplacesTheTextAndDropsTheOptions(t *testing.T) {
	t.Parallel()
	api := &fakeAPI{}
	s, _ := newSender(t, api, bot{token: token})
	s.Messages = &memMessages{rows: map[string]app.DecisionMessage{"k": {Key: "k", Chat: 42, MessageID: 77,
		Payload: app.SendPayload{ChatID: 42, Text: "Which?", Button: "Open task", StartParam: "task_T1",
			WebURL: "https://ai.example.com/tasks/T1#chat", WebButton: "Open in browser", Stacked: true,
			Actions: []app.CallbackAction{{Text: "SQLite", Data: "dq:a"}}}}}}
	if err := s.EditDecision(t.Context(), editDelivery(t, app.EditPayload{Key: "k", Text: "Which?\n\nAnswered"})); err != nil {
		t.Fatal(err)
	}
	if len(api.paths) != 1 || api.paths[0] != "/bot"+token+"/editMessageText" {
		t.Fatalf("paths %q", api.paths)
	}
	b := api.bodies[0]
	if b["chat_id"].(float64) != 42 || b["message_id"].(float64) != 77 || b["text"] != "Which?\n\nAnswered" {
		t.Fatalf("body %v", b)
	}
	kb := keyboard(t, b)
	if len(kb) != 2 || kb[0][0]["url"] != "https://t.me/kin_bot/app?startapp=task_T1" ||
		kb[1][0]["url"] != "https://ai.example.com/tasks/T1#chat" {
		t.Fatalf("keyboard %v", kb)
	}
	for _, row := range kb {
		for _, btn := range row {
			if btn["callback_data"] != nil {
				t.Fatalf("an option survived: %v", kb)
			}
		}
	}
}

// AC (KIN-498): nothing is edited for a message that never went out, an unknown message or an unlinked chat; a message
// Telegram will not edit (deleted, unchanged) is done, not retried.
func TestEditDecisionSkipsWhatCannotBeEdited(t *testing.T) {
	t.Parallel()
	rows := map[string]app.DecisionMessage{
		"unsent": {Key: "unsent", Chat: 42, Payload: app.SendPayload{ChatID: 42, Text: "x"}},
		"gone":   {Key: "gone", Chat: 9, MessageID: 5, Payload: app.SendPayload{ChatID: 9, Text: "x"}},
	}
	api := &fakeAPI{}
	s, _ := newSender(t, api, bot{token: token})
	s.Messages, s.Chats = &memMessages{rows: rows}, linkedChats{42: true}
	for _, key := range []string{"unsent", "nope", "gone"} {
		if err := s.EditDecision(t.Context(), editDelivery(t, app.EditPayload{Key: key, Text: "y"})); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
	}
	if len(api.paths) != 0 {
		t.Fatalf("called %q", api.paths)
	}
	api2 := &fakeAPI{answers: []int{http.StatusBadRequest}}
	s2, _ := newSender(t, api2, bot{token: token})
	s2.Messages = &memMessages{rows: map[string]app.DecisionMessage{"k": {Key: "k", Chat: 42, MessageID: 7,
		Payload: app.SendPayload{ChatID: 42, Text: "x"}}}}
	if err := s2.EditDecision(t.Context(), editDelivery(t, app.EditPayload{Key: "k", Text: "y"})); err != nil {
		t.Fatalf("bad request: %v", err)
	}
	api3 := &fakeAPI{answers: []int{http.StatusBadGateway}}
	s3, _ := newSender(t, api3, bot{token: token})
	s3.Messages = &memMessages{rows: map[string]app.DecisionMessage{"k": {Key: "k", Chat: 42, MessageID: 7,
		Payload: app.SendPayload{ChatID: 42, Text: "x"}}}}
	if err := s3.EditDecision(t.Context(), editDelivery(t, app.EditPayload{Key: "k", Text: "y"})); err == nil || messaging.IsPermanent(err) {
		t.Fatalf("server error must be retried: %v", err)
	}
}

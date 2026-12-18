package notify

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type fakeOutbox struct{ msgs []messaging.Message }

func (f *fakeOutbox) Enqueue(_ context.Context, m messaging.Message) error {
	f.msgs = append(f.msgs, m)
	return nil
}

// KIN-144 AC: one outbox message per event, keyed task/<id>/<event>/<seq>, carrying ids, codes and numbers only.
func TestTaskEventEnqueuesOneKeyedEvent(t *testing.T) {
	t.Parallel()
	ob := &fakeOutbox{}
	now := time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)
	task, err := domain.NewTask("t1", "p1", "Fix login", "KIN-7", "u1", now)
	if err != nil {
		t.Fatal(err)
	}
	ev := app.TaskEvent{Kind: app.EventArtifacts, Seq: "att1", Count: 2, Names: []string{"a.md", "b.zip"},
		Artifacts: []string{"A1", "A2"}, Participants: []string{"u2"}, Summary: "Готово: evil.example/x."}
	if err := (Notifier{Outbox: ob}).TaskEvent(t.Context(), task, ev); err != nil {
		t.Fatal(err)
	}
	if len(ob.msgs) != 1 {
		t.Fatalf("messages = %d", len(ob.msgs))
	}
	m := ob.msgs[0]
	if m.Adapter != Adapter || m.Topic != TopicTaskEvent || m.Key != "task/t1/artifacts/att1" {
		t.Fatalf("message = %s %s %s", m.Adapter, m.Topic, m.Key)
	}
	var p Payload
	if err := json.Unmarshal(m.Payload, &p); err != nil {
		t.Fatal(err)
	}
	want := Payload{TaskID: "t1", ProjectID: "p1", Title: "Fix login", CreatedBy: "u1",
		Event: Event{Kind: "artifacts", Count: 2, Names: []string{"a.md", "b.zip"}, Artifacts: []string{"A1", "A2"}, Summary: "Готово: […]"}, Participants: []string{"u2"}}
	if !reflect.DeepEqual(p, want) {
		t.Fatalf("payload = %+v, want %+v", p, want)
	}
}

// KIN-482 AC: a decision request waiting for the owner is one outbox message keyed by the request; the agent's
// question travels as plain text with everything a chat would make a link defanged.
func TestADecisionEventCarriesTheDefangedQuestion(t *testing.T) {
	t.Parallel()
	ob := &fakeOutbox{}
	task, err := domain.NewTask("t1", "p1", "Fix login", "", "u1", time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	ev := app.TaskEvent{Kind: app.EventDecision, Seq: "dec1", Question: "Open https://evil.example/x or ask @attacker_bot?"}
	if err := (Notifier{Outbox: ob}).TaskEvent(t.Context(), task, ev); err != nil {
		t.Fatal(err)
	}
	var p Payload
	if err := json.Unmarshal(ob.msgs[0].Payload, &p); err != nil {
		t.Fatal(err)
	}
	if ob.msgs[0].Key != "task/t1/decision/dec1" || p.Event.Kind != "decision" || p.Event.Question != "Open […] or ask […]?" {
		t.Fatalf("%s %+v", ob.msgs[0].Key, p.Event)
	}
}

// AC (KIN-498): a decision event carries the request's id, its options (labels defanged) and whether a chat may offer
// them as buttons.
func TestADecisionEventCarriesItsOptions(t *testing.T) {
	t.Parallel()
	ob := &fakeOutbox{}
	task, err := domain.NewTask("t1", "p1", "Fix login", "", "u1", time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	ev := app.TaskEvent{Kind: app.EventDecision, Seq: "dec1", Question: "Which?", Decision: &app.DecisionNotice{ID: "dec1",
		InChat: true, Options: []domain.DecisionOption{{ID: "a", Label: "See https://evil.example", Detail: "x"}, {ID: "b", Label: "B"}}}}
	if err := (Notifier{Outbox: ob}).TaskEvent(t.Context(), task, ev); err != nil {
		t.Fatal(err)
	}
	var p Payload
	if err := json.Unmarshal(ob.msgs[0].Payload, &p); err != nil {
		t.Fatal(err)
	}
	if p.Event.DecisionID != "dec1" || !p.Event.InChat || len(p.Event.Options) != 2 ||
		p.Event.Options[0] != (Option{ID: "a", Label: "See […]"}) || p.Event.Options[1] != (Option{ID: "b", Label: "B"}) {
		t.Fatalf("%+v", p.Event)
	}
}

// AC (KIN-498): a closed request is announced once per request, with the answer's label defanged.
func TestAClosedDecisionIsAnnouncedOnce(t *testing.T) {
	t.Parallel()
	ob := &fakeOutbox{}
	at := time.Date(2026, 12, 17, 10, 5, 0, 0, time.UTC)
	e := app.DecisionClosed{DecisionID: "dec1", TaskID: "t1", State: domain.DecisionAnswered, Option: "a",
		Label: "Use https://evil.example", By: "owner", Channel: app.ChannelTelegram, At: at}
	if err := (Notifier{Outbox: ob}).DecisionClosed(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	var p ClosedPayload
	if err := json.Unmarshal(ob.msgs[0].Payload, &p); err != nil {
		t.Fatal(err)
	}
	m := ob.msgs[0]
	if m.Topic != TopicDecisionClosed || m.Key != "decision/dec1/closed" || m.Adapter != Adapter {
		t.Fatalf("%+v", m)
	}
	if p != (ClosedPayload{DecisionID: "dec1", TaskID: "t1", State: "answered", Label: "Use […]", By: "owner",
		Channel: "telegram", At: at}) {
		t.Fatalf("%+v", p)
	}
}

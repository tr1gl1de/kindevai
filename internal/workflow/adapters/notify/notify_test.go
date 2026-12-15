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

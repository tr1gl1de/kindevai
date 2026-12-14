package notify

import (
	"context"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
)

type fakeOutbox struct{ msgs []messaging.Message }

func (f *fakeOutbox) Enqueue(_ context.Context, m messaging.Message) error {
	f.msgs = append(f.msgs, m)
	return nil
}

// KIN-249: one outbox message per blocker, keyed by it, with ids, keys and the title.
func TestCardBlockedEnqueuesOneKeyedEvent(t *testing.T) {
	t.Parallel()
	ob := &fakeOutbox{}
	if err := (Notifier{Outbox: ob}).CardBlocked(t.Context(), app.CardBlocked{ID: "dependency/c4/c9/1", ProjectID: "p1",
		CardID: "c4", CardKey: "PAY-4", Title: "Refunds", BlockedBy: "PAY-9", BlockedByID: "c9", People: []string{"u1"},
		Actor: "u2"}); err != nil {
		t.Fatal(err)
	}
	want := `{"cardId":"c4","cardKey":"PAY-4","title":"Refunds","projectId":"p1","blockedBy":"PAY-9","blockedById":"c9","people":["u1"],"actor":"u2"}`
	if len(ob.msgs) != 1 || ob.msgs[0].Adapter != Adapter || ob.msgs[0].Topic != TopicCardBlocked ||
		ob.msgs[0].Key != "card/dependency/c4/c9/1" || string(ob.msgs[0].Payload) != want {
		t.Fatalf("messages = %+v", ob.msgs)
	}
}

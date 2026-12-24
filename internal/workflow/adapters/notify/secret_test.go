package notify

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// checkedOutbox stores through the real outbox (which refuses credential-shaped payloads) and keeps what it took.
type checkedOutbox struct {
	*messaging.Outbox
	msgs []messaging.Message
}

func (c *checkedOutbox) Enqueue(ctx context.Context, m messaging.Message) error {
	if err := c.Outbox.Enqueue(ctx, m); err != nil {
		return err
	}
	c.msgs = append(c.msgs, m)
	return nil
}

// KIN-635: free text shaped like a credential is queued masked; refusing it rolled back the task's transition.
func TestCredentialShapedTextDoesNotStopANotification(t *testing.T) {
	t.Parallel()
	ob := &checkedOutbox{Outbox: messaging.NewOutbox(dbtest.Open(t), messaging.Config{})}
	n := Notifier{Outbox: ob}
	task, err := domain.NewTask("t1", "p1", "Remove token=abc from URL", "", "u1", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	ev := app.TaskEvent{Kind: app.EventDecision, Seq: "d1", Question: "Keep password=hunter2?", Summary: "Fixed api_key:XYZ",
		Names: []string{"token=abc.log"}, Decision: &app.DecisionNotice{ID: "d1",
			Options: []domain.DecisionOption{{ID: "a", Label: "Set secret=abc"}}}}
	if err := n.TaskEvent(t.Context(), task, ev); err != nil {
		t.Fatal(err)
	}
	if err := n.DecisionClosed(t.Context(), app.DecisionClosed{DecisionID: "d1", TaskID: "t1", Label: "Set secret=abc"}); err != nil {
		t.Fatal(err)
	}
	var p Payload
	if err := json.Unmarshal(ob.msgs[0].Payload, &p); err != nil {
		t.Fatal(err)
	}
	var closed ClosedPayload
	if err := json.Unmarshal(ob.msgs[1].Payload, &closed); err != nil {
		t.Fatal(err)
	}
	for got, want := range map[string]string{
		p.Title:                  "Remove token=[redacted] from URL",
		p.Event.Question:         "Keep password=[redacted]",
		p.Event.Summary:          "Fixed api_key:[redacted]",
		p.Event.Names[0]:         "token=[redacted]",
		p.Event.Options[0].Label: "Set secret=[redacted]",
		closed.Label:             "Set secret=[redacted]",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if ev.Names[0] != "token=abc.log" {
		t.Errorf("the caller's names were changed: %q", ev.Names)
	}
}

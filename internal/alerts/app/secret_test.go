package app_test

import (
	"context"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// checkedOutbox stores through the real outbox (which refuses credential-shaped payloads), then in the fake.
type checkedOutbox struct {
	real *messaging.Outbox
	*outbox
}

func (c checkedOutbox) Enqueue(ctx context.Context, m messaging.Message) error {
	if err := c.real.Enqueue(ctx, m); err != nil {
		return err
	}
	return c.outbox.Enqueue(ctx, m)
}

// KIN-635: every Telegram message built from free text (a task title, a file name, an alert's subject) is queued
// masked, never refused.
func TestCredentialShapedTextIsSentMasked(t *testing.T) {
	t.Parallel()
	f := newFixture()
	ctx := t.Context()
	f.svc.Outbox = checkedOutbox{real: messaging.NewOutbox(dbtest.Open(t), messaging.Config{}), outbox: f.out}
	f.svc.People = fakePeople{owners: []string{"owner"}, chats: map[string]int64{"owner": 100}}
	f.svc.Artifacts = catalog{"A1": {ID: "A1", Name: "token=abc.log", Size: 10},
		"BIG": {ID: "BIG", Name: "secret=abc.zip", Size: domain.MaxDocumentBytes + 1}}

	e := artifactsEvent("1", "A1", "BIG")
	e.Title = "Remove token=abc from URL"
	if err := f.svc.NotifyTaskEvent(ctx, e); err != nil {
		t.Fatal(err)
	}
	if n := f.flushAfterWindow(t); n != 1 {
		t.Fatalf("sent %d", n)
	}
	o := runnerDown(domain.SeverityWarning)
	o.Subject = "password=hunter2"
	if err := f.svc.Raise(ctx, "e1", o); err != nil {
		t.Fatal(err)
	}
	all := f.out.all()
	if len(all) != 4 { // the grouped message, the album, the big file's link, the alert
		t.Fatalf("messages = %+v", all)
	}
	for _, m := range all {
		body := string(m.Payload)
		if strings.Contains(body, "=abc") || strings.Contains(body, "hunter2") || !strings.Contains(body, "[redacted]") {
			t.Errorf("payload = %s", body)
		}
	}
}

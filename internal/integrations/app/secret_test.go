package app_test

import (
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// outboxAccepts fails for a message the real outbox would refuse (it rejects credential-shaped payloads).
func outboxAccepts(t *testing.T, msgs []messaging.Message) {
	t.Helper()
	o := messaging.NewOutbox(dbtest.Open(t), messaging.Config{})
	for _, m := range msgs {
		if err := o.Enqueue(t.Context(), m); err != nil {
			t.Errorf("%s: %v", m.Topic, err)
		}
		if body := string(m.Payload); strings.Contains(body, "hunter2") || strings.Contains(body, "=abc") {
			t.Errorf("%s: %s", m.Topic, body)
		}
	}
}

// KIN-635: a write-back built from the agent's words is queued masked; a refusal rolled back the task change.
func TestCredentialShapedWriteBackIsQueuedMasked(t *testing.T) {
	t.Parallel()
	s, _, _, q := issueSync(ytConn{})
	ctx := t.Context()
	if err := s.Comment(ctx, "k1", "t1", "p1", "KIN-7", "Plan:\n- drop password=hunter2 from logs"); err != nil {
		t.Fatal(err)
	}
	if err := s.Article(ctx, "k2", "t1", "p1", "KIN-7", "KIN-A-19", "Remove token=abc", "Set `token=abc` here.\n"); err != nil {
		t.Fatal(err)
	}
	if len(q.msgs) != 2 {
		t.Fatalf("messages = %+v", q.msgs)
	}
	outboxAccepts(t, q.msgs)
}

// KIN-635: the same for the issue requested for an alert's analysis.
func TestCredentialShapedIssueRequestIsQueuedMasked(t *testing.T) {
	t.Parallel()
	w, _, _, q := writer()
	r := req()
	r.Summary, r.Description = "Analyze alert: token=abc", "Runner password=hunter2 failed.\n\n"+r.Marker
	if err := w.RequestIssue(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	outboxAccepts(t, q.msgs)
}

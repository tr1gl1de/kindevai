package messaging_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// KIN-630: a coalesced topic (each message redoes the whole job) keeps one dead message per cause and closes them
// when the job works again.
func TestOutboxCoalescedTopicKeepsOneDeadMessagePerCause(t *testing.T) {
	t.Parallel()
	d, _ := newDB(t)
	c := newClock()
	o := messaging.NewOutbox(d, config(c))
	var cause error
	o.Handle("github.sync", func(context.Context, messaging.Delivery) error { return cause })
	o.Handle("github.delete", func(context.Context, messaging.Delivery) error { return cause })
	send := func(topic, key string, err error) []messaging.DeadMessage {
		t.Helper()
		cause = err
		if e := o.Enqueue(t.Context(), messaging.Message{Adapter: "github", Topic: topic, Key: key, Payload: []byte(`{}`)}); e != nil {
			t.Fatal(e)
		}
		c.Advance(5 * time.Minute)
		return deadAfterPoll(t, o)
	}
	refused := messaging.Permanent(errors.New("refused"))
	other := messaging.Permanent(errors.New("another cause"))

	// Messages that piled up before the topic was coalesced merge too.
	send("github.sync", "old-1", refused)
	if dead := send("github.sync", "old-2", refused); len(dead) != 2 {
		t.Fatalf("without coalescing: %+v", dead)
	}
	// The topic says what of an error is its cause: here all but the waiting time.
	o.Coalesce("github.sync", func(text string) string { s, _, _ := strings.Cut(text, ", retry in "); return s })

	first := send("github.sync", "s1", refused)
	if len(first) != 1 || first[0].Key != "old-1" || first[0].Attempts != 3 || // the two old ones by their attempts, this one as 1 !first[0].UpdatedAt.Equal(c.Now()) ||
		!first[0].UpdatedAt.After(first[0].CreatedAt) {
		t.Fatalf("one record with the count and the last time: %+v", first)
	}
	// The same cause in other words is the same record, which shows the newest text.
	late := send("github.sync", "s1b", messaging.Permanent(errors.New("refused, retry in 3000s")))
	if len(late) != 1 || late[0].Attempts != 4 || late[0].LastError != "refused, retry in 3000s" {
		t.Fatalf("another wait: %+v", late)
	}
	if dead := send("github.sync", "s2", other); len(dead) != 2 {
		t.Fatalf("a different cause stays its own record: %+v", dead)
	}
	send("github.delete", "d1", refused)
	if dead := send("github.delete", "d2", refused); len(dead) != 4 {
		t.Fatalf("another kind of job is not merged: %+v", dead)
	}

	dead := send("github.sync", "ok", nil)
	if len(dead) != 2 || dead[0].Topic != "github.delete" || dead[1].Topic != "github.delete" {
		t.Fatalf("a success closes the topic's records and no others: %+v", dead)
	}
	if n := count(t, d, "SELECT count(*) FROM outbox_events WHERE topic = 'github.sync' AND status <> 'done'"); n != 0 {
		t.Fatalf("%d sync messages left open", n)
	}
	if dead := send("github.sync", "s3", refused); len(dead) != 3 {
		t.Fatalf("a problem that comes back is a new record: %+v", dead)
	}
}

// A sync that was retried before it failed for good is one failure, not one per attempt.
func TestOutboxCoalescedCountIsFailedMessagesNotAttempts(t *testing.T) {
	t.Parallel()
	d, _ := newDB(t)
	c := newClock()
	o := messaging.NewOutbox(d, config(c))
	o.Handle("github.sync", func(context.Context, messaging.Delivery) error { return errors.New("unavailable") })
	o.Coalesce("github.sync", func(text string) string { return text })
	var dead []messaging.DeadMessage
	for _, key := range []string{"s1", "s2"} {
		if err := o.Enqueue(t.Context(), messaging.Message{Adapter: "github", Topic: "github.sync", Key: key, Payload: []byte(`{}`)}); err != nil {
			t.Fatal(err)
		}
		for range (messaging.Config{}).WithDefaults().MaxAttempts {
			c.Advance(24 * time.Hour)
			dead = deadAfterPoll(t, o)
		}
	}
	if len(dead) != 1 || dead[0].Attempts != 2 {
		t.Fatalf("two failed syncs: %+v", dead)
	}
}

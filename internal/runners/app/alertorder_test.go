package app

import (
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// orderingKeys is the ordering key of each queued message, by topic.
func (o *memOutbox) orderingKeys() (topics, keys []string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, m := range o.msgs {
		topics, keys = append(topics, m.Topic), append(keys, m.OrderingKey)
	}
	return topics, keys
}

// KIN-635: a raise and its recovery are delivered in the order they were queued.
// Unordered, the recovery could run first, find nothing and leave the alert open.
func TestRaiseAndRecoveryOfARunnerAreDeliveredInOrder(t *testing.T) {
	t.Parallel()
	f := newTelFixture(t)
	r := f.approved(t, keyA)
	step := func(avail int64) {
		t.Helper()
		f.clock.add(time.Minute)
		if err := f.tel.Heartbeat(t.Context(), r.ID, "s1"); err != nil {
			t.Fatal(err)
		}
		if err := f.tel.Storage(t.Context(), r.ID, "s1", []domain.Volume{volume(t, domain.RoleWorkspaces, 100*gib, avail*gib, f.clock.Now())}); err != nil {
			t.Fatal(err)
		}
	}
	step(12) // storage rises
	f.clock.add(time.Minute)
	if err := f.tel.Sweep(t.Context()); err != nil { // unreachable
		t.Fatal(err)
	}
	step(50) // recovered, both

	topics, keys := f.outbox.orderingKeys()
	want := map[string]string{
		TopicStorageLevel:      "storage/" + r.ID + "/" + domain.RoleWorkspaces,
		TopicStorageRecovered:  "storage/" + r.ID + "/" + domain.RoleWorkspaces,
		TopicRunnerUnreachable: "runner/" + r.ID,
		TopicRunnerRecovered:   "runner/" + r.ID,
	}
	if len(topics) != len(want) {
		t.Fatalf("messages = %v", topics)
	}
	for i, topic := range topics {
		if keys[i] != want[topic] {
			t.Errorf("%s: ordering key %q, want %q", topic, keys[i], want[topic])
		}
	}
}

package app_test

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/network/app"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-635: a runner's egress raise and its "check passed" are delivered in order, whichever check queued them: a pass
// run first resolves nothing and leaves the alert open.
func TestEgressRaiseAndPassAreDeliveredInOrder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, ok := range []bool{false, true} { // Test Network
		tt, err := e.svc.RequestTest(t.Context(), ownerP, "r1", "")
		if err != nil {
			t.Fatal(err)
		}
		if err := e.svc.RecordResult(t.Context(), "r1", protocol.NetworkTestResult{TestID: tt.ID, OK: ok, DurationMs: 10}); err != nil {
			t.Fatal(err)
		}
	}
	e.set(t, "r1", "check", "203.0.113.7", false) // the egress address check
	for _, ip := range []string{"198.51.100.1", "203.0.113.7"} {
		e.report(t, "r1", protocol.IPCheckOn, ip)
	}
	var failed, passed int
	for _, m := range e.alert.msgs {
		switch m.Topic {
		case app.TopicEgressCheckFailed:
			failed++
		case app.TopicEgressCheckPassed:
			passed++
		}
		if m.OrderingKey != "runner/r1/egress" {
			t.Errorf("%s %s: ordering key %q", m.Topic, m.Key, m.OrderingKey)
		}
	}
	if failed != 2 || passed < 2 {
		t.Fatalf("alerts = %v", e.alert.topics())
	}
}

package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestHeartbeatUsageIsAdditive: a heartbeat without usage encodes as before, and one with usage decodes into an
// older Control Plane's Heartbeat (which ignores unknown fields).
func TestHeartbeatUsageIsAdditive(t *testing.T) {
	t.Parallel()
	b, err := json.Marshal(Heartbeat{SentAt: "2026-12-07T10:00:00Z"})
	if err != nil || string(b) != `{"sentAt":"2026-12-07T10:00:00Z"}` {
		t.Fatalf("heartbeat = %s, %v", b, err)
	}
	b, err = json.Marshal(Heartbeat{SentAt: "2026-12-07T10:00:00Z", Usage: []UsageSnapshot{{CLI: "codex", Source: "rollout",
		Status: "allowed", ObservedAt: "2026-12-07T09:59:00Z", AgeSeconds: 60,
		Windows: []UsageWindow{{Kind: "five_hour", UsedPercent: 12.5, ResetsAt: "2026-12-07T12:00:00Z", WindowMinutes: 300}}}}})
	if err != nil || !strings.Contains(string(b), `"usage":[{"cli":"codex"`) {
		t.Fatalf("heartbeat = %s, %v", b, err)
	}
	var old struct {
		SentAt string `json:"sentAt"`
	}
	if err := json.Unmarshal(b, &old); err != nil || old.SentAt == "" {
		t.Fatalf("an older Control Plane cannot read it: %v", err)
	}
	var r UsageRefresh
	if err := json.Unmarshal([]byte(`{"cli":"claude"}`), &r); err != nil || r.CLI != "claude" {
		t.Fatalf("refresh = %+v, %v", r, err)
	}
}

package domain

import (
	"math"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

func TestCleanKeepsOnlyKnownShapes(t *testing.T) {
	t.Parallel()
	s, ok := Snapshot{CLI: "claude", Account: "max", Source: SourceStream, Status: "allowed", ObservedAt: t0,
		Windows: []Window{
			{Kind: "five_hour", UsedPercent: 68, ResetsAt: t0.Add(time.Hour)},
			{Kind: "five_hour", UsedPercent: 1},       // duplicate kind: the first wins
			{Kind: "Bad Kind!", UsedPercent: 5},       // not a kind: dropped
			{Kind: "seven_day", UsedPercent: 140},     // clamped
			{Kind: "seven_day_opus", UsedPercent: -3}, // clamped
			{Kind: "nan", UsedPercent: math.NaN()},    // dropped
			{Kind: "inf", UsedPercent: math.Inf(1)},   // dropped
		}}.Clean()
	if !ok {
		t.Fatal("a valid snapshot was refused")
	}
	if len(s.Windows) != 3 || s.Windows[0].UsedPercent != 68 || s.Windows[1].UsedPercent != 100 || s.Windows[2].UsedPercent != 0 {
		t.Fatalf("windows = %+v", s.Windows)
	}
	for _, bad := range []Snapshot{
		{CLI: "gemini", Source: SourceStream, ObservedAt: t0, Windows: []Window{{Kind: "x"}}},
		{CLI: "claude", Source: "header", ObservedAt: t0, Windows: []Window{{Kind: "x"}}},
		{CLI: "claude", Source: SourceStream, Windows: []Window{{Kind: "x"}}},
		{CLI: "claude", Source: SourceStream, ObservedAt: t0},
	} {
		if _, ok := bad.Clean(); ok {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// TestCleanNeverKeepsSecrets: an account label that looks like an email or a token, or an unknown status, is
// dropped; the snapshot has no other free-text field.
func TestCleanNeverKeepsSecrets(t *testing.T) {
	t.Parallel()
	for _, acc := range []string{"owner@example.com", "sk-ant-oat01-" + strings.Repeat("A", 40), "a b\nc", strings.Repeat("p", 33)} {
		s, ok := Snapshot{CLI: "codex", Account: acc, Status: "Bearer xyz", Source: SourceRollout, ObservedAt: t0,
			Windows: []Window{{Kind: "five_hour", UsedPercent: 1}}}.Clean()
		if !ok || s.Account != "" || s.Status != StatusAllowed {
			t.Errorf("account %q: got %+v", acc, s)
		}
	}
	s, _ := Snapshot{CLI: "codex", Account: "plus", Source: SourceRollout, ObservedAt: t0,
		Windows: []Window{{Kind: "five_hour", UsedPercent: 1}}}.Clean()
	if s.Account != "plus" {
		t.Errorf("plan label dropped: %+v", s)
	}
}

func TestCleanDerivesStatus(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		status string
		used   float64
		want   string
	}{
		{"", 40, StatusAllowed}, {"", 100, StatusRejected}, {"allowed_warning", 85, StatusWarning},
		{"rejected", 100, StatusRejected}, {"allowed", 100, StatusRejected},
	} {
		s, _ := Snapshot{CLI: "claude", Status: c.status, Source: SourceProbe, ObservedAt: t0,
			Windows: []Window{{Kind: "five_hour", UsedPercent: c.used}}}.Clean()
		if s.Status != c.want {
			t.Errorf("%q at %v%%: status %q, want %q", c.status, c.used, s.Status, c.want)
		}
	}
}

// TestMerge: a newer observation replaces windows of its kinds and keeps the others until they reset.
func TestMerge(t *testing.T) {
	t.Parallel()
	old := Snapshot{CLI: "claude", Account: "max", Status: StatusAllowed, Source: SourceProbe, ObservedAt: t0, Windows: []Window{
		{Kind: "five_hour", UsedPercent: 10, ResetsAt: t0.Add(time.Hour)},
		{Kind: "seven_day", UsedPercent: 20, ResetsAt: t0.Add(48 * time.Hour)},
		{Kind: "seven_day_opus", UsedPercent: 30, ResetsAt: t0.Add(30 * time.Minute)},
	}}
	now := t0.Add(40 * time.Minute)
	got := Merge(old, Snapshot{CLI: "claude", Status: StatusWarning, Source: SourceStream, ObservedAt: now,
		Windows: []Window{{Kind: "five_hour", UsedPercent: 81, ResetsAt: t0.Add(time.Hour)}}}, now)
	if got.Source != SourceStream || !got.ObservedAt.Equal(now) || got.Account != "max" || got.Status != StatusWarning {
		t.Fatalf("merged = %+v", got)
	}
	want := map[string]float64{"five_hour": 81, "seven_day": 20}
	if len(got.Windows) != len(want) {
		t.Fatalf("windows = %+v", got.Windows)
	}
	for _, w := range got.Windows {
		if want[w.Kind] != w.UsedPercent {
			t.Errorf("window %+v", w)
		}
	}
	// An observation older than what is known never replaces it.
	if g := Merge(got, Snapshot{CLI: "claude", Source: SourceRollout, ObservedAt: t0,
		Windows: []Window{{Kind: "five_hour", UsedPercent: 1}}}, now); g.Windows[0].UsedPercent != 81 {
		t.Errorf("an older observation won: %+v", g)
	}
}

// TestMergeKeepsAFullWindowRejected: a newer observation of another window does not lift a full one that has not
// reset.
func TestMergeKeepsAFullWindowRejected(t *testing.T) {
	t.Parallel()
	old := Snapshot{CLI: "claude", Status: StatusRejected, Source: SourceStream, ObservedAt: t0,
		Windows: []Window{{Kind: "seven_day", UsedPercent: 100, ResetsAt: t0.Add(48 * time.Hour)}}}
	got := Merge(old, Snapshot{CLI: "claude", Status: StatusAllowed, Source: SourceStream, ObservedAt: t0.Add(time.Minute),
		Windows: []Window{{Kind: "five_hour", UsedPercent: 10}}}, t0.Add(time.Minute))
	if got.Status != StatusRejected {
		t.Fatalf("status %q", got.Status)
	}
}

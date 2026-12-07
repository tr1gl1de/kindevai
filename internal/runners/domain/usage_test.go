package domain

import (
	"errors"
	"math"
	"strconv"
	"testing"
	"time"
)

var usageNow = time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)

func at(d time.Duration) *time.Time { t := usageNow.Add(d); return &t }

func snap(t *testing.T, status string, age time.Duration, ws ...UsageWindow) UsageSnapshot {
	t.Helper()
	s, err := NewUsageSnapshot("r1", "claude", "", ws, status, "stream", int64(age/time.Second), usageNow)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestNewUsageSnapshotValidatesAndStampsObservedAtOnTheControlPlaneClock(t *testing.T) {
	t.Parallel()
	s, err := NewUsageSnapshot("r1", "codex", "plus", []UsageWindow{{Kind: "five_hour", UsedPercent: 140, ResetsAt: at(time.Hour)}},
		UsageAllowed, "rollout", 90, usageNow)
	if err != nil {
		t.Fatal(err)
	}
	if !s.ObservedAt.Equal(usageNow.Add(-90*time.Second)) || s.Windows[0].UsedPercent != 100 {
		t.Fatalf("snapshot = %+v", s)
	}
	bad := []struct {
		name    string
		cli     string
		account string
		status  string
		source  string
		ws      []UsageWindow
	}{
		{"unknown cli", "gemini", "", UsageAllowed, "stream", nil},
		{"email account", "claude", "a@b.c", UsageAllowed, "stream", nil},
		{"unknown status", "claude", "", "maybe", "stream", nil},
		{"unknown source", "claude", "", UsageAllowed, "api", nil},
		{"bad kind", "claude", "", UsageAllowed, "stream", []UsageWindow{{Kind: "Five Hour"}}},
		{"negative percent", "claude", "", UsageAllowed, "stream", []UsageWindow{{Kind: "x", UsedPercent: -1}}},
		{"nan percent", "claude", "", UsageAllowed, "stream", []UsageWindow{{Kind: "x", UsedPercent: math.NaN()}}},
		{"duplicate window", "claude", "", UsageAllowed, "stream", []UsageWindow{{Kind: "x"}, {Kind: "x"}}},
		{"too many windows", "claude", "", UsageAllowed, "stream", make([]UsageWindow, MaxUsageWindows+1)},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := NewUsageSnapshot("r1", tc.cli, tc.account, tc.ws, tc.status, tc.source, 0, usageNow)
			var ve *ValidationError
			if !errors.As(err, &ve) {
				t.Fatalf("err = %v, want a validation error", err)
			}
		})
	}
}

func TestUsageSnapshotStaleAfterThirtyMinutes(t *testing.T) {
	t.Parallel()
	if snap(t, UsageAllowed, 30*time.Minute).Stale(usageNow) {
		t.Fatal("30 min old snapshot is stale")
	}
	if !snap(t, UsageAllowed, 31*time.Minute).Stale(usageNow) {
		t.Fatal("31 min old snapshot is not stale")
	}
}

func TestUsageSnapshotHighAndFull(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		s         UsageSnapshot
		high      bool
		holdUntil *time.Time
	}{
		{"low", snap(t, UsageAllowed, 0, UsageWindow{Kind: "five_hour", UsedPercent: 50, ResetsAt: at(time.Hour)}), false, nil},
		{"90% ranks lower", snap(t, UsageAllowed, 0, UsageWindow{Kind: "five_hour", UsedPercent: 90, ResetsAt: at(time.Hour)}), true, nil},
		{"100% holds until reset", snap(t, UsageAllowed, 0, UsageWindow{Kind: "five_hour", UsedPercent: 100, ResetsAt: at(time.Hour)},
			UsageWindow{Kind: "seven_day", UsedPercent: 100, ResetsAt: at(48 * time.Hour)}), true, at(48 * time.Hour)},
		{"100% without reset time never holds", snap(t, UsageAllowed, 0, UsageWindow{Kind: "five_hour", UsedPercent: 100}), true, nil},
		{"rejected holds on the fullest window", snap(t, UsageRejected, 0, UsageWindow{Kind: "five_hour", UsedPercent: 70, ResetsAt: at(time.Hour)},
			UsageWindow{Kind: "seven_day", UsedPercent: 40, ResetsAt: at(72 * time.Hour)}), true, at(time.Hour)},
		{"past reset is unknown, not full", snap(t, UsageAllowed, 0, UsageWindow{Kind: "five_hour", UsedPercent: 100, ResetsAt: at(-time.Minute)}), false, nil},
		{"stale never ranks or holds", snap(t, UsageRejected, time.Hour, UsageWindow{Kind: "five_hour", UsedPercent: 100, ResetsAt: at(time.Hour)}), false, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.s.High(usageNow); got != tc.high {
				t.Fatalf("High = %v", got)
			}
			until, ok := tc.s.HoldUntil(usageNow)
			if ok != (tc.holdUntil != nil) || ok && !until.Equal(*tc.holdUntil) {
				t.Fatalf("HoldUntil = %v, %v", until, ok)
			}
		})
	}
}

func TestNextUsageMarks(t *testing.T) {
	t.Parallel()
	reset := usageNow.Add(time.Hour)
	full := UsageMark{Level: UsageMarkFull, Window: "five_hour", ResetsAt: reset}
	high := UsageMark{Level: UsageMarkHigh, Window: "five_hour", ResetsAt: reset}
	at100 := snap(t, UsageAllowed, 0, UsageWindow{Kind: "five_hour", UsedPercent: 100, ResetsAt: &reset})
	at95 := snap(t, UsageAllowed, 0, UsageWindow{Kind: "five_hour", UsedPercent: 95, ResetsAt: &reset})

	m := NextUsageMarks(nil, &at100, usageNow, false)
	if len(m.Raise) != 1 || m.Raise[0] != full || len(m.Resolve) != 0 {
		t.Fatalf("first hit = %+v", m)
	}
	if m := NextUsageMarks([]UsageMark{full}, &at100, usageNow, false); len(m.Raise)+len(m.Resolve) != 0 || len(m.Keep) != 1 {
		t.Fatalf("repeat hit raised again: %+v", m)
	}
	if m := NextUsageMarks(nil, &at95, usageNow, false); len(m.Raise) != 0 {
		t.Fatalf("95%% raised without the notice: %+v", m)
	}
	if m := NextUsageMarks(nil, &at95, usageNow, true); len(m.Raise) != 1 || m.Raise[0] != high {
		t.Fatalf("95%% with the notice = %+v", m)
	}
	if m := NextUsageMarks([]UsageMark{high}, &at100, usageNow, true); len(m.Raise) != 1 || m.Raise[0] != full ||
		len(m.Resolve) != 1 || m.Resolve[0] != high {
		t.Fatalf("high → full = %+v", m)
	}
	// A sweep resolves marks only once their window reset.
	if m := NextUsageMarks([]UsageMark{full}, nil, usageNow, false); len(m.Resolve) != 0 || len(m.Keep) != 1 {
		t.Fatalf("sweep before reset = %+v", m)
	}
	if m := NextUsageMarks([]UsageMark{full}, nil, reset, false); len(m.Resolve) != 1 || len(m.Keep) != 0 {
		t.Fatalf("sweep after reset = %+v", m)
	}
	// A stale snapshot raises nothing and keeps the open marks.
	stale := snap(t, UsageRejected, time.Hour, UsageWindow{Kind: "seven_day", UsedPercent: 100, ResetsAt: at(9 * time.Hour)})
	if m := NextUsageMarks([]UsageMark{full}, &stale, usageNow, false); len(m.Raise) != 0 || len(m.Keep) != 1 {
		t.Fatalf("stale = %+v", m)
	}
	if k := full.DedupKey("r1", "claude"); k != "cli-usage/r1/claude/five_hour/"+strconv.FormatInt(reset.Unix(), 10) {
		t.Fatalf("dedup key = %q", k)
	}
}

// Review: a reset time further ahead than the window can last is unknown, so it never holds the CLI.
func TestImplausibleResetTimeIsUnknown(t *testing.T) {
	t.Parallel()
	far := usageNow.AddDate(10, 0, 0)
	week := usageNow.Add(6 * 24 * time.Hour)
	s := snap(t, UsageRejected, 0, UsageWindow{Kind: "five_hour", UsedPercent: 100, ResetsAt: &far},
		UsageWindow{Kind: "short", UsedPercent: 100, ResetsAt: &week, WindowMinutes: 300},
		UsageWindow{Kind: "seven_day", UsedPercent: 100, ResetsAt: &week, WindowMinutes: 10080})
	if s.Windows[0].ResetsAt != nil || s.Windows[1].ResetsAt != nil || s.Windows[2].ResetsAt == nil {
		t.Fatalf("windows = %+v", s.Windows)
	}
	if until, ok := s.HoldUntil(usageNow); !ok || !until.Equal(week) {
		t.Fatalf("HoldUntil = %v, %v", until, ok)
	}
}

// Review: a reset time that jitters by seconds between snapshots keeps the open alert instead of raising again.
func TestJitteringResetKeepsTheOpenMark(t *testing.T) {
	t.Parallel()
	reset := usageNow.Add(time.Hour)
	open := UsageMark{Level: UsageMarkFull, Window: "five_hour", ResetsAt: reset}
	moved := reset.Add(37 * time.Second)
	s := snap(t, UsageAllowed, 0, UsageWindow{Kind: "five_hour", UsedPercent: 100, ResetsAt: &moved})
	if m := NextUsageMarks([]UsageMark{open}, &s, usageNow, false); len(m.Raise)+len(m.Resolve) != 0 || len(m.Keep) != 1 || m.Keep[0] != open {
		t.Fatalf("jitter = %+v", m)
	}
	later := reset.Add(time.Hour)
	s = snap(t, UsageAllowed, 0, UsageWindow{Kind: "five_hour", UsedPercent: 100, ResetsAt: &later})
	if m := NextUsageMarks([]UsageMark{open}, &s, usageNow, false); len(m.Raise) != 1 || len(m.Resolve) != 1 {
		t.Fatalf("a new window period = %+v", m)
	}
}

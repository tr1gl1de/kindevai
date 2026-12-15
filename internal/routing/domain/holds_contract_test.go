package domain

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata/")

// KIN-408: how long a hold lasts, which the Agents page measures the time left against, is pinned by
// testdata/hold_windows.golden.json, read by web/src/features/agents/holds.contract.test.ts. The windows come from
// NextHold itself. Change NextHold, the golden (go test -update) and web/src/features/agents/holds.ts together.
func TestHoldWindowsContract(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	mins := func(h Hold) int { return int(h.Until.Sub(now) / time.Minute) }
	rate := NextHold(nil, CauseRateLimit, time.Time{}, now, MaxHold)
	var backoff []int
	var prev *Hold
	for {
		// Each strike starts after the last hold ended.
		h := NextHold(prev, CauseAuth, time.Time{}, now, MaxHold)
		if h.Parked {
			break
		}
		backoff = append(backoff, mins(h))
		h.Until = now.Add(-time.Second)
		prev = &h
	}
	v := map[string]any{"rateLimitMin": mins(rate), "humanBackoffMin": backoff, "maxHoldMin": int(MaxHold / time.Minute)}
	got, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", "hold_windows.golden.json")
	if *updateGolden {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("hold_windows.golden.json changed (go test -update), and the web windows with it:\n%s", got)
	}
}

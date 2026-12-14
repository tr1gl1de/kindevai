package cliagent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	limits "github.com/tr1gl1de/kindevai/internal/runner/usage/domain"
)

var usageNow = time.Date(2026, 12, 7, 8, 5, 0, 0, time.UTC)

// usageOf replays a recording through a CLI's usage extractor and returns every observation, cleaned.
func usageOf(t *testing.T, agent, file string) []limits.Snapshot {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	extract := UsageExtractor(agent)
	if extract == nil {
		t.Fatalf("no usage extractor for %s", agent)
	}
	var out []limits.Snapshot
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if s, ok := extract(sc.Bytes(), usageNow, limits.SourceStream); ok {
			c, ok := s.Clean()
			if !ok {
				t.Fatalf("extracted an unusable snapshot %+v", s)
			}
			out = append(out, c)
		}
	}
	return out
}

func window(t *testing.T, s limits.Snapshot, kind string) limits.Window {
	t.Helper()
	for _, w := range s.Windows {
		if w.Kind == kind {
			return w
		}
	}
	t.Fatalf("no %s window in %+v", kind, s)
	return limits.Window{}
}

// TestClaudeStreamUsage: Claude Code 2.1.331's stream-json rate_limit_event (recorded) yields the unified windows
// as percentages; the rejected event of a hit limit yields a full window.
func TestClaudeStreamUsage(t *testing.T) {
	t.Parallel()
	got := usageOf(t, "claude", filepath.Join("testdata", "claude", "read.jsonl"))
	if len(got) != 1 || got[0].CLI != "claude" || got[0].Status != limits.StatusAllowed || got[0].Source != limits.SourceStream {
		t.Fatalf("read.jsonl → %+v", got)
	}
	if w := window(t, got[0], "five_hour"); w.UsedPercent != 68 || !w.ResetsAt.Equal(time.Unix(1795575600, 0)) {
		t.Errorf("five_hour = %+v", w)
	}
	if w := window(t, got[0], "seven_day"); w.UsedPercent != 26 || !w.ResetsAt.Equal(time.Unix(1796043600, 0)) {
		t.Errorf("seven_day = %+v", w)
	}
	got = usageOf(t, "claude", filepath.Join("testdata", "claude", "rate-limit.jsonl"))
	if len(got) != 1 || got[0].Status != limits.StatusRejected || window(t, got[0], "five_hour").UsedPercent != 100 {
		t.Fatalf("rate-limit.jsonl → %+v", got)
	}
}

// TestClaudeUsageReport: the zero-token `claude -p /usage` of Claude Code 2.1.337 (recorded, redacted) reports the
// session window, the weekly window and a weekly window per model.
func TestClaudeUsageReport(t *testing.T) {
	t.Parallel()
	got := usageOf(t, "claude", filepath.Join("testdata", "usage", "claude-usage-2.1.337.jsonl"))
	if len(got) != 1 {
		t.Fatalf("got %+v", got)
	}
	s := got[0]
	if w := window(t, s, "five_hour"); w.UsedPercent != 35 || !w.ResetsAt.Equal(time.Date(2026, 12, 7, 1, 9, 59, 668106000, time.UTC)) {
		t.Errorf("five_hour = %+v", w)
	}
	if w := window(t, s, "seven_day"); w.UsedPercent != 12 {
		t.Errorf("seven_day = %+v", w)
	}
	if w := window(t, s, "seven_day_fable"); w.UsedPercent != 0 || w.ResetsAt.IsZero() {
		t.Errorf("seven_day_fable = %+v", w)
	}
	if r := ClaudeUsageReport(mustRead(t, filepath.Join("testdata", "usage", "claude-usage-2.1.337.jsonl"))); !r.ZeroCost {
		t.Errorf("the recorded /usage is not seen as zero-cost: %+v", r)
	}
}

func mustRead(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestCodexUsage: token_count rate limits of `codex exec --json` (msg-wrapped, relative resets) and of the session
// rollout (absolute resets, plan label) map to five_hour/seven_day windows.
func TestCodexRateLimits(t *testing.T) {
	t.Parallel()
	got := usageOf(t, "codex", filepath.Join("testdata", "usage", "codex-exec-token-count.jsonl"))
	if len(got) != 1 {
		t.Fatalf("exec → %+v", got)
	}
	if w := window(t, got[0], "five_hour"); w.UsedPercent != 12 || w.Minutes != 300 || !w.ResetsAt.Equal(usageNow.Add(2*time.Hour)) {
		t.Errorf("five_hour = %+v", w)
	}
	if w := window(t, got[0], "seven_day"); w.UsedPercent != 3.5 || w.Minutes != 10080 {
		t.Errorf("seven_day = %+v", w)
	}
	got = usageOf(t, "codex", filepath.Join("testdata", "usage", "codex-rollout.jsonl"))
	if len(got) != 2 {
		t.Fatalf("rollout → %+v", got)
	}
	last := got[1]
	if last.Account != "plus" || !last.ObservedAt.Equal(time.Date(2026, 12, 7, 8, 1, 2, 0, time.UTC)) ||
		window(t, last, "five_hour").UsedPercent != 41.5 || !window(t, last, "seven_day").ResetsAt.Equal(time.Unix(1797062400, 0)) {
		t.Errorf("rollout last = %+v", last)
	}
	// The recorded Codex streams carry no rate limits.
	for _, f := range []string{"success.jsonl", "rate-limit.jsonl", "auth.jsonl", "plan.jsonl"} {
		if got := usageOf(t, "codex", filepath.Join("testdata", "codex", f)); len(got) != 0 {
			t.Errorf("%s → %+v", f, got)
		}
	}
}

// TestUsageMalformedIgnored: lines that are not usage events, or carry malformed usage, yield nothing.
func TestUsageMalformedIgnored(t *testing.T) {
	t.Parallel()
	for _, agent := range []string{"claude", "codex"} {
		extract := UsageExtractor(agent)
		for _, line := range []string{
			``, `not json`, `{"type":"rate_limit_event"}`, `{"type":"rate_limit_event","rate_limit_info":"x"}`,
			`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"five_hour"}}`,
			`{"type":"rate_limit_event","rate_limit_info":{"unifiedWindows":{"five_hour":{"utilization":"a lot"}}}}`,
			`{"type":"assistant","usage_report":{"rate_limits":{"limits":[{"kind":"session","percent":"x"}]}}}`,
			`{"type":"token_count","rate_limits":{"primary":{"used_percent":"x"}}}`,
			`{"type":"event_msg","payload":{"type":"token_count","rate_limits":null}}`,
			`{"msg":{"type":"token_count","rate_limits":{}}}`,
		} {
			if s, ok := extract([]byte(line), usageNow, limits.SourceStream); ok {
				if _, clean := s.Clean(); clean {
					t.Errorf("%s: %q gave %+v", agent, line, s)
				}
			}
		}
	}
	if UsageExtractor("mock") != nil {
		t.Error("the mock agent has a usage extractor")
	}
}

// TestUsageNeverCarriesSecrets: a fixture full of tokens, cookies, headers and emails yields snapshots whose wire
// form contains none of them.
func TestUsageNeverCarriesSecrets(t *testing.T) {
	t.Parallel()
	var all []limits.Snapshot
	all = append(all, usageOf(t, "claude", filepath.Join("testdata", "usage", "secrets.jsonl"))...)
	all = append(all, usageOf(t, "codex", filepath.Join("testdata", "usage", "secrets.jsonl"))...)
	if len(all) != 3 {
		t.Fatalf("got %d snapshots: %+v", len(all), all)
	}
	b, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"sk-ant", "SECRET", "COOKIE", "@", "Bearer", "sessionKey", "authorization", "owner"} {
		if strings.Contains(string(b), secret) {
			t.Errorf("snapshot contains %q: %s", secret, b)
		}
	}
	if w := window(t, all[0], "five_hour"); w.UsedPercent != 91 || all[0].Status != limits.StatusWarning {
		t.Errorf("claude stream = %+v", all[0])
	}
}

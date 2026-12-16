//go:build unix

package cliagent

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	limits "github.com/tr1gl1de/kindevai/internal/runner/usage/domain"
)

func writeRollout(t *testing.T, sessions, day, name, src string) string {
	t.Helper()
	dir := filepath.Join(sessions, day)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestCodexRolloutRefresh: a refresh reads the newest session rollout's last rate limits (no CLI is run, no
// tokens are spent); CODEX_HOME from the operator's env wins over ~/.codex.
func TestCodexRolloutRefresh(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	sessions := filepath.Join(home, ".codex", "sessions")
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	r := CodexRollout{Home: home, Now: func() time.Time { return now }}
	if _, err := r.Refresh(t.Context()); err == nil {
		t.Fatal("no rollout yet, but a snapshot")
	}
	writeRollout(t, sessions, "2026/12/06", "rollout-2026-12-06T10-00-00-old.jsonl", "testdata/usage/codex-rollout.jsonl")
	writeRollout(t, sessions, "2026/12/07", "rollout-2026-12-07T08-00-00-new.jsonl", "testdata/usage/codex-rollout.jsonl")
	// The newest file has no rate limits yet (a session just started): the one before it counts.
	writeRollout(t, sessions, "2026/12/07", "rollout-2026-12-07T08-30-00-newest.jsonl", "testdata/codex/success.jsonl")
	// A symlink is never followed.
	if err := os.Symlink("/etc/passwd", filepath.Join(sessions, "2026/12/07", "rollout-2026-12-07T09-00-00-link.jsonl")); err != nil {
		t.Fatal(err)
	}
	s, err := r.Refresh(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if s.CLI != "codex" || s.Source != limits.SourceRollout || s.Account != "plus" || len(s.Windows) != 2 ||
		s.Windows[0].UsedPercent != 41.5 || !s.ObservedAt.Equal(time.Date(2026, 12, 7, 8, 1, 2, 0, time.UTC)) {
		t.Fatalf("snapshot %+v", s)
	}

	other := t.TempDir()
	r = CodexRollout{Home: home, Env: []string{"CODEX_HOME=" + other}, Now: func() time.Time { return now }}
	if _, err := r.Refresh(t.Context()); err == nil {
		t.Fatal("CODEX_HOME ignored")
	}
}

func probeFor(t *testing.T, stream string, env ...string) *ClaudeProbe {
	t.Helper()
	f := newFixture(t)
	a := f.adapter(Claude{}, append([]string{"FAKE_STREAM=" + stream}, env...)...)
	return &ClaudeProbe{Adapter: a, Timeout: 10 * time.Second}
}

// TestClaudeProbe: `claude -p /usage` runs with the safe settings, no session persistence and nothing on stdin, in
// an empty directory; its report becomes a probe snapshot.
func TestClaudeProbe(t *testing.T) {
	t.Parallel()
	stream, _ := filepath.Abs("testdata/usage/claude-usage-2.1.337.jsonl")
	p := probeFor(t, stream)
	s, err := p.Refresh(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if s.CLI != "claude" || s.Source != limits.SourceProbe || len(s.Windows) != 3 || s.ObservedAt.IsZero() {
		t.Fatalf("snapshot %+v", s)
	}
	out := p.Adapter.Config.Env[0][len("FAKE_OUT="):]
	argv, _ := os.ReadFile(filepath.Join(out, "argv"))
	want := "-p\n/usage\n--output-format\nstream-json\n--verbose\n--setting-sources\nuser\n--settings\n" + safeSettings(domain.AgentRequest{}, domain.PermissionsSafe) +
		"\n--no-session-persistence\n"
	if string(argv) != want {
		t.Fatalf("argv %q", argv)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "stdin")); len(b) != 0 {
		t.Fatalf("stdin %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "pwd")); !strings.Contains(string(b), "kindev-usage-") {
		t.Fatalf("pwd %q", b)
	}
	if _, err := os.Stat(strings.TrimSpace(string(mustRead(t, filepath.Join(out, "pwd"))))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the probe's directory was left behind: %v", err)
	}
}

// TestClaudeProbeRefusesUnverifiedVersions: an older Claude Code is never asked (it might send /usage to the
// model).
func TestClaudeProbeRefusesUnverifiedVersions(t *testing.T) {
	t.Parallel()
	stream, _ := filepath.Abs("testdata/usage/claude-usage-2.1.337.jsonl")
	p := probeFor(t, stream, "FAKE_VERSION=2.1.331")
	if _, err := p.Refresh(t.Context()); err == nil {
		t.Fatal("an unverified version was probed")
	}
	out := p.Adapter.Config.Env[0][len("FAKE_OUT="):]
	if argv, _ := os.ReadFile(filepath.Join(out, "argv")); string(argv) != "--version\n" {
		t.Fatalf("ran %q", argv)
	}
}

// TestClaudeProbeDisablesItselfWhenItCosts: a /usage that turned out to reach the model (turns, cost or tokens)
// disables the probe for good and yields nothing.
func TestClaudeProbeDisablesItselfWhenItCosts(t *testing.T) {
	t.Parallel()
	b := mustRead(t, "testdata/usage/claude-usage-2.1.337.jsonl")
	costly := strings.Replace(string(b), `"num_turns":0`, `"num_turns":1`, 1)
	stream := filepath.Join(t.TempDir(), "costly.jsonl")
	if err := os.WriteFile(stream, []byte(costly), 0o600); err != nil {
		t.Fatal(err)
	}
	p := probeFor(t, stream)
	if _, err := p.Refresh(t.Context()); err == nil {
		t.Fatal("a costly probe gave a snapshot")
	}
	if err := os.WriteFile(stream, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Refresh(t.Context()); !errors.Is(err, ErrProbeDisabled) {
		t.Fatalf("probe not disabled: %v", err)
	}
}

func TestVersionAtLeast(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		v    string
		want bool
	}{{"2.1.337 (Claude Code)", true}, {"2.1.400 (Claude Code)", true}, {"2.2.0", true}, {"3.0.0", true},
		{"2.1.336 (Claude Code)", false}, {"1.9.999", false}, {"garbage", false}, {"", false}} {
		if got := versionAtLeast(c.v, MinClaudeUsageVersion); got != c.want {
			t.Errorf("%q: %v", c.v, got)
		}
	}
}

// TestCodexRolloutSkipsHugeLines: an oversized line (a big tool output) before the last token_count never hides it.
func TestCodexRolloutSkipsHugeLines(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	p := writeRollout(t, filepath.Join(home, ".codex", "sessions"), "2026/12/07", "rollout-a.jsonl", "testdata/usage/codex-rollout.jsonl")
	b := mustRead(t, "testdata/usage/codex-rollout.jsonl")
	lines := strings.SplitAfter(string(b), "\n")
	huge := `{"type":"response_item","payload":{"text":"` + strings.Repeat("x", 3<<20) + `"}}` + "\n"
	body := strings.Join(lines[:3], "") + huge + lines[3]
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := CodexRollout{Home: home, Now: func() time.Time { return time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC) }}.Refresh(t.Context())
	if err != nil || s.Windows[0].UsedPercent != 41.5 {
		t.Fatalf("snapshot %+v, %v", s, err)
	}
}

// TestClaudeProbeKeepsGoingAfterAnErrorResult: a result that is no local command but spent nothing (logged out)
// is an ordinary failure: the probe stays enabled.
func TestClaudeProbeKeepsGoingAfterAnErrorResult(t *testing.T) {
	t.Parallel()
	stream := filepath.Join(t.TempDir(), "err.jsonl")
	if err := os.WriteFile(stream, []byte(`{"type":"result","subtype":"success","is_error":true,"num_turns":0,"total_cost_usd":0,"result":"Not logged in","usage":{"input_tokens":0,"output_tokens":0}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := probeFor(t, stream)
	for range 2 {
		if _, err := p.Refresh(t.Context()); err == nil || errors.Is(err, ErrProbeDisabled) {
			t.Fatalf("err = %v", err)
		}
	}
}

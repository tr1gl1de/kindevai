//go:build unix

package cliagent

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	limits "github.com/tr1gl1de/kindevai/internal/runner/usage/domain"
)

// Zero-token usage sources (KIN-141): what a cli.usage_refresh reads besides the attempts' output.

// Bounds of the rollout reader.
const (
	rolloutFiles = 5       // newest session files looked at
	rolloutTail  = 4 << 20 // bytes read from the end of each
)

var (
	rolloutYear = regexp.MustCompile(`^[0-9]{4}$`)
	rolloutPart = regexp.MustCompile(`^[0-9]{2}$`)
)

// CodexRollout reads the Codex CLI's last rate limits from its newest session rollout
// ($CODEX_HOME/sessions/YYYY/MM/DD/rollout-*.jsonl, CODEX_HOME ~/.codex unless the operator's env sets it). Only
// the runner's own CLI home is read: sandboxed attempts keep their sessions in the agent-writable session store,
// which is never trusted for this. Attempts on the host write no rollout here either (KIN-455: their rollouts are kept
// in the task's store), so what is read is the operator's own Codex use. No CLI runs and no tokens are spent.
type CodexRollout struct {
	Home string
	Env  []string
	Now  func() time.Time
}

// NewCodexRollout is the rollout source of a Codex adapter.
func NewCodexRollout(a *Adapter) CodexRollout {
	return CodexRollout{Home: a.Config.Home, Env: a.Config.Env}
}

func (c CodexRollout) dir() string {
	for _, kv := range c.Env {
		if v, ok := strings.CutPrefix(kv, "CODEX_HOME="); ok && filepath.IsAbs(v) {
			return filepath.Join(v, "sessions")
		}
	}
	return filepath.Join(c.Home, ".codex", "sessions")
}

// Refresh returns the rate limits of the newest rollout that has any.
func (c CodexRollout) Refresh(ctx context.Context) (limits.Snapshot, error) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	files := newestRollouts(c.dir(), rolloutFiles)
	for _, f := range files {
		if ctx.Err() != nil {
			return limits.Snapshot{}, ctx.Err()
		}
		if s, ok := lastRateLimits(f, now()); ok {
			return s, nil
		}
	}
	return limits.Snapshot{}, fmt.Errorf("no Codex session rollout with rate limits among the newest %d", len(files))
}

// newestRollouts lists up to n rollout files, newest first (the date directories and the file names sort by time).
func newestRollouts(root string, n int) []string {
	var out []string
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		slices.Reverse(entries) // ReadDir sorts by name
		for _, e := range entries {
			if len(out) == n {
				return
			}
			name := e.Name()
			switch {
			case depth < 3 && e.IsDir() && (depth == 0 && rolloutYear.MatchString(name) || depth > 0 && rolloutPart.MatchString(name)):
				walk(filepath.Join(dir, name), depth+1)
			case depth == 3 && e.Type().IsRegular() && strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, ".jsonl"):
				out = append(out, filepath.Join(dir, name))
			}
		}
	}
	walk(root, 0)
	return out
}

// lastRateLimits is the last token_count with rate limits in the file's tail.
func lastRateLimits(name string, now time.Time) (limits.Snapshot, bool) {
	f, err := os.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0) //nolint:gosec // the runner's own CLI home
	if err != nil {
		return limits.Snapshot{}, false
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return limits.Snapshot{}, false
	}
	if off := st.Size() - rolloutTail; off > 0 {
		if _, err := f.Seek(off, io.SeekStart); err != nil {
			return limits.Snapshot{}, false
		}
	}
	var (
		last  limits.Snapshot
		found bool
	)
	r := bufio.NewReaderSize(io.LimitReader(f, rolloutTail), 64<<10)
	var line []byte
	long := false // the current line is over maxRolloutLine: skipped (a token_count line is small)
	for {
		part, err := r.ReadSlice('\n')
		if !long {
			if len(line)+len(part) > maxRolloutLine {
				long, line = true, line[:0]
			} else {
				line = append(line, part...)
			}
		}
		if err == nil || (errors.Is(err, io.EOF) && len(part) > 0) {
			if !long {
				if s, ok := codexUsage(line, now, limits.SourceRollout); ok {
					last, found = s, true
				}
			}
			line, long = line[:0], false
		}
		if err != nil && !errors.Is(err, bufio.ErrBufferFull) {
			return last, found
		}
	}
}

// maxRolloutLine bounds a rollout line that is parsed; longer ones (tool output) are skipped, never fatal.
const maxRolloutLine = 1 << 20

// MinClaudeUsageVersion is the first Claude Code verified to answer `claude -p /usage` locally (KIN-141): a local
// command (supportsNonInteractive) that reads the plan's usage without a model call. An older or unknown version
// is never probed, since it might send "/usage" to the model as a prompt.
const MinClaudeUsageVersion = "2.1.337"

// ErrProbeDisabled: a probe once reached the model (turns, cost or tokens): it is not run again by this process.
var ErrProbeDisabled = errors.New("the Claude usage probe is disabled: a probe spent tokens")

// maxProbeOutput bounds what a probe's output may be.
const maxProbeOutput = 1 << 20

// ClaudeProbe asks Claude Code for its usage without spending tokens (`ai-runner run --usage-probe`, off by
// default): `claude -p /usage` with the safe mode's settings, no session persistence, nothing on stdin and an empty
// working directory, in the CLI's own environment (its HOME, login and the operator's proxy: the CLI's network
// profile on the host). It runs only on a verified version and stops for good if a run ever costs anything.
type ClaudeProbe struct {
	Adapter *Adapter
	Timeout time.Duration // 60 s when zero
	Now     func() time.Time
	// Allowed refuses a probe while the CLI may not use this machine's network (KIN-289); nil: always allowed.
	Allowed func(ctx context.Context) error

	disabled atomic.Bool
}

// claudeUsageArgs is the probe's fixed command line.
func claudeUsageArgs() []string {
	return []string{"-p", "/usage", "--output-format", "stream-json", "--verbose", "--setting-sources", "user",
		"--settings", safeSettings(domain.AgentRequest{}, domain.PermissionsSafe), "--no-session-persistence"}
}

// Refresh runs the probe.
func (p *ClaudeProbe) Refresh(ctx context.Context) (limits.Snapshot, error) {
	if p.disabled.Load() {
		return limits.Snapshot{}, ErrProbeDisabled
	}
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	a, ok := p.Adapter.Installed()
	if !ok {
		return limits.Snapshot{}, errors.New("claude is not installed")
	}
	if p.Allowed != nil {
		if err := p.Allowed(ctx); err != nil {
			return limits.Snapshot{}, err
		}
	}
	env, err := a.env(false)
	if err != nil {
		return limits.Snapshot{}, err
	}
	dir, err := os.MkdirTemp("", "kindev-usage-")
	if err != nil {
		return limits.Snapshot{}, fmt.Errorf("creating the probe's directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ver, err := runBounded(ctx, a.Config.Binary, []string{"--version"}, env, dir)
	if err != nil {
		return limits.Snapshot{}, fmt.Errorf("claude --version: %w", err)
	}
	if !versionAtLeast(string(ver), MinClaudeUsageVersion) {
		return limits.Snapshot{}, fmt.Errorf("claude %s is not verified for a zero-token /usage (needs %s or newer)",
			domain.Truncate(strings.TrimSpace(string(ver)), 64), MinClaudeUsageVersion)
	}
	out, err := runBounded(ctx, a.Config.Binary, claudeUsageArgs(), env, dir)
	if err != nil {
		return limits.Snapshot{}, fmt.Errorf("claude -p /usage: %w", err)
	}
	r := ClaudeUsageReport(out)
	if r.Spent { // positive evidence that the model was reached: never again in this process
		p.disabled.Store(true)
		return limits.Snapshot{}, ErrProbeDisabled
	}
	if !r.ZeroCost { // an error result (logged out, …) or odd output: nothing spent, try again next time
		return limits.Snapshot{}, errors.New("claude -p /usage did not answer as a local command")
	}
	if !r.OK {
		return limits.Snapshot{}, errors.New("claude -p /usage reported no limits")
	}
	s := r.Snapshot
	s.ObservedAt = time.Now()
	if p.Now != nil {
		s.ObservedAt = p.Now()
	}
	return s, nil
}

// runBounded runs a fixed command in its own process group (killed with ctx) with nothing on stdin and returns at
// most maxProbeOutput bytes of its stdout; stderr is discarded (it could echo the environment).
func runBounded(ctx context.Context, bin string, args, env []string, dir string) ([]byte, error) {
	cmd := groupCommand(ctx, bin, args, env, dir)
	var out bytes.Buffer
	cmd.Stdout = &limitWriter{w: &out, n: maxProbeOutput}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("the CLI failed") // its output may hold anything: not quoted
	}
	return out.Bytes(), nil
}

// limitWriter keeps the first n bytes and drops the rest (the writer never fails, so the CLI is not stopped by it).
type limitWriter struct {
	w io.Writer
	n int
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if k := min(len(p), l.n); k > 0 {
		_, _ = l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}

var semverRe = regexp.MustCompile(`^\s*(\d+)\.(\d+)\.(\d+)`)

// versionAtLeast reports whether the version printed by a CLI is min or newer.
func versionAtLeast(printed, minimum string) bool {
	parse := func(s string) ([3]int, bool) {
		m := semverRe.FindStringSubmatch(s)
		if m == nil {
			return [3]int{}, false
		}
		var v [3]int
		for i := range v {
			n, err := strconv.Atoi(m[i+1])
			if err != nil {
				return v, false
			}
			v[i] = n
		}
		return v, true
	}
	got, ok := parse(printed)
	want, _ := parse(minimum)
	return ok && slices.Compare(got[:], want[:]) >= 0
}

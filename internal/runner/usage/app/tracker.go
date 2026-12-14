// Package app holds the runner's CLI usage use cases (KIN-141, KB KIN-A-29 §4): it keeps the latest limit snapshot
// of each AI CLI — observed passively in attempts' output, or refreshed on the Control Plane's cli.usage_refresh
// from a source that spends no model tokens — and hands it to the heartbeat. Quota is never spent just to poll.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/usage/domain"
)

// Refresher reads one CLI's usage without spending model tokens (the Codex rollout files, a zero-token Claude
// query when the operator allowed it).
type Refresher interface {
	Refresh(ctx context.Context) (domain.Snapshot, error)
}

// ErrNotUsageCommand: the command is not cli.usage_refresh (the next handler takes it).
var ErrNotUsageCommand = errors.New("not a usage command")

// Defaults of Tracker.
const (
	DefaultMinRefresh     = protocol.UsageRefreshMinSeconds * time.Second
	DefaultRefreshTimeout = 90 * time.Second
)

// Tracker is the latest usage snapshot per CLI.
type Tracker struct {
	// CLIs are the runner's CLIs: what a refresh of every CLI covers.
	CLIs []string
	// Installed reports whether the runner has the CLI now (KIN-285: it may come and go); nil: every one of CLIs is.
	Installed func(cli string) bool
	// Refreshers are the zero-token sources by CLI; a CLI without one re-reports its last passive snapshot.
	Refreshers map[string]Refresher
	// MinRefresh is the least time between two refreshes of one CLI (DefaultMinRefresh when zero); RefreshTimeout
	// bounds one (DefaultRefreshTimeout when zero).
	MinRefresh     time.Duration
	RefreshTimeout time.Duration
	Now            func() time.Time
	Logger         *slog.Logger

	mu        sync.Mutex
	latest    map[string]domain.Snapshot
	refreshed map[string]time.Time // when a CLI's source was last read
	busy      map[string]bool
	version   uint64
	closed    bool // guarded by mu: Command starts no refresh once Close began
	wg        sync.WaitGroup
	lifeOnce  sync.Once
	life      context.Context // ends with Close: refreshes started by Command
	stop      context.CancelFunc
}

func (t *Tracker) lifetime() context.Context {
	t.lifeOnce.Do(func() { t.life, t.stop = context.WithCancel(context.Background()) })
	return t.life
}

func (t *Tracker) now() time.Time {
	if t.Now == nil {
		return time.Now()
	}
	return t.Now()
}

func (t *Tracker) logger() *slog.Logger {
	if t.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return t.Logger
}

// Observe folds an observation into the CLI's snapshot; a malformed one is ignored.
func (t *Tracker) Observe(s domain.Snapshot) {
	s, ok := s.Clean()
	if !ok {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.latest == nil {
		t.latest = map[string]domain.Snapshot{}
	}
	t.latest[s.CLI] = domain.Merge(t.latest[s.CLI], s, t.now())
	t.version++
}

// Report returns every CLI's snapshot (sorted by CLI, ages as of now) and a version that changes whenever the
// snapshots changed or a refresh asked for them again.
func (t *Tracker) Report() ([]protocol.UsageSnapshot, uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	clis := make([]string, 0, len(t.latest))
	for c := range t.latest {
		clis = append(clis, c)
	}
	slices.Sort(clis)
	out := make([]protocol.UsageSnapshot, 0, len(clis))
	for _, c := range clis[:min(len(clis), protocol.MaxUsageSnapshots)] {
		s := t.latest[c]
		p := protocol.UsageSnapshot{CLI: s.CLI, Account: s.Account, Status: s.Status, Source: s.Source,
			ObservedAt: s.ObservedAt.Format(time.RFC3339), AgeSeconds: max(int64(now.Sub(s.ObservedAt)/time.Second), 0)}
		reset := false
		for _, w := range s.Windows[:min(len(s.Windows), protocol.MaxUsageWindows)] {
			pw := protocol.UsageWindow{Kind: w.Kind, UsedPercent: w.UsedPercent, WindowMinutes: w.Minutes}
			switch {
			case w.ResetsAt.IsZero():
			case !w.ResetsAt.After(now): // reset since it was seen: nothing of it is used
				pw.UsedPercent, reset = 0, true
			default:
				pw.ResetsAt = w.ResetsAt.Format(time.RFC3339)
			}
			p.Windows = append(p.Windows, pw)
		}
		if reset && p.Status == domain.StatusRejected && !slices.ContainsFunc(p.Windows, func(w protocol.UsageWindow) bool {
			return w.UsedPercent >= 100
		}) {
			p.Status = domain.StatusAllowed // the full window has reset
		}
		out = append(out, p)
	}
	return out, t.version
}

// Refresh reads the zero-token source of cli ("" every CLI of the runner) unless it was read within MinRefresh or
// is being read; either way the snapshots are reported again (with their age) on the next heartbeat.
func (t *Tracker) Refresh(ctx context.Context, cli string) {
	clis := t.CLIs
	if cli != "" {
		if !slices.Contains(t.CLIs, cli) {
			return
		}
		clis = []string{cli}
	}
	every := t.MinRefresh
	if every <= 0 {
		every = DefaultMinRefresh
	}
	for _, c := range clis {
		r := t.Refreshers[c]
		if r == nil || t.Installed != nil && !t.Installed(c) || !t.claim(c, every) {
			continue
		}
		t.refresh(ctx, c, r)
	}
	t.mu.Lock()
	t.version++
	t.mu.Unlock()
}

// claim marks cli's source as being read when it may be now.
func (t *Tracker) claim(cli string, every time.Duration) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.refreshed == nil {
		t.refreshed, t.busy = map[string]time.Time{}, map[string]bool{}
	}
	now := t.now()
	if last, ok := t.refreshed[cli]; t.busy[cli] || (ok && now.Sub(last) < every) {
		return false
	}
	t.refreshed[cli], t.busy[cli] = now, true
	return true
}

func (t *Tracker) refresh(ctx context.Context, cli string, r Refresher) {
	defer func() {
		t.mu.Lock()
		t.busy[cli] = false
		t.mu.Unlock()
	}()
	timeout := t.RefreshTimeout
	if timeout <= 0 {
		timeout = DefaultRefreshTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	s, err := r.Refresh(ctx)
	if err != nil {
		t.logger().Info("CLI usage refresh found nothing; the last snapshot stays", "cli", cli, "err", err)
		return
	}
	if s.CLI != cli {
		return
	}
	t.Observe(s)
}

// Command applies cli.usage_refresh in the background (it may run a CLI for up to RefreshTimeout; the command is
// acknowledged at once) and returns ErrNotUsageCommand for every other kind. A malformed body is acknowledged.
func (t *Tracker) Command(_ context.Context, cmd protocol.Command) error {
	if cmd.Kind != protocol.CommandUsageRefresh {
		return ErrNotUsageCommand
	}
	var r protocol.UsageRefresh
	if err := json.Unmarshal(cmd.Body, &r); err != nil && len(cmd.Body) > 0 {
		t.logger().Warn("malformed usage refresh ignored", "id", cmd.ID, "err", err)
		return nil
	}
	life := t.lifetime() // not the command's context: the refresh outlives the command's handling
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.closed {
		return nil // shutting down: acknowledged, dropped
	}
	t.wg.Go(func() { t.Refresh(life, r.CLI) })
	return nil
}

// Wait waits for refreshes started by Command.
func (t *Tracker) Wait() { t.wg.Wait() }

// Close stops the refreshes started by Command (a running probe is killed) and waits for them.
func (t *Tracker) Close() {
	t.lifetime()
	t.mu.Lock()
	t.closed = true
	t.mu.Unlock()
	t.stop()
	t.wg.Wait()
}

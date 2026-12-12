package app

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/usage/domain"
)

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type fakeRefresher struct {
	mu    sync.Mutex
	calls int
	snap  domain.Snapshot
	err   error
}

func (f *fakeRefresher) Refresh(context.Context) (domain.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.snap, f.err
}

func (f *fakeRefresher) n() int { f.mu.Lock(); defer f.mu.Unlock(); return f.calls }

var t0 = time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)

func snap(cli, src string, at time.Time, used float64) domain.Snapshot {
	return domain.Snapshot{CLI: cli, Source: src, ObservedAt: at,
		Windows: []domain.Window{{Kind: "five_hour", UsedPercent: used, ResetsAt: t0.Add(5 * time.Hour), Minutes: 300}}}
}

// TestObserveAndReport: passive observations are merged per CLI and reported with their age; the version changes
// only when something changed.
func TestObserveAndReport(t *testing.T) {
	t.Parallel()
	c := &clock{now: t0}
	tr := &Tracker{Now: c.Now}
	if got, v := tr.Report(); len(got) != 0 || v != 0 {
		t.Fatalf("empty tracker reports %+v (%d)", got, v)
	}
	tr.Observe(snap("claude", domain.SourceStream, t0, 40))
	tr.Observe(domain.Snapshot{CLI: "claude"}) // malformed: ignored
	c.add(90 * time.Second)
	got, v1 := tr.Report()
	if len(got) != 1 || got[0].CLI != "claude" || got[0].AgeSeconds != 90 || got[0].Windows[0].UsedPercent != 40 ||
		got[0].Windows[0].ResetsAt != "2026-12-07T15:00:00Z" || got[0].Windows[0].WindowMinutes != 300 ||
		got[0].ObservedAt != "2026-12-07T10:00:00Z" || got[0].Status != domain.StatusAllowed || got[0].Source != "stream" {
		t.Fatalf("report = %+v", got)
	}
	if _, v := tr.Report(); v != v1 {
		t.Fatal("version moved without a change")
	}
	tr.Observe(snap("codex", domain.SourceStream, c.Now(), 5))
	got, v2 := tr.Report()
	if v2 == v1 || len(got) != 2 || got[0].CLI != "claude" || got[1].CLI != "codex" {
		t.Fatalf("report = %+v (%d → %d)", got, v1, v2)
	}
}

// TestRefreshIsRateLimited: a refresh reads the CLI's zero-token source at most once per MinRefresh; a refresh
// without a source (or inside the limit) re-reports the last passive snapshot with its age.
func TestRefreshIsRateLimited(t *testing.T) {
	t.Parallel()
	c := &clock{now: t0}
	codex := &fakeRefresher{snap: snap("codex", domain.SourceRollout, t0, 77)}
	tr := &Tracker{Now: c.Now, CLIs: []string{"claude", "codex"}, Refreshers: map[string]Refresher{"codex": codex}}
	tr.Observe(snap("claude", domain.SourceStream, t0, 10))
	_, v0 := tr.Report()

	tr.Refresh(t.Context(), "")
	if codex.n() != 1 {
		t.Fatalf("codex refreshed %d times", codex.n())
	}
	got, v1 := tr.Report()
	if v1 == v0 || len(got) != 2 || got[1].Source != "rollout" || got[1].Windows[0].UsedPercent != 77 {
		t.Fatalf("report = %+v", got)
	}
	c.add(4 * time.Minute)
	tr.Refresh(t.Context(), "codex")
	if codex.n() != 1 {
		t.Fatal("refreshed inside the 5-minute limit")
	}
	if _, v := tr.Report(); v == v1 {
		t.Fatal("a refresh request did not re-report the last snapshot")
	}
	c.add(time.Minute)
	tr.Refresh(t.Context(), "codex")
	if codex.n() != 2 {
		t.Fatal("not refreshed after the limit")
	}
	// claude has no zero-token source: its passive snapshot is reported with its age.
	got, _ = tr.Report()
	if got[0].CLI != "claude" || got[0].AgeSeconds != 300 {
		t.Fatalf("claude = %+v", got[0])
	}
	tr.Refresh(t.Context(), "gemini") // not a CLI of this runner: nothing happens
	if codex.n() != 2 {
		t.Fatal("an unknown CLI refreshed codex")
	}
}

// KIN-285: a CLI that is not installed is not refreshed and spends no rate limit; once installed, the next refresh
// reads it at once.
func TestRefreshFollowsTheInstalledCLIs(t *testing.T) {
	t.Parallel()
	c := &clock{now: t0}
	codex := &fakeRefresher{snap: snap("codex", domain.SourceRollout, t0, 77)}
	installed := false
	tr := &Tracker{Now: c.Now, CLIs: []string{"codex"}, Refreshers: map[string]Refresher{"codex": codex},
		Installed: func(string) bool { return installed }}
	tr.Refresh(t.Context(), "")
	if codex.n() != 0 {
		t.Fatal("refreshed a CLI that is not installed")
	}
	installed = true
	tr.Refresh(t.Context(), "codex")
	if codex.n() != 1 {
		t.Fatal("not refreshed right after it was installed")
	}
}

// TestRefreshFailureKeepsLast: a failing source keeps the last snapshot.
func TestRefreshFailureKeepsLast(t *testing.T) {
	t.Parallel()
	c := &clock{now: t0}
	codex := &fakeRefresher{err: errors.New("no rollout")}
	tr := &Tracker{Now: c.Now, CLIs: []string{"codex"}, Refreshers: map[string]Refresher{"codex": codex}}
	tr.Observe(snap("codex", domain.SourceStream, t0, 50))
	tr.Refresh(t.Context(), "codex")
	if got, _ := tr.Report(); len(got) != 1 || got[0].Windows[0].UsedPercent != 50 {
		t.Fatalf("report = %+v", got)
	}
}

// TestCommand: cli.usage_refresh is applied in the background (the command is acknowledged at once); other kinds
// are not the tracker's.
func TestCommand(t *testing.T) {
	t.Parallel()
	c := &clock{now: t0}
	codex := &fakeRefresher{snap: snap("codex", domain.SourceRollout, t0, 1)}
	tr := &Tracker{Now: c.Now, CLIs: []string{"codex"}, Refreshers: map[string]Refresher{"codex": codex}}
	if err := tr.Command(t.Context(), protocol.Command{Kind: protocol.CommandAssign}); !errors.Is(err, ErrNotUsageCommand) {
		t.Fatalf("assign: %v", err)
	}
	body, _ := json.Marshal(protocol.UsageRefresh{CLI: "codex"})
	if err := tr.Command(t.Context(), protocol.Command{Kind: protocol.CommandUsageRefresh, Body: body}); err != nil {
		t.Fatal(err)
	}
	if err := tr.Command(t.Context(), protocol.Command{Kind: protocol.CommandUsageRefresh, Body: []byte("{")}); err != nil {
		t.Fatalf("a malformed refresh must be acknowledged: %v", err)
	}
	tr.Wait()
	if codex.n() != 1 {
		t.Fatalf("refreshed %d times", codex.n())
	}
}

// TestReportedWindowsThatResetAreEmpty: a window whose reset time passed is reported as unused, without the stale
// figure.
func TestReportedWindowsThatResetAreEmpty(t *testing.T) {
	t.Parallel()
	c := &clock{now: t0}
	tr := &Tracker{Now: c.Now}
	tr.Observe(snap("claude", domain.SourceStream, t0, 100))
	c.add(6 * time.Hour)
	got, _ := tr.Report()
	if w := got[0].Windows[0]; w.UsedPercent != 0 || w.ResetsAt != "" || got[0].Status != domain.StatusAllowed {
		t.Fatalf("window = %+v", w)
	}
}

type blockingRefresher struct{ started chan struct{} }

func (b blockingRefresher) Refresh(ctx context.Context) (domain.Snapshot, error) {
	close(b.started)
	<-ctx.Done()
	return domain.Snapshot{}, ctx.Err()
}

// TestCloseStopsRefreshes: Close cancels a running refresh (a probe is killed) and waits for it.
func TestCloseStopsRefreshes(t *testing.T) {
	t.Parallel()
	b := blockingRefresher{started: make(chan struct{})}
	tr := &Tracker{CLIs: []string{"claude"}, Refreshers: map[string]Refresher{"claude": b}}
	if err := tr.Command(t.Context(), protocol.Command{Kind: protocol.CommandUsageRefresh}); err != nil {
		t.Fatal(err)
	}
	<-b.started
	tr.Close()
}

// TestCommandAfterCloseIsDropped: a refresh arriving during shutdown is acknowledged and not started.
func TestCommandAfterCloseIsDropped(t *testing.T) {
	t.Parallel()
	codex := &fakeRefresher{snap: snap("codex", domain.SourceRollout, t0, 1)}
	tr := &Tracker{CLIs: []string{"codex"}, Refreshers: map[string]Refresher{"codex": codex}}
	tr.Close()
	if err := tr.Command(t.Context(), protocol.Command{Kind: protocol.CommandUsageRefresh}); err != nil {
		t.Fatal(err)
	}
	tr.Wait()
	if codex.n() != 0 {
		t.Fatal("refreshed after Close")
	}
}

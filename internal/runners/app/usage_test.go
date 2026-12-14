package app

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

type memUsage struct {
	mu   sync.Mutex
	recs map[[2]string]UsageRecord
}

func (m *memUsage) SaveUsage(_ context.Context, s domain.UsageSnapshot) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := [2]string{s.RunnerID, s.CLI}
	r, ok := m.recs[k]
	if ok && r.Snapshot.ObservedAt.After(s.ObservedAt) {
		return false, nil
	}
	r.Snapshot = s
	m.recs[k] = r
	return true, nil
}

func (m *memUsage) SaveUsageMarks(_ context.Context, runnerID, cli string, marks []domain.UsageMark) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := [2]string{runnerID, cli}
	r := m.recs[k]
	r.Marks = slices.Clone(marks)
	m.recs[k] = r
	return nil
}

func (m *memUsage) Usage(_ context.Context, runnerID string) ([]UsageRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []UsageRecord
	for k, r := range m.recs {
		if runnerID == "" || k[0] == runnerID {
			out = append(out, r)
		}
	}
	return out, nil
}

type hold struct {
	runner, cli string
	until       time.Time
}

type memHolds struct {
	mu    sync.Mutex
	holds []hold
}

func (h *memHolds) HoldCLI(_ context.Context, runnerID, cli string, until time.Time, _ string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.holds = append(h.holds, hold{runnerID, cli, until})
	return nil
}

type sentCmd struct {
	runner, id, kind string
	body             any
}

type memCommands struct {
	mu   sync.Mutex
	cmds []sentCmd
}

func (c *memCommands) Send(_ context.Context, runnerID, id, kind string, body any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cmds = append(c.cmds, sentCmd{runnerID, id, kind, body})
	return nil
}

type usageFixture struct {
	u     *Usage
	out   *memOutbox
	holds *memHolds
	cmds  *memCommands
	audit *memAudit
	now   *time.Time
}

func newUsageFixture(t *testing.T) *usageFixture {
	t.Helper()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	repo := newMemRepo()
	approved := domain.Runner{ID: "r1", Status: domain.StatusApproved}
	pending := domain.Runner{ID: "r2", Status: domain.StatusPending}
	repo.runners["r1"], repo.runners["r2"] = approved, pending
	f := &usageFixture{out: &memOutbox{}, holds: &memHolds{}, cmds: &memCommands{}, audit: &memAudit{}, now: &now}
	n := 0
	f.u = &Usage{Repo: &memUsage{recs: map[[2]string]UsageRecord{}}, Runners: repo, Tx: fakeTx{}, Outbox: f.out,
		Audit: f.audit, Commands: f.cmds, Holds: f.holds, Now: func() time.Time { return *f.now },
		NewID: func() string { n++; return "id" + string(rune('0'+n)) }}
	return f
}

func (f *usageFixture) snap(t *testing.T, status string, age time.Duration, ws ...domain.UsageWindow) domain.UsageSnapshot {
	t.Helper()
	s, err := domain.NewUsageSnapshot("", "claude", "", ws, status, "stream", int64(age/time.Second), *f.now)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (f *usageFixture) events(t *testing.T, topic string) []CLIUsageEvent {
	t.Helper()
	f.out.mu.Lock()
	defer f.out.mu.Unlock()
	var out []CLIUsageEvent
	for _, m := range f.out.msgs {
		if m.Topic == topic {
			var e CLIUsageEvent
			if err := json.Unmarshal(m.Payload, &e); err != nil {
				t.Fatal(err)
			}
			out = append(out, e)
		}
	}
	return out
}

func TestUsedUpWindowRaisesOneAlertAndHoldsTheCLIUntilItResets(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t)
	ctx := t.Context()
	reset := f.now.Add(2 * time.Hour)
	full := f.snap(t, domain.UsageRejected, 0, domain.UsageWindow{Kind: "five_hour", UsedPercent: 100, ResetsAt: &reset})
	for range 2 { // the runner repeats it: still one alert
		if err := f.u.Record(ctx, "r1", []domain.UsageSnapshot{full}); err != nil {
			t.Fatal(err)
		}
	}
	ev := f.events(t, TopicCLIUsageLimitHit)
	if len(ev) != 1 || ev[0].RunnerID != "r1" || ev[0].CLI != "claude" || ev[0].Window != "five_hour" ||
		ev[0].ResetsAt != reset.Format(time.RFC3339) || ev[0].UsedPercent != 100 {
		t.Fatalf("limit hit events = %+v", ev)
	}
	if len(f.holds.holds) == 0 || f.holds.holds[0] != (hold{"r1", "claude", reset}) {
		t.Fatalf("holds = %+v", f.holds.holds)
	}
	// Nothing new arrives; the sweep resolves the alert once the window reset.
	if err := f.u.Sweep(ctx); err != nil || len(f.events(t, TopicCLIUsageReset)) != 0 {
		t.Fatalf("sweep before the reset resolved: %v", err)
	}
	*f.now = reset
	if err := f.u.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if ev := f.events(t, TopicCLIUsageReset); len(ev) != 1 || ev[0].Window != "five_hour" {
		t.Fatalf("reset events = %+v", ev)
	}
	if err := f.u.Sweep(ctx); err != nil || len(f.events(t, TopicCLIUsageReset)) != 1 {
		t.Fatalf("a second sweep resolved again: %v", err)
	}
}

func TestStaleOrOlderSnapshotsNeverHoldOrAlert(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t)
	ctx := t.Context()
	reset := f.now.Add(time.Hour)
	stale := f.snap(t, domain.UsageRejected, 40*time.Minute, domain.UsageWindow{Kind: "five_hour", UsedPercent: 100, ResetsAt: &reset})
	if err := f.u.Record(ctx, "r1", []domain.UsageSnapshot{stale}); err != nil {
		t.Fatal(err)
	}
	if len(f.holds.holds) != 0 || len(f.events(t, TopicCLIUsageLimitHit)) != 0 {
		t.Fatalf("stale data held or alerted: %+v", f.holds.holds)
	}
	views, err := f.u.Snapshots(ctx, auth.Principal{UserID: "o", Owner: true}, "r1")
	if err != nil || len(views) != 1 || !views[0].Stale || views[0].High || views[0].HeldUntil != nil {
		t.Fatalf("views = %+v, %v", views, err)
	}
	// A fresh low snapshot, then an older full one: the older one is ignored.
	low := f.snap(t, domain.UsageAllowed, 0, domain.UsageWindow{Kind: "five_hour", UsedPercent: 10, ResetsAt: &reset})
	older := f.snap(t, domain.UsageRejected, time.Minute, domain.UsageWindow{Kind: "five_hour", UsedPercent: 100, ResetsAt: &reset})
	if err := f.u.Record(ctx, "r1", []domain.UsageSnapshot{low}); err != nil {
		t.Fatal(err)
	}
	if err := f.u.Record(ctx, "r1", []domain.UsageSnapshot{older}); err != nil {
		t.Fatal(err)
	}
	if len(f.holds.holds) != 0 || len(f.events(t, TopicCLIUsageLimitHit)) != 0 {
		t.Fatalf("an older snapshot held or alerted: %+v", f.holds.holds)
	}
}

func TestNearLimitAndTheOptionalHighNotice(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t)
	ctx := t.Context()
	reset := f.now.Add(time.Hour)
	at92 := f.snap(t, domain.UsageAllowedWarning, 0, domain.UsageWindow{Kind: "seven_day", UsedPercent: 92, ResetsAt: &reset})
	if err := f.u.Record(ctx, "r1", []domain.UsageSnapshot{at92}); err != nil {
		t.Fatal(err)
	}
	near, err := f.u.NearLimit(ctx)
	if err != nil || !near("r1", "claude") || near("r1", "codex") || near("r2", "claude") {
		t.Fatalf("near limit wrong: %v", err)
	}
	if len(f.events(t, TopicCLIUsageHigh)) != 0 || len(f.holds.holds) != 0 {
		t.Fatal("the ≥90% notice is off by default; 92% never holds")
	}

	g := newUsageFixture(t)
	g.u.NotifyHigh = true
	if err := g.u.Record(ctx, "r1", []domain.UsageSnapshot{at92}); err != nil {
		t.Fatal(err)
	}
	if ev := g.events(t, TopicCLIUsageHigh); len(ev) != 1 || ev[0].Level != domain.UsageMarkHigh {
		t.Fatalf("high notice = %+v", ev)
	}
}

func TestRefreshSendsTheCommandRateLimitedAndAudited(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t)
	ctx := t.Context()
	owner := auth.Principal{UserID: "o", Owner: true}
	if _, err := f.u.Refresh(ctx, auth.Principal{UserID: "m"}, "r1", ""); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member refresh: %v", err)
	}
	if _, err := f.u.Refresh(ctx, owner, "r2", ""); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("pending runner refresh: %v", err)
	}
	if _, err := f.u.Refresh(ctx, owner, "nope", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown runner refresh: %v", err)
	}
	var ve *domain.ValidationError
	if _, err := f.u.Refresh(ctx, owner, "r1", "gemini"); !errors.As(err, &ve) {
		t.Fatalf("unknown CLI refresh: %v", err)
	}
	res, err := f.u.Refresh(ctx, owner, "r1", "codex")
	if err != nil || !slices.Equal(res.CLIs, []string{"codex"}) {
		t.Fatalf("refresh = %+v, %v", res, err)
	}
	if len(f.cmds.cmds) != 1 || f.cmds.cmds[0].kind != protocol.CommandUsageRefresh ||
		f.cmds.cmds[0].body != (protocol.UsageRefresh{CLI: "codex"}) {
		t.Fatalf("commands = %+v", f.cmds.cmds)
	}
	if a := f.audit.last(); a.Kind != KindUsageRefreshed || a.Subject != "runner:r1" || a.Details["cli"] != "codex" {
		t.Fatalf("audit = %+v", a)
	}
	var soon *RefreshTooSoonError
	*f.now = f.now.Add(time.Minute)
	if _, err := f.u.Refresh(ctx, owner, "r1", "codex"); !errors.As(err, &soon) || soon.RetryAfter != 4*time.Minute {
		t.Fatalf("second refresh: %v", err)
	}
	// "every CLI" still refreshes the one not asked for recently.
	if res, err := f.u.Refresh(ctx, owner, "r1", ""); err != nil || !slices.Equal(res.CLIs, []string{"claude"}) {
		t.Fatalf("refresh all = %+v, %v", res, err)
	}
	*f.now = f.now.Add(5 * time.Minute)
	if res, err := f.u.Refresh(ctx, owner, "r1", ""); err != nil || len(res.CLIs) != 2 ||
		f.cmds.cmds[len(f.cmds.cmds)-1].body != (protocol.UsageRefresh{}) {
		t.Fatalf("refresh all after the wait = %+v, %v", res, err)
	}
}

// Review: an older snapshot of one CLI in a heartbeat does not cost the others; a CLI twice is rejected.
func TestRecordSkipsOnlyTheOlderSnapshot(t *testing.T) {
	t.Parallel()
	f := newUsageFixture(t)
	ctx := t.Context()
	reset := f.now.Add(time.Hour)
	fresh := f.snap(t, domain.UsageAllowed, 0, domain.UsageWindow{Kind: "five_hour", UsedPercent: 10, ResetsAt: &reset})
	if err := f.u.Record(ctx, "r1", []domain.UsageSnapshot{fresh}); err != nil {
		t.Fatal(err)
	}
	older := f.snap(t, domain.UsageAllowed, time.Minute, domain.UsageWindow{Kind: "five_hour", UsedPercent: 5})
	codex, err := domain.NewUsageSnapshot("", "codex", "", []domain.UsageWindow{{Kind: "primary", UsedPercent: 100, ResetsAt: &reset}},
		domain.UsageRejected, "rollout", 0, *f.now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.u.Record(ctx, "r1", []domain.UsageSnapshot{older, codex}); err != nil {
		t.Fatal(err)
	}
	if len(f.holds.holds) != 1 || f.holds.holds[0].cli != "codex" || len(f.events(t, TopicCLIUsageLimitHit)) != 1 {
		t.Fatalf("codex after an older claude snapshot: holds %+v", f.holds.holds)
	}
	var ve *domain.ValidationError
	if err := f.u.Record(ctx, "r1", []domain.UsageSnapshot{codex, codex}); !errors.As(err, &ve) {
		t.Fatalf("duplicate CLI: %v", err)
	}
}

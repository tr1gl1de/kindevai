package httpapi

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

type cmdLog struct {
	mu     sync.Mutex
	kinds  []string
	bodies []any
}

func (c *cmdLog) Send(_ context.Context, _, _, kind string, body any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.kinds = append(c.kinds, kind)
	c.bodies = append(c.bodies, body)
	return nil
}

func TestRunnerUsageAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	id := e.approvedRunner(t)
	now := *e.now.Load()

	// No snapshot yet: an empty list, in the runner view too.
	if v := decode[RunnerUsage](t, e.do(t, "owner", "GET", "/api/runners/"+id+"/usage", nil)); len(v.Snapshots) != 0 ||
		v.StaleAfterSeconds != 1800 || v.HighPercent != 90 || v.RefreshMinSeconds != 300 {
		t.Fatalf("empty usage = %+v", v)
	}
	reset, past := now.Add(time.Hour), now.Add(-time.Minute)
	s, err := domain.NewUsageSnapshot("", "claude", "max", []domain.UsageWindow{
		{Kind: "five_hour", UsedPercent: 100, ResetsAt: &reset, WindowMinutes: 300},
		{Kind: "seven_day", UsedPercent: 91},
		{Kind: "seven_day_opus", UsedPercent: 40, ResetsAt: &past},
	}, domain.UsageRejected, "stream", 120, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.usage.Record(t.Context(), id, []domain.UsageSnapshot{s}); err != nil {
		t.Fatal(err)
	}
	v := decode[RunnerUsage](t, e.do(t, "owner", "GET", "/api/runners/"+id+"/usage", nil))
	if len(v.Snapshots) != 1 {
		t.Fatalf("usage = %+v", v)
	}
	got := v.Snapshots[0]
	if got.CLI != "claude" || got.Account != "max" || got.AgeSeconds != 120 || got.Stale || !got.NearLimit ||
		got.HeldUntil == nil || !got.HeldUntil.Equal(reset) || len(got.Windows) != 3 {
		t.Fatalf("snapshot = %+v", got)
	}
	states := []string{got.Windows[0].State, got.Windows[1].State, got.Windows[2].State}
	if states[0] != WindowFull || states[1] != WindowHigh || states[2] != WindowReset || got.Windows[2].UsedPercent != nil ||
		*got.Windows[0].UsedPercent != 100 {
		t.Fatalf("window states = %v %+v", states, got.Windows)
	}
	if rv := decode[RunnerView](t, e.do(t, "owner", "GET", "/api/runners/"+id, nil)); len(rv.Usage) != 1 {
		t.Fatalf("runner view usage = %+v", rv.Usage)
	}
	if l := decode[[]RunnerView](t, e.do(t, "owner", "GET", "/api/runners", nil)); len(l) != 1 || len(l[0].Usage) != 1 {
		t.Fatalf("runner list usage = %+v", l)
	}
	// Later it is stale.
	later := now.Add(31 * time.Minute)
	e.now.Store(&later)
	if v := decode[RunnerUsage](t, e.do(t, "owner", "GET", "/api/runners/"+id+"/usage", nil)); !v.Snapshots[0].Stale ||
		v.Snapshots[0].NearLimit || v.Snapshots[0].HeldUntil != nil {
		t.Fatalf("stale usage = %+v", v.Snapshots[0])
	}

	if w := e.do(t, "bob", "GET", "/api/runners/"+id+"/usage", nil); w.Code != http.StatusForbidden {
		t.Fatalf("member read = %d", w.Code)
	}
	if w := e.do(t, "owner", "GET", "/api/runners/nope/usage", nil); w.Code != http.StatusNotFound {
		t.Fatalf("unknown runner = %d", w.Code)
	}
}

func TestRefreshUsageAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	id := e.approvedRunner(t)
	if w := e.do(t, "bob", "POST", "/api/runners/"+id+"/usage/refresh", nil); w.Code != http.StatusForbidden {
		t.Fatalf("member refresh = %d", w.Code)
	}
	if w := e.do(t, "owner", "POST", "/api/runners/"+id+"/usage/refresh", RefreshUsageRequest{CLI: "gemini"}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown CLI = %d", w.Code)
	}
	w := e.do(t, "owner", "POST", "/api/runners/"+id+"/usage/refresh", RefreshUsageRequest{CLI: "claude"})
	if w.Code != http.StatusAccepted || decode[RefreshUsageResult](t, w).CLIs[0] != "claude" {
		t.Fatalf("refresh = %d %s", w.Code, w.Body)
	}
	if len(e.cmds.kinds) != 1 || e.cmds.kinds[0] != protocol.CommandUsageRefresh || e.cmds.bodies[0] != (protocol.UsageRefresh{CLI: "claude"}) {
		t.Fatalf("commands = %+v %+v", e.cmds.kinds, e.cmds.bodies)
	}
	w = e.do(t, "owner", "POST", "/api/runners/"+id+"/usage/refresh", RefreshUsageRequest{CLI: "claude"})
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "300" {
		t.Fatalf("second refresh = %d %q %s", w.Code, w.Header().Get("Retry-After"), w.Body)
	}
	// No body: every CLI not refreshed recently.
	if w := e.do(t, "owner", "POST", "/api/runners/"+id+"/usage/refresh", nil); w.Code != http.StatusAccepted ||
		decode[RefreshUsageResult](t, w).CLIs[0] != "codex" {
		t.Fatalf("refresh all = %d %s", w.Code, w.Body)
	}
	var n int
	if err := e.db.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_events WHERE kind = 'runner.usage_refreshed'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("audited refreshes = %d, %v", n, err)
	}
}

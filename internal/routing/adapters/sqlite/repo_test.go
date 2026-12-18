package sqlite_test

import (
	"database/sql"
	"reflect"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/routing/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/routing/app"
	"github.com/tr1gl1de/kindevai/internal/routing/domain"
)

var t0 = time.Date(2026, 11, 25, 10, 0, 0, 0, time.UTC)

func testDB(t *testing.T) *sql.DB {
	t.Helper()
	d := dbtest.Open(t)
	return d
}

func TestSwitchesRoundTrip(t *testing.T) {
	t.Parallel()
	r, ctx := sqlite.New(testDB(t)), t.Context()
	g := app.Switch{ProjectID: "", Agent: "codex", Enabled: false, UpdatedBy: "owner", UpdatedAt: t0}
	p := app.Switch{ProjectID: "p1", Agent: "claude", Enabled: true, UpdatedBy: "admin", UpdatedAt: t0}
	for _, s := range []app.Switch{g, p, {ProjectID: "", Agent: "codex", Enabled: true, UpdatedBy: "o2", UpdatedAt: t0.Add(time.Hour)}} {
		if err := r.SetSwitch(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	got, err := r.Switches(ctx, "")
	if err != nil || len(got) != 1 || !got[0].Enabled || got[0].UpdatedBy != "o2" || !got[0].UpdatedAt.Equal(t0.Add(time.Hour)) {
		t.Fatalf("global switches %+v, %v", got, err)
	}
	if got, _ := r.Switches(ctx, "p1"); len(got) != 1 || !reflect.DeepEqual(got[0], p) {
		t.Fatalf("project switches %+v", got)
	}
}

func TestBindingsRoundTrip(t *testing.T) {
	t.Parallel()
	r, ctx := sqlite.New(testDB(t)), t.Context()
	b := app.StoredBinding{ProjectID: "p1", UpdatedBy: "admin", UpdatedAt: t0, Binding: domain.Binding{
		Role: domain.RoleReviewer, Primary: domain.Choice{Agent: "codex", Model: "gpt-5"},
		Fallback: []domain.Choice{{Agent: "claude", Model: "opus"}}, Strategy: domain.StrategyDifferentFromAuthor}}
	if err := r.SetBinding(ctx, b); err != nil {
		t.Fatal(err)
	}
	got, err := r.Bindings(ctx, "p1")
	if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], b) {
		t.Fatalf("bindings %+v, %v", got, err)
	}
	if got, _ := r.Bindings(ctx, ""); len(got) != 0 {
		t.Fatalf("global bindings %+v", got)
	}
	if err := r.DeleteBinding(ctx, "p1", domain.RoleReviewer); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.Bindings(ctx, "p1"); len(got) != 0 {
		t.Fatalf("after delete %+v", got)
	}
}

func hold(cause string, strikes int, until time.Time, parked bool) domain.Hold {
	return domain.Hold{Cause: cause, Strikes: strikes, Until: until, Parked: parked}
}

func TestCooldownsExpire(t *testing.T) {
	t.Parallel()
	r, ctx := sqlite.New(testDB(t)), t.Context()
	for _, c := range []app.Cooldown{
		{RunnerID: "r1", Agent: "claude", Reason: "limit", Hold: hold(domain.CauseRateLimit, 1, t0.Add(time.Hour), false)},
		{RunnerID: "r1", Agent: "codex", Hold: hold(domain.CauseRateLimit, 1, t0.Add(-time.Second), false)},
		{RunnerID: "r2", Agent: "claude", Hold: hold(domain.CauseRateLimit, 1, t0.Add(time.Minute), false)},
		{RunnerID: "r2", Agent: "claude", Reason: "again", Hold: hold(domain.CauseRateLimit, 1, t0.Add(2*time.Hour), false)},
	} {
		if err := r.SetCooldown(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	got, err := r.Cooldowns(ctx, t0)
	if err != nil || len(got) != 2 || got[0].Reason != "limit" || got[1].Reason != "again" || !got[1].Until.Equal(t0.Add(2*time.Hour)) {
		t.Fatalf("cooldowns %+v, %v", got, err)
	}
}

// KIN-83: a hold keeps its cause, streak and parked flag; an expired one is still read for the streak, a parked one
// is listed whatever its end; deleting forgets it.
func TestCooldownHoldsRoundTrip(t *testing.T) {
	t.Parallel()
	r, ctx := sqlite.New(testDB(t)), t.Context()
	parked := app.Cooldown{RunnerID: "r1", Agent: "claude", Reason: "not logged in", Hold: hold(domain.CauseAuth, 4, t0.Add(-time.Hour), true)}
	expired := app.Cooldown{RunnerID: "r1", Agent: "codex", Hold: hold(domain.CauseBilling, 2, t0.Add(-time.Hour), false)}
	for _, c := range []app.Cooldown{parked, expired} {
		if err := r.SetCooldown(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := r.Cooldowns(ctx, t0); err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], parked) {
		t.Fatalf("cooldowns %+v, %v", got, err)
	}
	if got, ok, err := r.Cooldown(ctx, "r1", "codex"); err != nil || !ok || !reflect.DeepEqual(got, expired) {
		t.Fatalf("cooldown %+v %v %v", got, ok, err)
	}
	if had, err := r.DeleteCooldown(ctx, "r1", "codex"); err != nil || !had {
		t.Fatalf("delete %v %v", had, err)
	}
	if had, err := r.DeleteCooldown(ctx, "r1", "codex"); err != nil || had {
		t.Fatalf("second delete %v %v", had, err)
	}
	if _, ok, err := r.Cooldown(ctx, "r1", "codex"); err != nil || ok {
		t.Fatalf("deleted cooldown still there: %v %v", ok, err)
	}
	if err := r.SetCooldown(ctx, app.Cooldown{RunnerID: "r1", Agent: "claude", Hold: hold("weird", 1, t0, false)}); err == nil {
		t.Fatal("an unknown cause was stored")
	}
}

// KIN-408: a hold keeps when it began; one stored before that (empty start) reads back with a zero start.
func TestCooldownStartRoundTrip(t *testing.T) {
	t.Parallel()
	d := testDB(t)
	r, ctx := sqlite.New(d), t.Context()
	h := hold(domain.CauseAuth, 2, t0.Add(time.Hour), false)
	h.Since = t0.Add(-time.Hour)
	c := app.Cooldown{RunnerID: "r1", Agent: "claude", Hold: h}
	if err := r.SetCooldown(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := r.Cooldown(ctx, "r1", "claude"); err != nil || !ok || !reflect.DeepEqual(got, c) {
		t.Fatalf("cooldown %+v %v %v, want %+v", got, ok, err, c)
	}
	if _, err := d.ExecContext(ctx, `UPDATE agent_cooldowns SET started_at = '' WHERE runner_id = 'r1'`); err != nil {
		t.Fatal(err)
	}
	if got, _, err := r.Cooldown(ctx, "r1", "claude"); err != nil || !got.Since.IsZero() {
		t.Fatalf("a hold without a start = %+v, %v", got, err)
	}
}

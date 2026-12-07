package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"path/filepath"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	routingdb "github.com/tr1gl1de/kindevai/internal/routing/adapters/sqlite"
	routingapp "github.com/tr1gl1de/kindevai/internal/routing/app"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// KIN-142 wiring: a fresh used-up snapshot holds the runner's CLI with routing's existing cli_limit hold until the
// window resets (the scheduler skips it meanwhile), and a 90% snapshot only ranks the runner lower for that CLI.
func TestUsedUpCLIUsesRoutingsHoldAndNearLimitRanksLower(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d, err := db.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if _, err := db.Migrate(ctx, d, db.Migrations()); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(ctx, "INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('owner1', 'owner', 'h', 'owner', 'x')"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	repo := runnersdb.New(d)
	for _, id := range []string{"r1", "r2"} {
		tok, _, err := runners.NewEnrollmentToken(rand.Reader, "tok-"+id, "owner1", now)
		if err != nil {
			t.Fatal(err)
		}
		if err := repo.CreateToken(ctx, tok); err != nil {
			t.Fatal(err)
		}
		pub, _, _ := ed25519.GenerateKey(rand.Reader)
		m, _ := runners.NewMetadata("host-"+id, "linux", "amd64", "")
		if err := repo.CreateRunner(ctx, runners.Enroll(id, tok, runners.PublicKey(pub), m, now)); err != nil {
			t.Fatal(err)
		}
	}
	rt := &routingapp.Service{Repo: routingdb.New(d), Tx: db.Transactor{DB: d}, Now: clock}
	u := &runnersapp.Usage{Repo: repo, Runners: repo, Tx: db.Transactor{DB: d}, Outbox: messaging.NewOutbox(d, messaging.Config{}),
		Holds: usageHolds{rt}, Now: clock}
	reset := now.Add(3 * time.Hour)
	full, err := runners.NewUsageSnapshot("", "claude", "", []runners.UsageWindow{{Kind: "five_hour", UsedPercent: 100, ResetsAt: &reset}},
		runners.UsageRejected, "stream", 0, now)
	if err != nil {
		t.Fatal(err)
	}
	high, err := runners.NewUsageSnapshot("", "claude", "", []runners.UsageWindow{{Kind: "seven_day", UsedPercent: 95}},
		runners.UsageAllowedWarning, "stream", 0, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := u.Record(ctx, "r1", []runners.UsageSnapshot{full}); err != nil {
		t.Fatal(err)
	}
	if err := u.Record(ctx, "r2", []runners.UsageSnapshot{high}); err != nil {
		t.Fatal(err)
	}
	route, err := rt.Route(ctx, "", "implementer", "")
	if err != nil {
		t.Fatal(err)
	}
	if h, held := route.Cooling("r1", "claude"); !held || !h.Until.Equal(reset) || h.Cause != "rate_limit" || h.NeedsOwner() {
		t.Fatalf("r1 claude hold = %+v, %v", h, held)
	}
	if _, held := route.Cooling("r2", "claude"); held {
		t.Fatal("a 95% window held the CLI")
	}
	near, err := u.NearLimit(ctx)
	if err != nil || !near("r2", "claude") || near("r2", "codex") {
		t.Fatalf("near limit: %v", err)
	}
}

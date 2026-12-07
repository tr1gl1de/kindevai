package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/runners/terminal/domain"
)

// AC: one audit line per session (opened: user, runner, IP; closed: duration, bytes in/out, reason) and the open
// alert queued in the same transaction — against the real audit log and outbox (whose secret checks refuse keys
// such as "session").
func TestAuditEventsRecordAndQueue(t *testing.T) {
	t.Parallel()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if _, err := db.Migrate(t.Context(), d, db.Migrations()); err != nil {
		t.Fatal(err)
	}
	ev := AuditEvents{Tx: db.Transactor{DB: d}, Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now},
		Outbox: messaging.NewOutbox(d, messaging.Config{})}
	t0 := time.Unix(1_800_000_000, 0)
	s := domain.Session{ID: "ABCDEFGHIJKLMNOPQRSTUVWXYZ", RunnerID: "RUNNERIDRUNNERIDRUNNERID23", UserID: "u1",
		Login: "owner", ClientIP: "203.0.113.7", OpenedAt: t0, BytesIn: 12, BytesOut: 3456}
	if err := ev.Opened(t.Context(), s, true); err != nil {
		t.Fatal(err)
	}
	if err := ev.Closed(t.Context(), s, domain.ReasonKilled, -1, t0.Add(90*time.Second)); err != nil {
		t.Fatal(err)
	}
	count := func(q string, args ...any) int {
		var n int
		if err := d.QueryRowContext(t.Context(), q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count("SELECT count(*) FROM outbox_events WHERE topic = ?", TopicTerminalOpened); n != 1 {
		t.Fatalf("alerts queued: %d", n)
	}
	var details string
	if err := d.QueryRowContext(t.Context(), "SELECT details FROM audit_events WHERE kind = ?", KindTerminalClosed).Scan(&details); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"durationSeconds":"90"`, `"bytesIn":"12"`, `"bytesOut":"3456"`, `"reason":"killed"`,
		`"ip":"203.0.113.7"`, `"terminalSession":"ABCDEFGHIJKLMNOPQRSTUVWXYZ"`} {
		if !strings.Contains(details, want) {
			t.Errorf("closed details %s lack %s", details, want)
		}
	}
	if n := count("SELECT count(*) FROM audit_events WHERE kind = ?", KindTerminalOpened); n != 1 {
		t.Fatalf("opened events: %d", n)
	}
}

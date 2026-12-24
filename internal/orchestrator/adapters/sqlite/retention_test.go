package sqlite_test

import (
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

func seedChat(t *testing.T, d *sql.DB) {
	t.Helper()
	if _, err := d.ExecContext(t.Context(), `INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x');
		INSERT INTO orchestrator_sessions(id, project_id, created_at) VALUES ('s1','p1','x')`); err != nil {
		t.Fatal(err)
	}
}

func msg(t *testing.T, d *sql.DB, id, role string, answers int) {
	t.Helper()
	if _, err := d.ExecContext(t.Context(),
		`INSERT INTO orchestrator_messages(id, session_id, project_id, role, text, created_at, answers_up_to) VALUES (?, 's1','p1',?, 't','x',?)`,
		id, role, answers); err != nil {
		t.Fatal(err)
	}
}

func act(t *testing.T, d *sql.DB, id, msgID, status string, at time.Time, payload string) {
	t.Helper()
	if _, err := d.ExecContext(t.Context(),
		`INSERT INTO orchestrator_actions(id, session_id, project_id, message_id, type, status, payload_hash, payload, actor_id, created_at)
		 VALUES (?, 's1','p1',?, 'create_task', ?, 'h', ?, 'u', ?)`, id, msgID, status, payload, at.UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
}

func ids(t *testing.T, d *sql.DB, q string) string {
	t.Helper()
	rows, err := d.QueryContext(t.Context(), q)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close() //nolint:errcheck // test
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(out, ",")
}

// KIN-553: only the newest N messages stay, but an unanswered user message and the newest reply never go.
func TestPruneMessagesKeepsNewestUnansweredAndLastReply(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	seedChat(t, d)
	// seq 1..: u1 a2(answers 1) u3 a4(answers 3) u5 u6 (u5, u6 unanswered)
	msg(t, d, "u1", "user", 0)
	msg(t, d, "a2", "assistant", 1)
	msg(t, d, "u3", "user", 0)
	msg(t, d, "a4", "assistant", 3)
	msg(t, d, "u5", "user", 0)
	msg(t, d, "u6", "user", 0)
	s := sqlite.New(d)
	n, err := s.PruneMessages(t.Context(), "p1", 1, 100)
	if err != nil || n != 3 {
		t.Fatalf("pruned %d %v", n, err)
	}
	if got := ids(t, d, `SELECT id FROM orchestrator_messages ORDER BY seq`); got != "a4,u5,u6" {
		t.Fatalf("kept %s", got)
	}
	if up, _ := s.AnsweredUpTo(t.Context(), "p1"); up != 3 {
		t.Fatalf("answered position %d", up)
	}
	left, _ := s.ProjectsWithUnanswered(t.Context())
	if len(left) != 1 {
		t.Fatalf("unanswered lost: %v", left)
	}
}

// KIN-553: a project with fewer messages than the limit loses none; the batch limit bounds one statement.
func TestPruneMessagesUnderLimitAndBatch(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	seedChat(t, d)
	for i := 0; i < 10; i++ {
		msg(t, d, fmt.Sprintf("s%d", i), "system", 0)
	}
	s := sqlite.New(d)
	if n, err := s.PruneMessages(t.Context(), "p1", 10, 100); err != nil || n != 0 {
		t.Fatalf("%d %v", n, err)
	}
	if n, err := s.PruneMessages(t.Context(), "p1", 2, 3); err != nil || n != 3 {
		t.Fatalf("batch %d %v", n, err)
	}
}

// KIN-553: old decided actions go unless their message is still in the chat; held ones are never pruned.
func TestPruneActionsKeepsLinkedAndHeld(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	seedChat(t, d)
	msg(t, d, "m1", "assistant", 0)
	old := time.Now().Add(-200 * 24 * time.Hour)
	act(t, d, "linked", "m1", "applied", old, "{}")
	act(t, d, "orphan", "gone", "applied", old, "{}")
	act(t, d, "nomsg", "", "rejected", old, "{}")
	act(t, d, "held", "gone", "pending_confirmation", old, "{}")
	act(t, d, "young", "gone", "applied", time.Now(), "{}")
	s := sqlite.New(d)
	if n, err := s.PruneActions(t.Context(), "p1", time.Now().Add(-90*24*time.Hour), 100); err != nil || n != 2 {
		t.Fatalf("%d %v", n, err)
	}
	if got := ids(t, d, `SELECT id FROM orchestrator_actions ORDER BY seq`); got != "linked,held,young" {
		t.Fatalf("kept %s", got)
	}
}

// KIN-553: a day-old held action is dismissed as expired with its payload intact and an audit entry (system actor);
// a younger one is untouched.
func TestExpireHeldAuditsAndKeepsPayload(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	seedChat(t, d)
	payload := `{"type":"create_task","title":"` + strings.Repeat("x", 3000) + `"}`
	act(t, d, "stale", "", "pending_confirmation", time.Now().Add(-48*time.Hour), payload)
	act(t, d, "fresh", "", "pending_confirmation", time.Now().Add(-time.Hour), "{}")
	svc := service(d, "z")
	r := &app.Retention{Repo: sqlite.New(d), Audit: svc.Audit, Tx: svc.Tx, Now: time.Now}
	if _, err := r.Purge(t.Context()); err != nil {
		t.Fatal(err)
	}
	var st, reason, pl string
	if err := d.QueryRowContext(t.Context(), `SELECT status, reason, payload FROM orchestrator_actions WHERE id='stale'`).Scan(&st, &reason, &pl); err != nil ||
		st != "dismissed" || reason != "expired" || pl != payload {
		t.Fatalf("%s %s %d %v", st, reason, len(pl), err)
	}
	if got := ids(t, d, `SELECT id FROM orchestrator_actions WHERE status='pending_confirmation'`); got != "fresh" {
		t.Fatalf("held %s", got)
	}
	if got := ids(t, d, `SELECT subject || ' ' || actor_type FROM audit_events WHERE kind = 'orchestrator.action_expired'`); got != "orchestrator_action:stale system" {
		t.Fatalf("audit %q", got)
	}
}

// KIN-553: dismiss versus confirm ordering. A person who decided first wins and nothing is audited as expired; an expired
// action answers a later confirm with ErrConflict (the HTTP 409).
func TestExpireVersusConfirmOrdering(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	seedChat(t, d)
	act(t, d, "a", "", "pending_confirmation", time.Now().Add(-48*time.Hour), `{"type":"create_task","title":"T"}`)
	act(t, d, "b", "", "pending_confirmation", time.Now().Add(-48*time.Hour), `{"type":"create_task","title":"T"}`)
	s := sqlite.New(d)
	if ok, err := s.ClaimAction(t.Context(), "a", domain.StatusPending, domain.StatusAccepted); err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	if ok, err := s.ExpireHeld(t.Context(), "a"); err != nil || ok {
		t.Fatalf("expiry beat a person: %v %v", ok, err)
	}
	if ok, err := s.ExpireHeld(t.Context(), "b"); err != nil || !ok {
		t.Fatalf("%v %v", ok, err)
	}
	p := auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	if _, err := service(d, "y").Confirm(t.Context(), p, "p1", "b", app.Seen{}); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("confirm after expiry: %v", err)
	}
}

// KIN-553: an unparseable or out-of-range setting falls back to the default and is logged.
func TestBadSettingWarnsAndFallsBack(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(t.Context(), `INSERT INTO settings(key, value, encrypted, updated_at) VALUES (?, CAST('7' AS BLOB), 0, 'x'), (?, CAST('abc' AS BLOB), 0, 'x')`,
		sqlite.SettingKeepMessages, sqlite.SettingKeepActionDays); err != nil {
		t.Fatal(err)
	}
	var buf strings.Builder
	pol, err := sqlite.NewLogging(d, slog.New(slog.NewTextHandler(&buf, nil))).Policy(t.Context())
	if err != nil || pol.KeepMessages != 0 || pol.KeepActionDays != 0 {
		t.Fatalf("%+v %v", pol, err)
	}
	if !strings.Contains(buf.String(), sqlite.SettingKeepMessages) || !strings.Contains(buf.String(), sqlite.SettingKeepActionDays) {
		t.Fatalf("no warning: %s", buf.String())
	}
}

// KIN-553: a whole pass uses the owner's setting, prunes, and leaves audit entries untouched.
func TestRetentionPassUsesSettingAndKeepsAudit(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	seedChat(t, d)
	for i := 0; i < 60; i++ {
		msg(t, d, fmt.Sprintf("s%d", i), "system", 0)
	}
	if _, err := d.ExecContext(t.Context(), `INSERT INTO settings(key, value, encrypted, updated_at) VALUES (?, CAST('50' AS BLOB), 0, 'x')`, sqlite.SettingKeepMessages); err != nil {
		t.Fatal(err)
	}
	p := auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	if _, err := service(d, "x").Submit(t.Context(), p, "p1", "", []byte(`{"type":"cancel_task","taskId":"x"}`)); err != nil {
		t.Fatal(err)
	}
	var before int
	_ = d.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_events`).Scan(&before)
	if before == 0 {
		t.Fatal("no audit entry recorded")
	}
	svc := service(d, "w")
	r := &app.Retention{Repo: sqlite.New(d), Audit: svc.Audit, Tx: svc.Tx, Now: time.Now}
	if n, err := r.Purge(t.Context()); err != nil || n < 10 {
		t.Fatalf("%d %v", n, err)
	}
	var c int
	_ = d.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_events`).Scan(&c)
	if c != before {
		t.Fatalf("audit rows %d", c)
	}
}

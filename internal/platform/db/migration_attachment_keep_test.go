package db

import (
	"testing"
	"time"
)

// KIN-297: an upgrade from a version without retention keeps the files it finds for 30 days from its first start; files
// sent later, drafts and files already removed get no hold.
func TestAttachmentKeepMigrationHoldsFilesFromBeforeRetention(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	ctx := t.Context()
	migrateBefore(t, d, "_attachment_keep_until.sql")
	file := func(id, message, created, purged string) string {
		return `INSERT INTO plan_discussion_attachments(id, task_id, message_id, uploaded_by, name, size, content_type, kind, sha256,
			created_at, purged_at) VALUES ('` + id + `', 't1', ` + message + `, 'u1', 'a.txt', 1, 'text/plain', 'text', 'ab', '` + created + `', ` + purged + `)`
	}
	execAll(t, d,
		"UPDATE schema_migrations SET applied_at = '2026-12-12T10:00:00Z' WHERE version = 62",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')",
		`INSERT INTO tasks(id, project_id, title, state, created_at, updated_at, version) VALUES ('t1', 'p1', 'T', 'COMPLETED', 'x', 'x', 1)`,
		`INSERT INTO plan_discussion_messages(id, task_id, role, author, plan_revision, text, status, sent_at, created_at, updated_at, version)
			VALUES ('m1', 't1', 'user', 'u1', 1, 'x', 'ANSWERED', 'x', 'x', 'x', 1)`,
		file("old", "'m1'", "2026-10-01T08:00:00.000000000Z", "NULL"),
		file("new", "'m1'", "2026-12-12T10:00:05.000000000Z", "NULL"),
		file("draft", "NULL", "2026-12-12T09:00:00.000000000Z", "NULL"),
		file("gone", "'m1'", "2026-10-01T08:00:00.000000000Z", "'2026-12-12T11:00:00.000000000Z'"),
	)
	if _, err := Migrate(ctx, d, Migrations()); err != nil {
		t.Fatal(err)
	}
	got := pairs(t, d, "SELECT id, coalesce(keep_until, '') FROM plan_discussion_attachments")
	want := map[string]string{"old": "2027-01-11T10:00:00.000000000Z", "new": "", "draft": "", "gone": ""}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s is kept until %q, want %q", id, got[id], w)
		}
	}
	if _, err := time.Parse(time.RFC3339Nano, got["old"]); err != nil {
		t.Error(err)
	}
}

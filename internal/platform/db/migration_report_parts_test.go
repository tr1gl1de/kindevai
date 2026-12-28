package db

import "testing"

// KIN-707: the documents of a report that runs during the upgrade survive the rebuild, and it has the one part it was
// started with; a report that waits is planned later.
func TestReportPartsMigrationKeepsDocuments(t *testing.T) {
	t.Parallel()
	d := openTemp(t)
	migrateBefore(t, d, "_report_parts.sql")
	execAll(t, d,
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x')",
		`INSERT INTO project_reports(id, project_id, created_by, title, brief, state, created_at, queued_at, updated_at, version) VALUES
			('run', 'p1', 'u1', 'T', 'B', 'running', 'x', 'x', 'x', 1), ('wait', 'p1', 'u1', 'T', 'B', 'queued', 'x', 'x', 'x', 1)`,
		"INSERT INTO project_report_documents(report_id, name, content) VALUES ('run', 'a.md', 'text')",
	)
	if _, err := Migrate(t.Context(), d, Migrations()); err != nil {
		t.Fatal(err)
	}
	if got := pairs(t, d, "SELECT id, parts_json FROM project_reports"); got["run"] != "[{}]" || got["wait"] != "[]" {
		t.Fatalf("parts %v", got)
	}
	if got := pairs(t, d, "SELECT report_id, repository || '|' || name || '|' || content FROM project_report_documents"); got["run"] != "|a.md|text" {
		t.Fatalf("documents %v", got)
	}
	execAll(t, d, "DELETE FROM projects")
	if left := pairs(t, d, "SELECT report_id, name FROM project_report_documents"); len(left) != 0 {
		t.Fatalf("after the project %v", left)
	}
}

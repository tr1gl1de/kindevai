package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/password"
)

// lastV010Migration is the newest migration of the release v0.1.0.
const lastV010Migration = "0044_plan_discussion_attachments.sql"

func v010Migrations(t testing.TB) fs.FS {
	t.Helper()
	names, err := fs.Glob(db.Migrations(), "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	out := fstest.MapFS{}
	for _, n := range names {
		if n > lastV010Migration {
			break
		}
		b, err := fs.ReadFile(db.Migrations(), n)
		if err != nil {
			t.Fatal(err)
		}
		out[n] = &fstest.MapFile{Data: b}
	}
	if len(out) != 44 {
		t.Fatalf("%d migrations of v0.1.0", len(out))
	}
	return out
}

// v010Installation fills dataDir with an installation of v0.1.0 that was in use: the YouTrack project yt and the
// projects web and api without YouTrack, tasks in every state, each with a plan, an execution, two steps with their
// attempts, a planning run and audit events.
func v010Installation(t testing.TB, dataDir string, tasks int) {
	t.Helper()
	ctx := t.Context()
	inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: dataDir, Migrations: v010Migrations(t)})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := inst.Close(); err != nil {
			t.Fatal(err)
		}
	}()
	hash, err := password.New(password.Params{MemoryKiB: 64, Iterations: 1, Parallelism: 1, MaxConcurrent: 1}).Hash(ctx, "correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := inst.DB.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', ?, 'owner', '2026-06-01T00:00:00Z')`, hash)
	exec(`INSERT INTO projects(id, slug, name, created_at) VALUES ('yt', 'shop', 'Shop', '2026-06-01T00:00:00Z'),
		('web', 'web', 'Web', '2026-06-02T00:00:00Z'), ('api', 'api', 'API', '2026-06-03T00:00:00Z')`)
	exec(`INSERT INTO project_youtrack(project_id, short_name, updated_at) VALUES ('yt', 'SHOP', '2026-06-01T00:00:00Z')`)
	exec(`WITH RECURSIVE n(x) AS (SELECT 0 UNION ALL SELECT x + 1 FROM n WHERE x + 1 < ?1),
		s(k, state) AS (VALUES (0, 'COMPLETED'), (1, 'CREATED'), (2, 'ANALYZING'), (3, 'READY'), (4, 'AWAITING_APPROVAL'),
			(5, 'RUNNING'), (6, 'VERIFYING'), (7, 'BLOCKED'), (8, 'FAILED'), (9, 'CANCELLED'))
		INSERT INTO tasks(id, project_id, title, youtrack_issue, state, block_reason, blocked_from, reason, plan_revision, created_by,
			created_at, updated_at, version)
		SELECT printf('t%06d', x), CASE x % 4 WHEN 0 THEN 'yt' WHEN 1 THEN 'api' ELSE 'web' END, 'Задача «' || x || '» & <b>more</b>',
			CASE WHEN x % 8 = 0 THEN 'SHOP-' || (x + 1) END, state, CASE state WHEN 'BLOCKED' THEN 'runner' END,
			CASE state WHEN 'BLOCKED' THEN 'RUNNING' END, 'r', 1, 'u1', strftime('%Y-%m-%dT%H:%M:%fZ', '2026-06-04', '+' || x || ' minutes'),
			strftime('%Y-%m-%dT%H:%M:%fZ', '2026-07-04', '+' || x || ' minutes'), 3
		FROM n JOIN s ON s.k = (x / 4) % 10`, tasks)
	exec(`INSERT INTO task_plan_revisions(task_id, revision, plan_json, plan_hash, risk, created_by, created_at)
		SELECT id, 1, '{"summary":"' || hex(randomblob(500)) || '"}', printf('%064d', rowid), 'L1', 'planner', created_at FROM tasks`)
	exec(`INSERT INTO executions(id, task_id, plan_revision, plan_hash, state, max_parallel, created_at, finished_at, version)
		SELECT 'e' || id, id, 1, printf('%064d', rowid), CASE state WHEN 'RUNNING' THEN 'RUNNING' ELSE 'SUCCEEDED' END, 2, created_at,
			CASE state WHEN 'RUNNING' THEN NULL ELSE updated_at END, 1 FROM tasks`)
	for _, pos := range []int{0, 1} {
		exec(`INSERT INTO workflow_steps(id, execution_id, position, step_key, title, repository, state, fence, runner_id)
			SELECT 's' || ?1 || id, id, ?1, 'step' || ?1, 'Step', 'acme/web', 'SUCCEEDED', 1, 'r1' FROM executions`, pos)
	}
	exec(`INSERT INTO step_attempts(step_id, number, runner_id, fence, state, started_at, finished_at)
		SELECT id, 1, 'r1', 1, 'SUCCEEDED', '2026-07-01T00:00:00Z', '2026-07-01T00:10:00Z' FROM workflow_steps`)
	exec(`INSERT INTO planning_runs(id, task_id, state, created_at, updated_at, version)
		SELECT 'p' || id, id, 'SUCCEEDED', created_at, created_at, 1 FROM tasks`)
	exec(`INSERT INTO audit_events(occurred_at, actor_type, actor_id, actor_label, kind, project_id, subject)
		SELECT 1780000000000 + rowid, 'user', 'u1', 'owner', 'workflow.task_created', project_id, 'task:' || id FROM tasks`)
}

// tableDump is a digest of each table's rows in the given columns (nil: the table's own), without the bookkeeping that
// every start writes (meta: the instance lease; a lost key check in it fails the start).
func tableDump(t testing.TB, d *sql.DB, columns map[string]string) (digests, cols map[string]string) {
	t.Helper()
	ctx := t.Context()
	list := func(q string, args ...any) []string {
		t.Helper()
		rows, err := d.QueryContext(ctx, q, args...)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		defer rows.Close()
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
		return out
	}
	cols = columns
	if cols == nil {
		cols = map[string]string{}
		for _, table := range list(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'
			AND name NOT IN ('schema_migrations', 'meta')`) {
			cols[table] = strings.Join(list(`SELECT 'quote("' || name || '")' FROM pragma_table_info(?)`, table), " || ',' || ")
		}
	}
	digests = map[string]string{}
	for table, c := range cols {
		h := sha256.New()
		rows := list(`SELECT ` + c + ` AS r FROM "` + table + `" ORDER BY r`)
		for _, r := range rows {
			_, _ = io.WriteString(h, r+"\n")
		}
		digests[table] = fmt.Sprintf("%d rows %x", len(rows), h.Sum(nil))
	}
	return digests, cols
}

func sameTables(t testing.TB, what string, want, got map[string]string) {
	t.Helper()
	for table, w := range want {
		if got[table] != w {
			t.Errorf("%s: table %s = %s, want %s", what, table, got[table], w)
		}
	}
}

// KIN-253: an installation of v0.1.0 with many tasks upgrades in one start: every row of every table is kept, the
// projects without YouTrack get a card per task, the YouTrack project none; the next start changes nothing. The real
// server then shows both kinds of project. BenchmarkUpgradeFromV010 measures the starts.
func TestUpgradeFromV010KeepsEverything(t *testing.T) {
	t.Parallel()
	tasks := 2000
	if raceEnabled { // the pure-Go SQLite driver is some thirty times slower
		tasks = 400
	}
	dataDir := t.TempDir()
	v010Installation(t, dataDir, tasks)
	ctx := t.Context()
	old, err := db.Open(ctx, bootstrap.DBPath(dataDir))
	if err != nil {
		t.Fatal(err)
	}
	before, columns := tableDump(t, old, nil)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	if len(before) < 30 || !strings.HasPrefix(before["tasks"], fmt.Sprintf("%d rows", tasks)) ||
		!strings.HasPrefix(before["workflow_steps"], fmt.Sprintf("%d rows", 2*tasks)) {
		t.Fatalf("seed: %v", before)
	}
	delete(before, "network_state") // KIN-289 raises the configuration revision, so that every runner gets its decision
	// KIN-436 adds one audit entry per project whose merges without CI change; the old ones stay (checked below).
	auditBefore := before["audit_events"]
	delete(before, "audit_events")

	start := func() (backup string, all map[string]string) {
		t.Helper()
		inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: dataDir})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := inst.Close(); err != nil {
				t.Fatal(err)
			}
		}()
		kept, _ := tableDump(t, inst.DB, columns)
		delete(kept, "audit_events")
		sameTables(t, "after the upgrade", before, kept)
		var old, notes, projects int
		if err := inst.DB.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM audit_events WHERE kind != 'autonomy.ci_default_changed'),
			(SELECT count(*) FROM audit_events WHERE kind = 'autonomy.ci_default_changed'),
			(SELECT count(*) FROM projects)`).Scan(&old, &notes, &projects); err != nil ||
			!strings.HasPrefix(auditBefore, fmt.Sprintf("%d rows", old)) || notes != projects {
			t.Fatalf("audit: %d old (%s before), %d notes for %d projects, %v", old, auditBefore, notes, projects, err)
		}
		var bad int
		if err := inst.DB.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM tasks t WHERE t.project_id != 'yt' AND NOT EXISTS (SELECT 1 FROM tracker_issues i
				WHERE i.id = t.local_issue_id AND i.project_id = t.project_id AND i.title = t.title)) +
			(SELECT count(*) FROM tasks WHERE project_id = 'yt' AND local_issue_id IS NOT NULL) +
			(SELECT count(*) FROM tracker_issues WHERE project_id = 'yt') +
			abs((SELECT count(*) FROM tracker_issues) - ?) +
			(SELECT count(*) FROM pragma_foreign_key_check)`, tasks*3/4).Scan(&bad); err != nil || bad != 0 {
			t.Fatalf("%d tasks or cards are wrong, %v", bad, err)
		}
		all, _ = tableDump(t, inst.DB, nil)
		return inst.PreMigrationBackup, all
	}
	backup, first := start()
	if backup == "" {
		t.Error("no backup was taken before the migrations")
	}
	backup, second := start()
	if backup != "" {
		t.Errorf("a start without migrations took a backup: %s", backup)
	}
	sameTables(t, "after the second start", first, second)

	base, stop := startServe(t, dataDir)
	defer stop()
	client := newClient(t)
	do := func(method, path, body string, out any) {
		t.Helper()
		req, _ := http.NewRequestWithContext(ctx, method, base+path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s %s = %d %s", method, path, resp.StatusCode, b)
		}
		if out != nil {
			if err := json.Unmarshal(b, out); err != nil {
				t.Fatal(err)
			}
		}
	}
	do("POST", "/api/auth/login", `{"login":"owner","password":"correct horse battery"}`, nil)
	type board struct {
		Provider string `json:"provider"`
		Columns  []struct {
			Category string `json:"category"`
			Count    int    `json:"count"`
		} `json:"columns"`
		Issues []struct {
			Key  string `json:"key"`
			Task *struct {
				State string `json:"state"`
			} `json:"task"`
		} `json:"issues"`
	}
	var web, shop board
	do("GET", "/api/projects/web/board", "", &web)
	total := 0
	for _, c := range web.Columns {
		total += c.Count
	}
	if web.Provider != "local" || total != tasks/2 || len(web.Issues) == 0 || web.Issues[0].Task == nil {
		t.Errorf("web's board: provider %s, %d cards", web.Provider, total)
	}
	do("GET", "/api/projects/yt/board", "", &shop)
	if shop.Provider != "youtrack" || len(shop.Issues) != 0 {
		t.Errorf("shop's board: provider %s, %d cards", shop.Provider, len(shop.Issues))
	}
	var list struct {
		Tasks []struct {
			YouTrackIssue string `json:"youtrackIssue"`
		} `json:"tasks"`
	}
	do("GET", "/api/tasks?projectId=yt", "", &list)
	linked := 0
	for _, task := range list.Tasks {
		if strings.HasPrefix(task.YouTrackIssue, "SHOP-") {
			linked++
		}
	}
	if len(list.Tasks) == 0 || linked == 0 {
		t.Errorf("shop's tasks: %d, %d with their YouTrack issue", len(list.Tasks), linked)
	}
}

// BenchmarkUpgradeFromV010 measures the first start after the upgrade (its backup and the migrations) and the next one.
//
//	go test -run - -bench UpgradeFromV010 -benchtime 3x ./cmd/ai-platform/
func BenchmarkUpgradeFromV010(b *testing.B) {
	var first, next time.Duration
	for b.Loop() {
		dataDir := b.TempDir()
		v010Installation(b, dataDir, 20_000)
		for _, took := range []*time.Duration{&first, &next} {
			start := time.Now()
			inst, err := bootstrap.Run(context.Background(), bootstrap.Options{DataDir: dataDir})
			if err != nil {
				b.Fatal(err)
			}
			*took += time.Since(start)
			if err := inst.Close(); err != nil {
				b.Fatal(err)
			}
		}
	}
	b.ReportMetric(float64(first.Milliseconds())/float64(b.N), "upgrade-ms")
	b.ReportMetric(float64(next.Milliseconds())/float64(b.N), "restart-ms")
}

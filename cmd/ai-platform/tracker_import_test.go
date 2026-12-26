package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	trackerhttp "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
	trackerdb "github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// fakeTracker is a YouTrack server with issues of the project SHOP. It only answers reads: anything else is recorded
// as a write.
type fakeTracker struct {
	mu       sync.Mutex
	issues   []map[string]any            // in creation order; "resolved" non-nil = closed
	comments map[string][]map[string]any // by internal id
	status   int                         // answer every request with this status when set
	failFrom int                         // with status: only from this issue read on (1-based)
	reads    int                         // issue reads
	broken   string                      // answer 500 for this issue (internal id)
	hidden   bool                        // the token lost the project: no issue is readable, the query is refused
	pageCap  int                         // at most so many issues per page when set
	writes   []string
	queries  []string
}

func ytIssue(n int, state string, more map[string]any) map[string]any {
	i := map[string]any{"id": fmt.Sprintf("2-%d", n), "idReadable": fmt.Sprintf("SHOP-%d", n), "summary": fmt.Sprintf("Issue %d", n),
		"project": map[string]any{"shortName": "SHOP"}, "resolved": nil, "attachments": []any{}, "comments": []any{}, "links": []any{},
		"tags": []any{}, "visibility": map[string]any{"$type": "UnlimitedVisibility"}, "customFields": []any{
			map[string]any{"$type": "StateIssueCustomField", "name": "Stage", "value": map[string]any{"name": state}}}}
	for k, v := range more {
		i[k] = v
	}
	return i
}

func ytLink(direction, name, st, ts string, to ...int) map[string]any {
	issues := []any{}
	for _, n := range to {
		issues = append(issues, map[string]any{"id": fmt.Sprintf("2-%d", n)})
	}
	return map[string]any{"direction": direction, "issues": issues,
		"linkType": map[string]any{"name": name, "sourceToTarget": st, "targetToSource": ts}}
}

func (f *fakeTracker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Method != http.MethodGet {
		f.writes = append(f.writes, r.Method+" "+r.URL.Path)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Authorization") != "Bearer perm:test-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	q := r.URL.Query()
	skip, _ := strconv.Atoi(q.Get("$skip"))
	top, _ := strconv.Atoi(q.Get("$top"))
	page := func(all []map[string]any) {
		all = all[min(skip, len(all)):]
		_ = json.NewEncoder(w).Encode(all[:min(top, len(all))])
	}
	rest, one := strings.CutPrefix(r.URL.Path, "/api/issues/")
	id, comments := strings.CutSuffix(rest, "/comments")
	if one && !comments {
		f.reads++
	}
	if f.hidden {
		w.WriteHeader(map[bool]int{true: http.StatusNotFound, false: http.StatusBadRequest}[one])
		return
	}
	if one && id == f.broken {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if f.pageCap > 0 && !one {
		top = min(top, f.pageCap)
	}
	if f.status != 0 && (f.failFrom == 0 || f.reads >= f.failFrom) {
		w.WriteHeader(f.status)
		return
	}
	switch {
	case r.URL.Path == "/api/issues":
		f.queries = append(f.queries, q.Get("query"))
		open := []map[string]any{}
		for _, i := range f.issues {
			if i["resolved"] == nil {
				open = append(open, i)
			}
		}
		page(open)
	case comments:
		page(f.comments[id])
	case one:
		n, _ := strconv.Atoi(strings.TrimPrefix(id, "2-"))
		if n >= 1 && n <= len(f.issues) && f.issues[n-1]["id"] == id { // the usual place of a large project's issue
			_ = json.NewEncoder(w).Encode(f.issues[n-1])
			return
		}
		for _, i := range f.issues {
			if i["id"] == id {
				_ = json.NewEncoder(w).Encode(i)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeTracker) set(fn func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn()
}

// importEnv is a project p1 on the built-in board, linked to the fake YouTrack's SHOP, wired as main does.
type importEnv struct {
	t    testing.TB
	inst *bootstrap.Installation
	yt   *fakeTracker
	msg  *messagingModule
	trk  *trackerModule
	h    http.Handler
}

var importPeople = map[string]auth.Principal{
	"owner":  {UserID: "u1", Login: "owner", Owner: true},
	"admin":  {UserID: "u2", Login: "admin"},
	"member": {UserID: "u3", Login: "member"},
}

func newImportEnv(t testing.TB, issues ...map[string]any) *importEnv {
	t.Helper()
	ctx := t.Context()
	inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: newDataDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', '2026-12-01T10:00:00Z')",
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u2', 'admin', 'h', 'user', '2026-12-01T10:00:00Z')",
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u3', 'member', 'h', 'user', '2026-12-01T10:00:00Z')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'demo', 'Demo', '2026-12-01T10:00:00Z')",
		"INSERT INTO project_memberships(project_id, user_id, role, created_at) VALUES ('p1', 'u2', 'project_admin', '2026-12-01T10:00:00Z')",
		"INSERT INTO project_memberships(project_id, user_id, role, created_at) VALUES ('p1', 'u3', 'member', '2026-12-01T10:00:00Z')",
	} {
		if _, err := inst.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	e := &importEnv{t: t, inst: inst, yt: &fakeTracker{issues: issues, comments: map[string][]map[string]any{}}}
	srv := httptest.NewServer(e.yt)
	t.Cleanup(srv.Close)
	integ := e.wire()
	owner := importPeople["owner"]
	if _, err := integ.Service.ConfigureYouTrack(ctx, owner, srv.URL, "perm:test-token"); err != nil {
		t.Fatal(err)
	}
	if _, err := integ.Service.BindYouTrackProject(ctx, owner, "p1", "SHOP", ""); err != nil {
		t.Fatal(err)
	}
	e.settings(func(s *trackerhttp.TrackerSettingsRequest) { s.Provider = "local" })
	return e
}

// wire builds the modules on the installation's database, like a (re)started process.
func (e *importEnv) wire() *integrationsModule {
	e.t.Helper()
	logger := slog.New(slog.DiscardHandler)
	e.msg = newMessaging(e.inst, logger)
	audit := newAudit(e.inst, logger)
	integ := newIntegrations(e.inst, e.msg, audit, "", logger)
	id, err := newIdentity(e.t.Context(), e.inst, audit, e.msg.Outbox, logger)
	if err != nil {
		e.t.Fatal(err)
	}
	e.trk = newTracker(e.inst, id, audit, logger)
	e.trk.Service.Workflow = noTasks{}
	mux := http.NewServeMux()
	e.trk.HTTP.Register(mux)
	wireTrackerImport(e.trk, e.inst, e.msg, integ).Register(mux)
	e.h = mux
	return integ
}

type noTasks struct{}

func (noTasks) StartForIssue(context.Context, trackerapp.RunRequest) (string, error) {
	return "", fmt.Errorf("an import must not start the agent")
}
func (noTasks) Tasks(context.Context, []string) (map[string]trackerapp.TaskSummary, error) {
	return nil, nil
}
func (noTasks) ActiveTasks(context.Context, string) ([]string, error) { return nil, nil }

func (e *importEnv) do(user, method, path, body string, status int, out any) string {
	e.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(auth.WithPrincipal(r.Context(), importPeople[user]))
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code != status {
		e.t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, status, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			e.t.Fatal(err)
		}
	}
	return w.Body.String()
}

const importPath = "/api/projects/p1/tracker/import"

func (e *importEnv) settings(change func(*trackerhttp.TrackerSettingsRequest)) {
	e.t.Helper()
	var v trackerhttp.TrackerSettingsView
	e.do("owner", "GET", "/api/projects/p1/tracker", "", 200, &v)
	req := trackerhttp.TrackerSettingsRequest{Version: v.Version, Provider: v.Provider, Key: v.Key, StateMap: v.StateMap}
	for _, c := range v.Columns {
		req.Columns = append(req.Columns, trackerhttp.ColumnRequest{ID: c.ID, Name: c.Name, Category: c.Category})
	}
	change(&req)
	b, _ := json.Marshal(req)
	e.do("owner", "PUT", "/api/projects/p1/tracker", string(b), 200, nil)
}

func (e *importEnv) poll(times int) {
	e.t.Helper()
	for range times {
		if _, err := e.msg.Outbox.Poll(e.t.Context()); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *importEnv) drain() {
	e.t.Helper()
	for range 200 {
		n, err := e.msg.Outbox.Poll(e.t.Context())
		if err != nil {
			e.t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
	e.t.Fatal("the outbox does not run dry")
}

func (e *importEnv) status() trackerhttp.ImportStatusView {
	e.t.Helper()
	var v trackerhttp.ImportStatusView
	e.do("admin", "GET", importPath, "", 200, &v)
	return v
}

// preview lists the open issues and returns the finished preview.
func (e *importEnv) preview() *trackerhttp.ImportView {
	e.t.Helper()
	e.do("admin", "POST", importPath+"/preview", "", 202, nil)
	e.drain()
	v := e.status()
	if v.Import == nil || v.Import.State != "ready" {
		e.t.Fatalf("preview = %+v", v.Import)
	}
	return v.Import
}

func (e *importEnv) start(id string, columns map[string]string) {
	e.t.Helper()
	b, _ := json.Marshal(trackerhttp.StartImportRequest{ImportID: id, StateColumns: columns})
	e.do("admin", "POST", importPath+"/start", string(b), 202, nil)
}

// run previews and imports everything.
func (e *importEnv) run() *trackerhttp.ImportView {
	e.t.Helper()
	e.start(e.preview().ID, nil)
	e.drain()
	v := e.status().Import
	if v.State != "completed" {
		e.t.Fatalf("import = %+v", v)
	}
	return v
}

func (e *importEnv) card(key string) trackerhttp.IssueView {
	e.t.Helper()
	var v trackerhttp.IssueView
	e.do("member", "GET", "/api/issues/"+key, "", 200, &v)
	return v
}

func (e *importEnv) count(query string) int {
	e.t.Helper()
	var n int
	if err := e.inst.DB.QueryRowContext(e.t.Context(), query).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func (e *importEnv) column(category string) string {
	e.t.Helper()
	var v trackerhttp.TrackerSettingsView
	e.do("member", "GET", "/api/projects/p1/tracker", "", 200, &v)
	for _, c := range v.Columns {
		if c.Category == category {
			return c.ID
		}
	}
	e.t.Fatalf("no %s column", category)
	return ""
}

func (e *importEnv) checkReadOnly() {
	e.t.Helper()
	e.yt.mu.Lock()
	defer e.yt.mu.Unlock()
	if len(e.yt.writes) != 0 {
		e.t.Fatalf("YouTrack was written to: %v", e.yt.writes)
	}
}

// KIN-252: the preview counts the open issues per state with a suggested column and what stays behind; the import
// makes cards with all their data, links them and keeps the source; nothing is written to YouTrack.
func TestImportYouTrackIssues(t *testing.T) {
	t.Parallel()
	rich := ytIssue(1, "In Progress", map[string]any{
		"summary": "Pay by card", "description": "## Goal\r\n  - keep `layout`\ntoken ghp_" + strings.Repeat("a1B2", 9) + " here",
		"attachments": []any{map[string]any{"id": "1-1"}, map[string]any{"id": "1-2"}},
		"comments":    []any{map[string]any{"id": "7-1"}, map[string]any{"id": "7-2"}, map[string]any{"id": "7-3"}},
		"tags":        []any{map[string]any{"name": "Backend"}, map[string]any{"name": "backend"}, map[string]any{"name": "urgent"}},
		"customFields": []any{
			map[string]any{"$type": "SingleEnumIssueCustomField", "name": "Priority", "value": map[string]any{"name": "Major"}},
			map[string]any{"$type": "StateIssueCustomField", "name": "State", "value": map[string]any{"name": "In Progress"}},
			map[string]any{"$type": "SimpleIssueCustomField", "name": "Due", "value": 1732450000123},
			map[string]any{"$type": "PeriodIssueCustomField", "name": "Estimation", "value": map[string]any{"minutes": 150}}},
		"links": []any{ytLink("INWARD", "Depend", "is required for", "depends on", 2), ytLink("BOTH", "Relates", "relates to", "", 3),
			ytLink("OUTWARD", "Subtask", "parent for", "subtask of", 99), ytLink("OUTWARD", "Duplicate", "is duplicated by", "duplicates")}})
	e := newImportEnv(t, rich,
		ytIssue(2, "Open", map[string]any{"links": []any{ytLink("OUTWARD", "Depend", "is required for", "depends on", 1)}}),
		ytIssue(3, "Weird state", nil),
		ytIssue(4, "Open", map[string]any{"visibility": map[string]any{"$type": "LimitedVisibility"}, "summary": "Salaries"}),
		ytIssue(99, "Fixed", map[string]any{"resolved": 1732450000123}))
	e.yt.comments["2-1"] = []map[string]any{
		{"text": "First <script>alert(1)</script>", "created": 1732450000000, "author": map[string]any{"login": "jdoe", "fullName": "Jane Doe"}},
		{"text": "only for managers", "created": 1732450001000, "author": map[string]any{"login": "boss"}, "visibility": map[string]any{"$type": "LimitedVisibility"}},
		{"text": "removed", "created": 1732450002000, "deleted": true, "author": map[string]any{"login": "jdoe"}},
	}

	p := e.preview()
	if p.Counts.Found != 4 || p.Counts.Pending != 3 || p.Counts.Skipped != 1 || p.Counts.Attachments != 2 || p.Truncated {
		t.Fatalf("preview counts = %+v", p.Counts)
	}
	if len(p.Skipped) != 1 || p.Skipped[0] != (trackerhttp.ImportSkippedView{Key: "SHOP-4", Reason: "restricted"}) {
		t.Fatalf("skipped = %+v", p.Skipped)
	}
	want := []trackerhttp.ImportStateView{{Name: "In Progress", Count: 1, ColumnID: e.column("in_progress")},
		{Name: "Open", Count: 1, ColumnID: e.column("todo")}, {Name: "Weird state", Count: 1, ColumnID: e.column("backlog")}}
	if fmt.Sprint(p.States) != fmt.Sprint(want) {
		t.Fatalf("states = %+v, want %+v", p.States, want)
	}
	if e.count("SELECT count(*) FROM tracker_issues") != 0 {
		t.Fatal("the preview created cards")
	}
	if q := e.yt.queries[0]; q != "project: {SHOP} #Unresolved sort by: created asc" {
		t.Fatalf("query = %q", q)
	}

	e.start(p.ID, map[string]string{"Weird state": e.column("review")}) // the person picks another column
	e.drain()
	v := e.status().Import
	if v.State != "completed" || v.Counts.Imported != 3 || v.Counts.Comments != 1 || v.Counts.CommentsSkipped != 1 ||
		v.Counts.Links != 2 || v.Counts.LinksSkipped != 1 || v.FinishedAt == nil {
		t.Fatalf("import = %+v", v)
	}
	c := e.card("DEMO-1")
	if c.Title != "Pay by card" || c.Priority != "high" || c.EstimateMinutes == nil || *c.EstimateMinutes != 150 ||
		c.ColumnID != e.column("in_progress") || len(c.LabelIDs) != 2 || c.Assignee != "" {
		t.Fatalf("card = %+v", c)
	}
	if !strings.HasPrefix(c.Description, "## Goal\n  - keep `layout`\n") || strings.Contains(c.Description, "ghp_") {
		t.Fatalf("description = %q", c.Description)
	}
	if c.Source == nil || c.Source.Key != "SHOP-1" || !strings.HasSuffix(c.Source.Href, "/issue/SHOP-1") {
		t.Fatalf("source = %+v", c.Source)
	}
	if len(c.Links) != 2 || c.Links[0].Kind != "blocked_by" || c.Links[0].Issue.Key != "DEMO-2" || c.Links[1].Kind != "relates" {
		t.Fatalf("links = %+v", c.Links)
	}
	if got := e.card("DEMO-3").ColumnID; got != e.column("review") {
		t.Fatalf("chosen column ignored: %s", got)
	}
	var comments []trackerhttp.CommentView
	e.do("member", "GET", "/api/issues/DEMO-1/comments", "", 200, &comments)
	if len(comments) != 1 || comments[0].AuthorKind != "system" || comments[0].AuthorName != "" ||
		!strings.HasPrefix(comments[0].Body, "> YouTrack · Jane Doe · 2024-11-24 12:06 UTC\n\nFirst") {
		t.Fatalf("comments = %+v", comments)
	}
	for _, secret := range []string{"Salaries", "only for managers"} {
		if n := e.count("SELECT (SELECT count(*) FROM tracker_issues WHERE title LIKE '%" + secret + "%') + (SELECT count(*) FROM tracker_comments WHERE body LIKE '%" + secret + "%')"); n != 0 {
			t.Errorf("restricted text %q is on the board", secret)
		}
	}
	for _, kind := range []string{"tracker.provider_switched", "tracker.import_started", "tracker.import_finished"} {
		if e.count("SELECT count(*) FROM audit_events WHERE kind = '"+kind+"'") != 1 {
			t.Errorf("audit: no single %s", kind)
		}
	}
	if e.count(`SELECT count(*) FROM audit_events WHERE kind = 'tracker.import_finished' AND details LIKE '%"imported":"3"%'`) != 1 {
		t.Error("audit: the finished import does not count the cards")
	}
	e.checkReadOnly()
}

// KIN-687 AC4: a subtask link becomes a parent link once, whichever end is read first; a second parent and a cycle, which the
// board does not have, become "relates".
func TestImportKeepsParentsAndSubtasks(t *testing.T) {
	t.Parallel()
	sub := func(dir string, to ...int) map[string]any {
		return ytLink(dir, "Subtask", "parent for", "subtask of", to...)
	}
	links := func(ls ...any) map[string]any { return map[string]any{"links": ls} }
	e := newImportEnv(t,
		ytIssue(1, "Open", links(sub("OUTWARD", 2, 3))),
		ytIssue(2, "Open", links(sub("INWARD", 1))),
		ytIssue(3, "Open", links(sub("INWARD", 1, 4), sub("OUTWARD", 1))),
		ytIssue(4, "Open", links(sub("OUTWARD", 3))))
	if v := e.run(); v.Counts.Imported != 4 || v.Counts.LinksSkipped != 0 {
		t.Fatalf("import = %+v", v.Counts)
	}
	for key, want := range map[string]string{
		"DEMO-1": "parent DEMO-2, parent DEMO-3, relates DEMO-3",
		"DEMO-2": "subtask DEMO-1",
		"DEMO-3": "relates DEMO-1, subtask DEMO-1, relates DEMO-4",
		"DEMO-4": "relates DEMO-3",
	} {
		got := []string{}
		for _, l := range e.card(key).Links {
			got = append(got, l.Kind+" "+l.Issue.Key)
		}
		slices.SortFunc(got, func(a, b string) int {
			ka, ia, _ := strings.Cut(a, " ")
			kb, ib, _ := strings.Cut(b, " ")
			return cmp.Or(strings.Compare(ia, ib), strings.Compare(ka, kb))
		})
		if s := strings.Join(got, ", "); s != want {
			t.Errorf("%s: %s, want %s", key, s, want)
		}
	}
	// The agent's tools say whose parent it is.
	task, err := builtInTasks{e.trk.Service}.Task(t.Context(), importPeople["member"], "p1", "DEMO-1")
	if err != nil || len(task.Links) != 3 || task.Links[0].Relation != "parent_of" {
		t.Errorf("the task for the agent: %+v, %v", task.Links, err)
	}
	if task, err = (builtInTasks{e.trk.Service}).Task(t.Context(), importPeople["member"], "p1", "DEMO-2"); err != nil ||
		len(task.Links) != 1 || task.Links[0].Relation != "subtask_of" {
		t.Errorf("the subtask for the agent: %+v, %v", task.Links, err)
	}
	e.checkReadOnly()
}

// KIN-252: importing again creates no duplicates, leaves local edits alone and does not bring back a deleted card
// or a removed link.
func TestImportAgainOnlyAddsNewIssues(t *testing.T) {
	t.Parallel()
	dep := func(dir string, to int) map[string]any {
		return map[string]any{"links": []any{ytLink(dir, "Depend", "is required for", "depends on", to)}}
	}
	e := newImportEnv(t, ytIssue(1, "Open", dep("OUTWARD", 2)), ytIssue(2, "Open", dep("INWARD", 1)), ytIssue(3, "Open", nil))
	e.run()
	c := e.card("DEMO-1")
	e.do("member", "PATCH", "/api/issues/DEMO-1", fmt.Sprintf(`{"version":%d,"title":"Edited here"}`, c.Version), 200, nil)
	e.do("member", "DELETE", "/api/issues/DEMO-1/links", `{"kind":"blocks","issueKey":"DEMO-2"}`, 204, nil)
	e.do("owner", "DELETE", "/api/issues/DEMO-3?version=1", "", 204, nil)
	e.yt.set(func() {
		e.yt.issues[0]["summary"] = "Changed in YouTrack"
		e.yt.issues[0]["idReadable"] = "SHOP-100" // the readable id may change, the internal one does not
		e.yt.issues = append(e.yt.issues, ytIssue(4, "Open", dep("OUTWARD", 1)))
	})
	v := e.run()
	if v.Counts.Imported != 1 || v.Counts.Existing != 2 || v.Counts.Deleted != 1 || v.Counts.Links != 1 {
		t.Fatalf("second import = %+v", v.Counts)
	}
	if n := e.count("SELECT count(*) FROM tracker_issues"); n != 3 {
		t.Fatalf("cards = %d, want 3", n)
	}
	if c := e.card("DEMO-1"); c.Title != "Edited here" || len(c.Links) != 1 || c.Links[0].Issue.Key != "DEMO-4" {
		t.Fatalf("local changes lost: %q, links %+v", c.Title, c.Links)
	}
	e.checkReadOnly()
}

// KIN-252: an import continues after a restart in the middle, in bounded steps, without importing anything twice;
// an issue closed meanwhile is left out.
func TestImportContinuesAfterARestart(t *testing.T) {
	t.Parallel()
	var issues []map[string]any
	for n := 1; n <= 105; n++ { // more than one preview page
		issues = append(issues, ytIssue(n, "Open", nil))
	}
	e := newImportEnv(t, issues...)
	p := e.preview()
	if p.Counts.Pending != 105 || len(e.yt.queries) != 3 {
		t.Fatalf("preview = %+v in %d pages", p.Counts, len(e.yt.queries))
	}
	e.yt.set(func() { e.yt.issues[104]["resolved"] = 1732450000123 })
	e.start(p.ID, nil)
	e.poll(2)
	if n := e.count("SELECT count(*) FROM tracker_issues"); n != 20 {
		t.Fatalf("after two steps: %d cards, want 20", n)
	}
	e.do("admin", "POST", importPath+"/preview", "", 409, nil) // one at a time
	e.wire()                                                   // the process restarts
	e.drain()
	v := e.status().Import
	if v.State != "completed" || v.Counts.Imported != 104 || v.Counts.Skipped != 1 || v.Skipped[0].Reason != "resolved" {
		t.Fatalf("import = %+v", v)
	}
	if n := e.count("SELECT count(DISTINCT title) FROM tracker_issues"); n != 104 {
		t.Fatalf("cards = %d, want 104", n)
	}
	if e.yt.reads != 105 {
		t.Fatalf("issue reads = %d, want 105", e.yt.reads)
	}
}

// KIN-252: an outage is retried by the outbox; a refused token stops the import, which can be continued; neither
// touches the board's provider or the cards already created.
func TestImportSurvivesYouTrackErrors(t *testing.T) {
	t.Parallel()
	var issues []map[string]any
	for n := 1; n <= 12; n++ {
		issues = append(issues, ytIssue(n, "Open", nil))
	}
	e := newImportEnv(t, issues...)
	e.start(e.preview().ID, nil)
	e.yt.set(func() { e.yt.status, e.yt.failFrom = 503, 5 })
	e.poll(2) // four issues, then nothing: the message waits for its retry
	v := e.status().Import
	if v.State != "importing" || v.Counts.Imported != 4 || v.Counts.Pending != 8 {
		t.Fatalf("during the outage = %+v", v)
	}
	e.yt.set(func() { e.yt.status = 401 })
	due := func() {
		if _, err := e.inst.DB.ExecContext(t.Context(), "UPDATE outbox_events SET next_attempt_at = 0 WHERE status = 'pending'"); err != nil {
			t.Fatal(err)
		}
	}
	due()
	e.poll(1)
	v = e.status().Import
	if v.State != "failed" || v.Error != "source_refused" || !v.CanContinue || v.Counts.Imported != 4 {
		t.Fatalf("refused = %+v", v)
	}
	if e.count("SELECT count(*) FROM audit_events WHERE kind = 'tracker.import_failed'") != 1 {
		t.Error("audit: no tracker.import_failed")
	}
	var s trackerhttp.TrackerSettingsView
	e.do("member", "GET", "/api/projects/p1/tracker", "", 200, &s)
	if s.Provider != "local" {
		t.Fatalf("provider = %s", s.Provider)
	}
	e.yt.set(func() { e.yt.status = 0 })
	e.start(v.ID, nil)
	e.drain()
	if v = e.status().Import; v.State != "completed" || v.Counts.Imported != 12 || v.Error != "" {
		t.Fatalf("continued = %+v", v)
	}
	if n := e.count("SELECT count(*) FROM tracker_issues"); n != 12 {
		t.Fatalf("cards = %d, want 12", n)
	}
}

// KIN-252: an operator's retry of the dead message continues the import as well.
func TestImportContinuesWhenTheDeadMessageIsRetried(t *testing.T) {
	t.Parallel()
	e := newImportEnv(t, ytIssue(1, "Open", nil))
	e.start(e.preview().ID, nil)
	e.yt.set(func() { e.yt.status = 401 })
	e.poll(1)
	dead, err := e.msg.Outbox.Dead(t.Context(), 10)
	if err != nil || len(dead) != 1 || e.status().Import.State != "failed" {
		t.Fatalf("dead = %+v, %v", dead, err)
	}
	e.yt.set(func() { e.yt.status = 0 })
	if err := e.msg.Outbox.Retry(t.Context(), dead[0].ID); err != nil {
		t.Fatal(err)
	}
	e.drain()
	if v := e.status().Import; v.State != "completed" || v.Counts.Imported != 1 {
		t.Fatalf("import = %+v", v)
	}
}

// KIN-252: only the Owner and the project admin import, only into the built-in board, only from the linked YouTrack
// project; a project linked elsewhere or switched back stops a running import; cancel keeps what is there.
func TestImportRulesAndCancel(t *testing.T) {
	t.Parallel()
	var issues []map[string]any
	for n := 1; n <= 25; n++ {
		issues = append(issues, ytIssue(n, "Open", nil))
	}
	e := newImportEnv(t, issues...)
	for _, c := range [][2]string{{"GET", ""}, {"POST", "/preview"}, {"POST", "/start"}, {"POST", "/cancel"}} {
		e.do("member", c[0], importPath+c[1], `{}`, 403, nil)
	}
	e.do("admin", "POST", importPath+"/start", `{"importId":"x"}`, 409, nil)
	e.do("admin", "POST", importPath+"/cancel", "", 409, nil)
	p := e.preview()
	e.do("admin", "POST", importPath+"/start", `{"importId":"another"}`, 409, nil)
	e.do("admin", "POST", importPath+"/start", `{"importId":"`+p.ID+`","stateColumns":{"Open":"nope"}}`, 422, nil)

	e.start(p.ID, nil)
	e.poll(1)
	var v trackerhttp.ImportStatusView
	e.do("admin", "POST", importPath+"/cancel", "", 200, &v)
	e.drain()
	if v = e.status(); v.Import.State != "cancelled" || v.Import.CanContinue || e.count("SELECT count(*) FROM tracker_issues") != 10 {
		t.Fatalf("cancelled = %+v", v.Import)
	}

	p = e.preview() // what is left
	if p.Counts.Pending != 15 || p.Counts.Existing != 10 {
		t.Fatalf("preview after a cancel = %+v", p.Counts)
	}
	e.start(p.ID, nil)
	e.poll(1)
	e.settings(func(s *trackerhttp.TrackerSettingsRequest) { s.Provider = "youtrack" })
	e.drain()
	v = e.status()
	if v.Available || v.Reason != "not_local_tracker" || v.Import.State != "failed" || v.Import.Error != "not_local_tracker" ||
		e.count("SELECT count(*) FROM tracker_issues") != 20 {
		t.Fatalf("after the switch = %+v, %+v", v, v.Import)
	}
	e.do("admin", "POST", importPath+"/preview", "", 409, nil)
	if _, err := e.inst.DB.ExecContext(t.Context(), "DELETE FROM project_youtrack"); err != nil {
		t.Fatal(err)
	}
	e.settings(func(s *trackerhttp.TrackerSettingsRequest) { s.Provider = "local" })
	if v = e.status(); v.Available || v.Reason != "not_linked" {
		t.Fatalf("unlinked = %+v", v)
	}
	if body := e.do("admin", "POST", importPath+"/preview", "", 409, nil); !strings.Contains(body, "not_linked") {
		t.Fatalf("preview of an unlinked project = %s", body)
	}
}

// KIN-252: the agent's context of an imported card has the imported comments, as untrusted text with their author.
func TestImportedCommentsReachTheAgentContext(t *testing.T) {
	t.Parallel()
	e := newImportEnv(t, ytIssue(1, "Open", map[string]any{"comments": []any{map[string]any{"id": "7-1"}}}))
	e.yt.comments["2-1"] = []map[string]any{{"text": "Use the new API", "created": 1732450000000, "author": map[string]any{"login": "jdoe"}}}
	e.run()
	sync := trackerapp.AgentSync{Repo: trackerdb.New(e.inst.DB), Now: time.Now}
	text, err := sync.Context(t.Context(), "p1", "DEMO-1")
	if err != nil || !strings.Contains(text, "Use the new API") || !strings.Contains(text, "jdoe") {
		t.Fatalf("context = %q, %v", text, err)
	}
}

// KIN-252 (review): links wait with the card, so those of a cancelled import are added by the next one.
func TestLinksOfACancelledImportAreAddedByTheNext(t *testing.T) {
	t.Parallel()
	var issues []map[string]any
	for n := 1; n <= 12; n++ {
		issues = append(issues, ytIssue(n, "Open", nil))
	}
	issues[0]["links"] = []any{ytLink("OUTWARD", "Depend", "is required for", "depends on", 2, 12)}
	e := newImportEnv(t, issues...)
	e.start(e.preview().ID, nil)
	e.poll(1)
	e.do("admin", "POST", importPath+"/cancel", "", 200, nil)
	e.drain()
	if c := e.card("DEMO-1"); len(c.Links) != 0 {
		t.Fatalf("links after the cancel = %+v", c.Links)
	}
	if v := e.run(); v.Counts.Imported != 2 || v.Counts.Links != 2 {
		t.Fatalf("next import = %+v", v.Counts)
	}
	if c := e.card("DEMO-1"); len(c.Links) != 2 || c.Links[0].Kind != "blocks" {
		t.Fatalf("links = %+v", c.Links)
	}
}

// KIN-252 (review): an issue YouTrack keeps failing to return does not stop the import for good.
func TestImportLeavesOutAnUnreadableIssue(t *testing.T) {
	t.Parallel()
	e := newImportEnv(t, ytIssue(1, "Open", nil), ytIssue(2, "Open", nil), ytIssue(3, "Open", nil))
	p := e.preview()
	e.yt.set(func() { e.yt.broken = "2-1" })
	exhaust := func() trackerhttp.ImportView {
		t.Helper()
		for range 40 {
			if v := e.status().Import; v.State == "failed" || v.State == "completed" {
				return *v
			}
			if _, err := e.inst.DB.ExecContext(t.Context(), "UPDATE outbox_events SET next_attempt_at = 0 WHERE status = 'pending'"); err != nil {
				t.Fatal(err)
			}
			e.msg.Outbox.Health().Success("youtrack") // the circuit's cooldown is over
			e.poll(1)
		}
		t.Fatal("the import neither fails nor completes")
		return trackerhttp.ImportView{}
	}
	e.start(p.ID, nil)
	if v := exhaust(); v.State != "failed" || v.Error != "source_unavailable" || v.Counts.Pending != 3 {
		t.Fatalf("first time = %+v", v)
	}
	e.start(p.ID, nil)
	if v := exhaust(); v.State != "failed" || v.Counts.Imported != 2 || v.Counts.Skipped != 1 {
		t.Fatalf("second time = %+v", v)
	}
	e.start(p.ID, nil)
	if v := exhaust(); v.State != "completed" || len(v.Skipped) != 1 || v.Skipped[0].Key != "SHOP-1" {
		t.Fatalf("third time = %+v", v)
	}
}

// KIN-252 (review): a server that caps its pages does not shorten the list; an unknown visibility is restricted.
func TestImportPreviewReadsEveryPage(t *testing.T) {
	t.Parallel()
	var issues []map[string]any
	for n := 1; n <= 60; n++ {
		issues = append(issues, ytIssue(n, "Open", nil))
	}
	issues[59]["visibility"] = map[string]any{"$type": "SomethingNew"}
	e := newImportEnv(t, issues...)
	e.yt.set(func() { e.yt.pageCap = 25 })
	if p := e.preview(); p.Counts.Pending != 59 || p.Counts.Skipped != 1 || p.Skipped[0].Reason != "restricted" {
		t.Fatalf("preview = %+v", p.Counts)
	}
}

// KIN-252 (review): an import stops, with the right reason, when its project can no longer be read, YouTrack is
// disconnected or the person who started it lost the role; nothing is skipped for it.
func TestImportStopsWhenAccessIsLost(t *testing.T) {
	t.Parallel()
	exec := func(q string) func(*importEnv) {
		return func(e *importEnv) {
			if _, err := e.inst.DB.ExecContext(e.t.Context(), q); err != nil {
				e.t.Fatal(err)
			}
		}
	}
	for code, lose := range map[string]func(*importEnv){
		"source_refused":       func(e *importEnv) { e.yt.set(func() { e.yt.hidden = true }) },
		"forbidden":            exec("UPDATE project_memberships SET role = 'member' WHERE user_id = 'u2'"),
		"source_not_connected": exec("DELETE FROM integration_secrets"),
		"source_changed":       exec("UPDATE project_youtrack SET short_name = 'OTHER'"),
	} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			e := newImportEnv(t, ytIssue(1, "Open", nil))
			e.start(e.preview().ID, nil)
			lose(e)
			e.drain()
			var v trackerhttp.ImportStatusView
			e.do("owner", "GET", importPath, "", 200, &v)
			if v.Import.State != "failed" || v.Import.Error != code || v.Import.Counts.Pending != 1 || v.Import.Counts.Skipped != 0 {
				t.Fatalf("import = %+v", v.Import)
			}
		})
	}
}

// BenchmarkImport10k previews and imports a project at the board's limit (KIN-253): 10 000 issues with a description and
// two comments, a link each, in four states. It reports the longest transaction-holding step too, since everything else
// the Control Plane writes waits for it.
//
//	go test -run - -bench Import10k -benchtime 1x ./cmd/ai-platform/
func BenchmarkImport10k(b *testing.B) {
	states := []string{"Backlog", "To do", "Develop", "Review"}
	issues := make([]map[string]any, 0, tracker.MaxIssuesPerProject)
	for n := 1; n <= tracker.MaxIssuesPerProject; n++ {
		comment := func(id string) map[string]any {
			return map[string]any{"id": id, "text": strings.Repeat("A comment. ", 30), "created": 1767261600000,
				"deleted": false, "author": map[string]any{"fullName": "Jane Doe"}, "visibility": map[string]any{"$type": "UnlimitedVisibility"}}
		}
		more := map[string]any{"description": strings.Repeat("Some text. ", 100),
			"comments": []any{comment(fmt.Sprintf("4-%d", 2*n)), comment(fmt.Sprintf("4-%d", 2*n+1))}}
		if n > 1 {
			more["links"] = []any{ytLink("OUTWARD", "Relates", "relates to", "relates to", n-1)}
		}
		issues = append(issues, ytIssue(n, states[n%len(states)], more))
	}
	for b.Loop() {
		e := newImportEnv(b, issues...)
		phase := func(name string) {
			start, longest := time.Now(), time.Duration(0)
			for {
				at := time.Now()
				n, err := e.msg.Outbox.Poll(b.Context())
				if err != nil {
					b.Fatal(err)
				}
				longest = max(longest, time.Since(at))
				if n == 0 {
					break
				}
			}
			b.ReportMetric(time.Since(start).Seconds(), name+"-s")
			b.ReportMetric(float64(longest.Milliseconds()), name+"-longest-step-ms")
		}
		e.do("admin", "POST", importPath+"/preview", "", 202, nil)
		phase("preview")
		e.start(e.status().Import.ID, nil)
		phase("import")
		if v := e.status().Import; v.State != "completed" || e.count("SELECT count(*) FROM tracker_issues") != len(issues) ||
			e.count("SELECT count(*) FROM tracker_links") != len(issues)-1 {
			b.Fatalf("import = %+v", v)
		}
	}
}

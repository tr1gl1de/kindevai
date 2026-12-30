package httpapi

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

type person struct {
	id, login string
	owner     bool
	role      map[string]projects.Role // project -> role
}

var people = map[string]person{
	"owner": {id: "u-owner", login: "owner", owner: true},
	"admin": {id: "u-admin", login: "admin", role: map[string]projects.Role{"p1": projects.RoleProjectAdmin}},
	"alice": {id: "u-alice", login: "alice", role: map[string]projects.Role{"p1": projects.RoleMember}},
	"bob":   {id: "u-bob", login: "bob", role: map[string]projects.Role{"p1": projects.RoleMember}},
	"eve":   {id: "u-eve", login: "eve", role: map[string]projects.Role{"p2": projects.RoleMember}},
}

func byID(id string) (person, bool) {
	for _, p := range people {
		if p.id == id {
			return p, true
		}
	}
	return person{}, false
}

// fakeProjects is the projects context as the tracker sees it: access, project slugs and assignable people.
type fakeProjects struct{ slugs map[string]string }

func (f fakeProjects) Access(_ context.Context, a projects.Actor, projectID string) (projects.Access, error) {
	if _, ok := f.slugs[projectID]; !ok {
		return projects.Access{}, domain.ErrNotFound
	}
	p, _ := byID(a.UserID)
	r, member := p.role[projectID]
	acc := projects.NewAccess(a, r, member)
	if !acc.CanView() {
		return projects.Access{}, domain.ErrNotFound
	}
	return acc, nil
}

func (f fakeProjects) Project(_ context.Context, id string) (app.ProjectInfo, error) {
	s, ok := f.slugs[id]
	if !ok {
		return app.ProjectInfo{}, domain.ErrNotFound
	}
	return app.ProjectInfo{Slug: s}, nil
}

func (fakeProjects) Names(_ context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range ids {
		if p, ok := byID(id); ok {
			out[id] = p.login
		}
	}
	return out, nil
}

func (fakeProjects) CanAssign(_ context.Context, projectID, userID string) (bool, error) {
	p, ok := byID(userID)
	if !ok {
		return false, nil
	}
	_, member := p.role[projectID]
	return p.owner || member, nil
}

// fakeWorkflow reports the workflow tasks of cards.
type fakeWorkflow struct {
	tasks     map[string]app.TaskSummary
	byID      map[string]app.TaskSummary // task id -> task (KIN-246)
	cancelled []string
	active    []string
}

func (w *fakeWorkflow) TasksByID(_ context.Context, ids []string) (map[string]app.TaskSummary, error) {
	out := map[string]app.TaskSummary{}
	for _, id := range ids {
		if t, ok := w.byID[id]; ok {
			out[id] = t
		}
	}
	return out, nil
}

func (w *fakeWorkflow) StartForIssue(context.Context, app.RunRequest) (string, error) { return "", nil }
func (w *fakeWorkflow) Tasks(_ context.Context, ids []string) (map[string]app.TaskSummary, error) {
	out := map[string]app.TaskSummary{}
	for _, id := range ids {
		if t, ok := w.tasks[id]; ok {
			out[id] = t
		}
	}
	return out, nil
}
func (w *fakeWorkflow) ActiveTasks(context.Context, string) ([]string, error) { return w.active, nil }
func (w *fakeWorkflow) CancelForIssue(_ context.Context, issueID string, _ projects.Actor) error {
	w.cancelled = append(w.cancelled, issueID)
	t := w.tasks[issueID]
	t.State = "CANCELLED"
	w.tasks[issueID] = t
	return nil
}

type env struct {
	t   *testing.T
	h   http.Handler
	mux *http.ServeMux
	db  *sql.DB
	wf  *fakeWorkflow
	svc *app.Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d := dbtest.Open(t)
	ctx := t.Context()
	for _, p := range people {
		role := map[bool]string{true: "owner", false: "user"}[p.owner]
		if _, err := d.ExecContext(ctx, "INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES (?, ?, 'h', ?, 'x')", p.id, p.login, role); err != nil {
			t.Fatal(err)
		}
	}
	slugs := map[string]string{"p1": "demo", "p2": "other", "p3": "de-mo"}
	for id, slug := range slugs {
		if _, err := d.ExecContext(ctx, "INSERT INTO projects(id, slug, name, created_at) VALUES (?, ?, ?, 'x')", id, slug, slug); err != nil {
			t.Fatal(err)
		}
	}
	var n atomic.Int64
	wf := &fakeWorkflow{tasks: map[string]app.TaskSummary{}}
	fp := fakeProjects{slugs: slugs}
	svc := &app.Service{Repo: sqlite.New(d), Access: fp, Projects: fp, People: fp, Workflow: wf,
		Tx: db.Transactor{DB: d}, Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Now: time.Now,
		NewID: func() string { return fmt.Sprintf("id%03d", n.Add(1)) }}
	mux := http.NewServeMux()
	(&Handler{Service: svc, CreateLimiter: ratelimit.New(ratelimit.Config{Burst: 1000, Every: time.Minute, MaxKeys: 100}, time.Now)}).Register(mux)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p, ok := people[r.Header.Get("X-Test-User")]; ok {
			r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{UserID: p.id, Login: p.login, Owner: p.owner}))
		}
		mux.ServeHTTP(w, r)
	})
	return &env{t: t, h: h, mux: mux, db: d, wf: wf, svc: svc}
}

func (e *env) do(user, method, path string, body any, hdr ...string) *httptest.ResponseRecorder {
	e.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			e.t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	r := httptest.NewRequest(method, path, rd)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Test-User", user)
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

// doOn is do on another handler of the same service.
func (e *env) doOn(mux http.Handler, user, method, path string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	h := e.h
	defer func() { e.h = h }()
	e.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := people[user]
		mux.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{UserID: p.id, Login: p.login, Owner: p.owner})))
	})
	return e.do(user, method, path, body)
}

func (e *env) ok(w *httptest.ResponseRecorder, status int, out any) {
	e.t.Helper()
	if w.Code != status {
		e.t.Fatalf("status = %d, want %d: %s", w.Code, status, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			e.t.Fatalf("decoding %s: %v", w.Body, err)
		}
	}
}

func errCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var b struct{ Error, Message, Field string }
	_ = json.Unmarshal(w.Body.Bytes(), &b)
	if b.Error == "validation" {
		return b.Field + ":" + b.Message
	}
	return b.Error
}

func (e *env) create(user, project string, req CreateIssueRequest) IssueView {
	e.t.Helper()
	var v IssueView
	e.ok(e.do(user, "POST", "/api/projects/"+project+"/issues", req), http.StatusCreated, &v)
	return v
}

func (e *env) settings(user, project string) TrackerSettingsView {
	e.t.Helper()
	var s TrackerSettingsView
	e.ok(e.do(user, "GET", "/api/projects/"+project+"/tracker", nil), http.StatusOK, &s)
	return s
}

func (e *env) column(project string, cat domain.Category) string {
	e.t.Helper()
	for _, c := range e.settings("owner", project).Columns {
		if c.Category == string(cat) {
			return c.ID
		}
	}
	e.t.Fatalf("no %s column", cat)
	return ""
}

func (e *env) history(key string) []IssueEventView {
	e.t.Helper()
	var h []IssueEventView
	e.ok(e.do("owner", "GET", "/api/issues/"+key+"/history", nil), http.StatusOK, &h)
	return h
}

func hasEvent(h []IssueEventView, field string) bool {
	for _, ev := range h {
		if ev.Field == field {
			return true
		}
	}
	return false
}

func (e *env) auditKinds() []string {
	e.t.Helper()
	rows, err := e.db.QueryContext(e.t.Context(), "SELECT kind FROM audit_events ORDER BY id")
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func TestSettingsBootstrapForNewProject(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.settings("alice", "p1")
	if s.Key != "DEMO" || s.Provider != "local" || s.KeyLocked || len(s.Columns) != 6 {
		t.Fatalf("settings = %+v", s)
	}
	cats := []string{}
	for _, c := range s.Columns {
		cats = append(cats, c.Category)
	}
	if strings.Join(cats, ",") != "backlog,todo,in_progress,review,blocked,done" {
		t.Fatalf("default columns = %v", cats)
	}
	// "de-mo" derives the same key: the second project takes a unique one.
	if s3 := e.settings("owner", "p3"); s3.Key != "DEMO2" {
		t.Fatalf("clashing key = %q, want DEMO2", s3.Key)
	}
	if again := e.settings("alice", "p1"); again.Columns[0].ID != s.Columns[0].ID {
		t.Fatal("bootstrap ran twice")
	}
}

func TestCreateIssueGetsPerProjectKeys(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a := e.create("alice", "p1", CreateIssueRequest{Title: "First", Description: "## Goal", Priority: "high",
		Assignee: "agent"})
	b := e.create("alice", "p1", CreateIssueRequest{Title: "Second"})
	o := e.create("eve", "p2", CreateIssueRequest{Title: "Other"})
	if a.Key != "DEMO-1" || b.Key != "DEMO-2" || o.Key != "OTHER-1" {
		t.Fatalf("keys = %s %s %s", a.Key, b.Key, o.Key)
	}
	if a.ColumnID != e.column("p1", domain.CategoryBacklog) || a.Priority != "high" || a.Assignee != "agent" ||
		a.Version != 1 || a.Description != "## Goal" || a.CreatedByName != "alice" {
		t.Fatalf("created = %+v", a)
	}
	if b.Rank <= a.Rank {
		t.Fatalf("a new card goes to the end of the column: %q after %q", b.Rank, a.Rank)
	}
	if !hasEvent(e.history("DEMO-1"), "created") {
		t.Fatal("no created event")
	}
	if !contains(e.auditKinds(), app.KindIssueCreated) {
		t.Fatal("no audit event")
	}
	if !e.settings("owner", "p1").KeyLocked {
		t.Fatal("key is locked once the project has cards")
	}
	var got IssueView
	e.ok(e.do("bob", "GET", "/api/issues/DEMO-1", nil), http.StatusOK, &got)
	if got.Title != "First" || got.CanManage || got.CanRun {
		t.Fatalf("member view = %+v", got)
	}
	e.ok(e.do("admin", "GET", "/api/issues/DEMO-1", nil), http.StatusOK, &got)
	if !got.CanManage || !got.CanRun {
		t.Fatalf("admin view = %+v", got)
	}
}

func TestCreateIssueValidation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for name, tc := range map[string]struct {
		req  CreateIssueRequest
		want string
	}{
		"empty title":      {CreateIssueRequest{Title: "  "}, "title:title_format"},
		"long title":       {CreateIssueRequest{Title: strings.Repeat("x", 201)}, "title:title_format"},
		"bad priority":     {CreateIssueRequest{Title: "x", Priority: "urgent"}, "priority:priority"},
		"non-member":       {CreateIssueRequest{Title: "x", Assignee: "user:u-eve"}, "assignee:assignee_not_member"},
		"unknown label":    {CreateIssueRequest{Title: "x", LabelIDs: []string{"nope"}}, "labelIds:label_unknown"},
		"foreign column":   {CreateIssueRequest{Title: "x", ColumnID: "nope"}, "columnId:column_unknown"},
		"negative minutes": {CreateIssueRequest{Title: "x", EstimateMinutes: ptr(-5)}, "estimateMinutes:estimate"},
	} {
		w := e.do("alice", "POST", "/api/projects/p1/issues", tc.req)
		if w.Code != http.StatusUnprocessableEntity || errCode(t, w) != tc.want {
			t.Errorf("%s: %d %s, want 422 %s", name, w.Code, w.Body, tc.want)
		}
	}
	if v := e.create("alice", "p1", CreateIssueRequest{Title: "ok", Assignee: "user:u-bob"}); v.AssigneeName != "bob" {
		t.Fatalf("assignee name = %q", v.AssigneeName)
	}
}

func ptr[T any](v T) *T { return &v }

func TestPatchIssueOptimisticVersion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.create("alice", "p1", CreateIssueRequest{Title: "First", EstimateMinutes: ptr(60)})
	var v IssueView
	e.ok(e.do("bob", "PATCH", "/api/issues/DEMO-1", PatchIssueRequest{Version: 1, Title: ptr("Renamed"),
		Priority: ptr("critical"), EstimateMinutes: ptr(-1), Description: ptr("body")}), http.StatusOK, &v)
	if v.Title != "Renamed" || v.Priority != "critical" || v.EstimateMinutes != nil || v.Version != 2 || v.Description != "body" {
		t.Fatalf("patched = %+v", v)
	}
	w := e.do("alice", "PATCH", "/api/issues/DEMO-1", PatchIssueRequest{Version: 1, Title: ptr("Stale")})
	if w.Code != http.StatusConflict || errCode(t, w) != "conflict" {
		t.Fatalf("stale version = %d %s", w.Code, w.Body)
	}
	h := e.history("DEMO-1")
	for _, f := range []string{"title", "priority", "estimate", "description"} {
		if !hasEvent(h, f) {
			t.Errorf("no %s event in %+v", f, h)
		}
	}
	for _, ev := range h {
		if ev.Field == "title" && (ev.Old != "First" || ev.New != "Renamed" || ev.Actor != "user:u-bob") {
			t.Errorf("title event = %+v", ev)
		}
	}
}

func TestMoveIssueRankAndConflict(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a := e.create("alice", "p1", CreateIssueRequest{Title: "A"})
	b := e.create("alice", "p1", CreateIssueRequest{Title: "B"})
	c := e.create("alice", "p1", CreateIssueRequest{Title: "C"})
	doing := e.column("p1", domain.CategoryInProgress)
	var v IssueView
	e.ok(e.do("bob", "POST", "/api/issues/DEMO-1/move", MoveIssueRequest{ColumnID: doing, Version: a.Version}), http.StatusOK, &v)
	if v.ColumnID != doing || v.Version != a.Version+1 {
		t.Fatalf("moved = %+v", v)
	}
	// C goes between A's old neighbours B... and to the top of its column: before B.
	e.ok(e.do("bob", "POST", "/api/issues/DEMO-3/move", MoveIssueRequest{ColumnID: c.ColumnID, BeforeID: b.ID,
		Version: c.Version}), http.StatusOK, &v)
	if v.Rank >= b.Rank {
		t.Fatalf("C rank %q is not before B %q", v.Rank, b.Rank)
	}
	w := e.do("bob", "POST", "/api/issues/DEMO-1/move", MoveIssueRequest{ColumnID: c.ColumnID, Version: a.Version})
	if w.Code != http.StatusConflict {
		t.Fatalf("stale move = %d %s", w.Code, w.Body)
	}
	w = e.do("bob", "POST", "/api/issues/DEMO-2/move", MoveIssueRequest{ColumnID: "nope", Version: b.Version})
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown column = %d %s", w.Code, w.Body)
	}
	h := e.history("DEMO-1")
	found := false
	for _, ev := range h {
		found = found || (ev.Field == "column" && ev.Old == "Backlog" && ev.New == "In progress")
	}
	if !found {
		t.Fatalf("no column event: %+v", h)
	}
	if !contains(e.auditKinds(), app.KindIssueMoved) {
		t.Fatal("no move audit")
	}
}

func TestMoveManyTimesToOneSpotRespreads(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	first := e.create("alice", "p1", CreateIssueRequest{Title: "anchor"})
	second := e.create("alice", "p1", CreateIssueRequest{Title: "next"})
	todo := e.column("p1", domain.CategoryTodo)
	ids := []string{first.ID, second.ID}
	for _, id := range ids {
		var v IssueView
		key := map[string]string{first.ID: "DEMO-1", second.ID: "DEMO-2"}[id]
		e.ok(e.do("alice", "GET", "/api/issues/"+key, nil), http.StatusOK, &v)
		e.ok(e.do("alice", "POST", "/api/issues/"+key+"/move", MoveIssueRequest{ColumnID: todo, Version: v.Version}), http.StatusOK, nil)
	}
	// insert right after "anchor" again and again: the gap shrinks until the column is respread.
	for i := range 400 {
		v := e.create("alice", "p1", CreateIssueRequest{Title: fmt.Sprint("n", i)})
		w := e.do("alice", "POST", "/api/issues/"+v.Key+"/move", MoveIssueRequest{ColumnID: todo, AfterID: first.ID,
			Version: v.Version})
		e.ok(w, http.StatusOK, nil)
	}
	var board BoardView
	e.ok(e.do("alice", "GET", "/api/projects/p1/board", nil), http.StatusOK, &board)
	var order []string
	for _, c := range board.Issues {
		if c.ColumnID == todo {
			order = append(order, c.Title)
		}
	}
	if len(order) != 402 || order[0] != "anchor" || order[1] != "n399" || order[401] != "next" {
		t.Fatalf("order head/tail = %v … %v", order[:3], order[len(order)-1])
	}
}

func TestRBAC(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	v := e.create("alice", "p1", CreateIssueRequest{Title: "A"})
	for _, tc := range []struct {
		user, method, path string
		body               any
		want               int
	}{
		{"eve", "GET", "/api/projects/p1/board", nil, http.StatusNotFound},
		{"eve", "GET", "/api/issues/DEMO-1", nil, http.StatusNotFound},
		{"eve", "POST", "/api/projects/p1/issues", CreateIssueRequest{Title: "x"}, http.StatusNotFound},
		{"eve", "PATCH", "/api/issues/DEMO-1", PatchIssueRequest{Version: 1, Title: ptr("x")}, http.StatusNotFound},
		{"eve", "GET", "/api/projects/p1/tracker", nil, http.StatusNotFound},
		{"alice", "DELETE", "/api/issues/DEMO-1?version=1", nil, http.StatusForbidden},
		{"alice", "PUT", "/api/projects/p1/tracker", TrackerSettingsRequest{Key: "NEW"}, http.StatusForbidden},
		{"alice", "GET", "/api/issues/NOPE-1", nil, http.StatusNotFound},
		{"", "GET", "/api/projects/p1/board", nil, http.StatusUnauthorized},
	} {
		if w := e.do(tc.user, tc.method, tc.path, tc.body); w.Code != tc.want {
			t.Errorf("%s %s %s = %d %s, want %d", tc.user, tc.method, tc.path, w.Code, w.Body, tc.want)
		}
	}
	w := e.do("admin", "DELETE", fmt.Sprintf("/api/issues/DEMO-1?version=%d", v.Version), nil)
	if w.Code != http.StatusNoContent {
		t.Fatalf("admin delete = %d %s", w.Code, w.Body)
	}
	if w := e.do("admin", "GET", "/api/issues/DEMO-1", nil); w.Code != http.StatusNotFound {
		t.Fatalf("deleted card = %d", w.Code)
	}
	if !contains(e.auditKinds(), app.KindIssueDeleted) {
		t.Fatal("no delete audit")
	}
}

func TestDeleteRefusesActiveTask(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	v := e.create("alice", "p1", CreateIssueRequest{Title: "A"})
	e.wf.tasks[v.ID] = app.TaskSummary{TaskID: "t1", State: "RUNNING"}
	w := e.do("owner", "DELETE", "/api/issues/DEMO-1?version=1", nil)
	if w.Code != http.StatusConflict || errCode(t, w) != "active_task" {
		t.Fatalf("delete with active task = %d %s", w.Code, w.Body)
	}
}

func TestMoveWithActiveTaskNeedsCancel(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	v := e.create("alice", "p1", CreateIssueRequest{Title: "A", ColumnID: e.column("p1", domain.CategoryInProgress)})
	e.wf.tasks[v.ID] = app.TaskSummary{TaskID: "t1", State: "RUNNING"}
	review := e.column("p1", domain.CategoryReview)
	var moved IssueView
	e.ok(e.do("alice", "POST", "/api/issues/DEMO-1/move", MoveIssueRequest{ColumnID: review, Version: v.Version}), http.StatusOK, &moved)
	todo := e.column("p1", domain.CategoryTodo)
	w := e.do("alice", "POST", "/api/issues/DEMO-1/move", MoveIssueRequest{ColumnID: todo, Version: moved.Version})
	if w.Code != http.StatusConflict || errCode(t, w) != "active_task" {
		t.Fatalf("move to todo with an active task = %d %s", w.Code, w.Body)
	}
	e.ok(e.do("alice", "POST", "/api/issues/DEMO-1/move", MoveIssueRequest{ColumnID: todo, Version: moved.Version,
		CancelTask: true}), http.StatusOK, nil)
	if len(e.wf.cancelled) != 1 {
		t.Fatalf("cancelled = %v", e.wf.cancelled)
	}
}

func TestLinksAndCycles(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, title := range []string{"A", "B", "C"} {
		e.create("alice", "p1", CreateIssueRequest{Title: title})
	}
	e.create("eve", "p2", CreateIssueRequest{Title: "foreign"})
	e.ok(e.do("alice", "POST", "/api/issues/DEMO-1/links", AddLinkRequest{Kind: "blocks", IssueKey: "DEMO-2"}), http.StatusNoContent, nil)
	e.ok(e.do("alice", "POST", "/api/issues/DEMO-3/links", AddLinkRequest{Kind: "blocked_by", IssueKey: "DEMO-2"}), http.StatusNoContent, nil)
	e.ok(e.do("alice", "POST", "/api/issues/DEMO-3/links", AddLinkRequest{Kind: "relates", IssueKey: "DEMO-1"}), http.StatusNoContent, nil)
	// C blocks A would close A -> B -> C -> A.
	w := e.do("alice", "POST", "/api/issues/DEMO-3/links", AddLinkRequest{Kind: "blocks", IssueKey: "DEMO-1"})
	if w.Code != http.StatusUnprocessableEntity || errCode(t, w) != "to:link_cycle" {
		t.Fatalf("cycle = %d %s", w.Code, w.Body)
	}
	for name, req := range map[string]AddLinkRequest{
		"self":    {Kind: "blocks", IssueKey: "DEMO-1"},
		"foreign": {Kind: "blocks", IssueKey: "OTHER-1"},
		"kind":    {Kind: "duplicates", IssueKey: "DEMO-2"},
	} {
		if w := e.do("alice", "POST", "/api/issues/DEMO-1/links", req); w.Code != http.StatusUnprocessableEntity &&
			w.Code != http.StatusNotFound {
			t.Errorf("%s link = %d %s", name, w.Code, w.Body)
		}
	}
	var c IssueView
	e.ok(e.do("alice", "GET", "/api/issues/DEMO-3", nil), http.StatusOK, &c)
	if len(c.Links) != 2 || len(c.BlockedBy) != 1 || c.BlockedBy[0] != "DEMO-2" {
		t.Fatalf("links of C = %+v, blockedBy %v", c.Links, c.BlockedBy)
	}
	var board BoardView
	e.ok(e.do("alice", "GET", "/api/projects/p1/board?blocked=true", nil), http.StatusOK, &board)
	if len(board.Issues) != 2 {
		t.Fatalf("blocked filter = %d cards", len(board.Issues))
	}
	// B done: C is no longer blocked.
	var b IssueView
	e.ok(e.do("alice", "GET", "/api/issues/DEMO-2", nil), http.StatusOK, &b)
	e.ok(e.do("alice", "POST", "/api/issues/DEMO-2/move", MoveIssueRequest{ColumnID: e.column("p1", domain.CategoryDone),
		Version: b.Version}), http.StatusOK, nil)
	c = IssueView{} // omitempty fields would keep their old values
	e.ok(e.do("alice", "GET", "/api/issues/DEMO-3", nil), http.StatusOK, &c)
	if len(c.BlockedBy) != 0 {
		t.Fatalf("blockedBy after done = %v", c.BlockedBy)
	}
	for _, l := range c.Links {
		if l.Kind == "blocked_by" && !l.Issue.Done {
			t.Fatalf("link = %+v", l)
		}
	}
	e.ok(e.do("alice", "DELETE", "/api/issues/DEMO-3/links", AddLinkRequest{Kind: "blocked_by", IssueKey: "DEMO-2"}), http.StatusNoContent, nil)
	if !hasEvent(e.history("DEMO-3"), "link") {
		t.Fatal("no link event")
	}
}

// KIN-687 AC1, AC2: parent and subtask links use the routes and rights of the other kinds; a card has one parent at most and
// is never above itself. Each end shows its own side, and nothing is blocked by it.
func TestParentAndSubtaskLinks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, title := range []string{"Epic", "Story", "Step", "Other"} {
		e.create("alice", "p1", CreateIssueRequest{Title: title})
	}
	link := func(method, key, kind, other string) *httptest.ResponseRecorder {
		return e.do("alice", method, "/api/issues/"+key+"/links", AddLinkRequest{Kind: kind, IssueKey: other})
	}
	links := func(key string) string {
		var v IssueView
		e.ok(e.do("alice", "GET", "/api/issues/"+key, nil), http.StatusOK, &v)
		if len(v.BlockedBy) != 0 {
			t.Errorf("%s is blocked by %v", key, v.BlockedBy)
		}
		out := []string{}
		for _, l := range v.Links {
			out = append(out, fmt.Sprintf("%s %s %s %v", l.Kind, l.Issue.Key, l.Issue.Title, l.Issue.Done))
		}
		return strings.Join(out, ", ")
	}
	e.ok(link("POST", "DEMO-1", "parent", "DEMO-2"), http.StatusNoContent, nil)
	e.ok(link("POST", "DEMO-3", "subtask", "DEMO-2"), http.StatusNoContent, nil)
	if got := links("DEMO-1"); got != "parent DEMO-2 Story false" {
		t.Errorf("epic: %s", got)
	}
	if got := links("DEMO-2"); got != "subtask DEMO-1 Epic false, parent DEMO-3 Step false" {
		t.Errorf("story: %s", got)
	}
	for _, c := range []struct {
		key, kind, other string
		status           int
		code             string
	}{
		{"DEMO-4", "parent", "DEMO-3", http.StatusUnprocessableEntity, "issueKey:has_parent"},
		{"DEMO-3", "subtask", "DEMO-4", http.StatusUnprocessableEntity, "issueKey:has_parent"},
		{"DEMO-3", "parent", "DEMO-1", http.StatusUnprocessableEntity, "to:parent_cycle"},
		{"DEMO-1", "subtask", "DEMO-2", http.StatusUnprocessableEntity, "to:parent_cycle"},
		{"DEMO-2", "subtask", "DEMO-1", http.StatusConflict, "link_exists"},
	} {
		if w := link("POST", c.key, c.kind, c.other); w.Code != c.status || errCode(t, w) != c.code {
			t.Errorf("%s %s %s = %d %s, want %d %s", c.key, c.kind, c.other, w.Code, w.Body, c.status, c.code)
		}
	}
	if w := e.do("eve", "POST", "/api/issues/DEMO-4/links", AddLinkRequest{Kind: "subtask", IssueKey: "DEMO-1"}); w.Code != http.StatusNotFound {
		t.Errorf("another project's member = %d %s", w.Code, w.Body)
	}
	var story []string
	for _, ev := range e.history("DEMO-2") {
		if ev.Field == "link" {
			story = append(story, ev.New)
		}
	}
	if got := strings.Join(story, ", "); got != "subtask DEMO-1, parent DEMO-3" {
		t.Errorf("history: %s", got)
	}
	// Taken off from either end; the card is then free for another parent.
	e.ok(link("DELETE", "DEMO-2", "parent", "DEMO-3"), http.StatusNoContent, nil)
	if w := link("DELETE", "DEMO-3", "subtask", "DEMO-2"); w.Code != http.StatusNotFound {
		t.Errorf("removed twice = %d", w.Code)
	}
	e.ok(link("POST", "DEMO-4", "parent", "DEMO-3"), http.StatusNoContent, nil)
	if got := links("DEMO-3"); got != "subtask DEMO-4 Other false" {
		t.Errorf("step: %s", got)
	}
}

// KIN-278: the board also says which open cards a card holds up, whatever the filter hides.
func TestBoardNamesTheCardsACardBlocks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, title := range []string{"A", "B", "C"} {
		e.create("alice", "p1", CreateIssueRequest{Title: title})
	}
	for _, key := range []string{"DEMO-3", "DEMO-2"} {
		e.ok(e.do("alice", "POST", "/api/issues/DEMO-1/links", AddLinkRequest{Kind: "blocks", IssueKey: key}), http.StatusNoContent, nil)
	}
	blocks := func(query string) map[string][]string {
		t.Helper()
		var b BoardView
		e.ok(e.do("alice", "GET", "/api/projects/p1/board"+query, nil), http.StatusOK, &b)
		out := map[string][]string{}
		for _, c := range b.Issues {
			out[c.Key] = c.Blocks
		}
		return out
	}
	done := func(key string) {
		t.Helper()
		var v IssueView
		e.ok(e.do("alice", "GET", "/api/issues/"+key, nil), http.StatusOK, &v)
		e.ok(e.do("alice", "POST", "/api/issues/"+key+"/move", MoveIssueRequest{ColumnID: e.column("p1", domain.CategoryDone),
			Version: v.Version}), http.StatusOK, nil)
	}
	if got := blocks(""); !slices.Equal(got["DEMO-1"], []string{"DEMO-2", "DEMO-3"}) || got["DEMO-2"] != nil || got["DEMO-3"] != nil {
		t.Fatalf("blocks = %v", got)
	}
	if got := blocks("?q=DEMO-1"); len(got) != 1 || len(got["DEMO-1"]) != 2 {
		t.Fatalf("blocks on a filtered board = %v", got)
	}
	done("DEMO-2") // what is done waits for nothing
	if got := blocks(""); !slices.Equal(got["DEMO-1"], []string{"DEMO-3"}) {
		t.Fatalf("blocks after DEMO-2 is done = %v", got)
	}
	done("DEMO-1") // and holds nothing up
	if got := blocks(""); got["DEMO-1"] != nil {
		t.Fatalf("blocks of a done card = %v", got)
	}
}

func TestBoardETagAndFilters(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.create("alice", "p1", CreateIssueRequest{Title: "Login page", Priority: "high", Assignee: "agent"})
	e.create("alice", "p1", CreateIssueRequest{Title: "Docs"})
	w := e.do("alice", "GET", "/api/projects/p1/board", nil)
	etag := w.Header().Get("ETag")
	var board BoardView
	e.ok(w, http.StatusOK, &board)
	if etag == "" || len(board.Issues) != 2 || len(board.Columns) != 6 || board.Columns[0].Count != 2 ||
		board.Provider != "local" {
		t.Fatalf("board = %+v etag %q", board, etag)
	}
	if w := e.do("alice", "GET", "/api/projects/p1/board", nil, "If-None-Match", etag); w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("unchanged board = %d", w.Code)
	}
	for q, want := range map[string]int{"priority=high": 1, "assignee=agent": 1, "q=login": 1, "q=DEMO-2": 1,
		"assignee=none": 1} {
		e.ok(e.do("alice", "GET", "/api/projects/p1/board?"+q, nil), http.StatusOK, &board)
		if len(board.Issues) != want {
			t.Errorf("%s = %d cards, want %d", q, len(board.Issues), want)
		}
	}
	e.create("alice", "p1", CreateIssueRequest{Title: "Third"})
	if w := e.do("alice", "GET", "/api/projects/p1/board", nil, "If-None-Match", etag); w.Code != http.StatusOK {
		t.Fatalf("changed board = %d", w.Code)
	}
}

func TestComments(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.create("alice", "p1", CreateIssueRequest{Title: "A"})
	var c CommentView
	e.ok(e.do("alice", "POST", "/api/issues/DEMO-1/comments", CommentRequest{Body: "Please add **SSO**."}), http.StatusCreated, &c)
	if c.AuthorKind != "user" || c.AuthorName != "alice" {
		t.Fatalf("comment = %+v", c)
	}
	if w := e.do("bob", "PATCH", "/api/issues/DEMO-1/comments/"+c.ID, CommentRequest{Body: "x"}); w.Code != http.StatusForbidden {
		t.Fatalf("someone else's edit = %d", w.Code)
	}
	if w := e.do("alice", "POST", "/api/issues/DEMO-1/comments", CommentRequest{Body: " "}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty comment = %d", w.Code)
	}
	e.ok(e.do("alice", "PATCH", "/api/issues/DEMO-1/comments/"+c.ID, CommentRequest{Body: "edited"}), http.StatusOK, &c)
	if c.Body != "edited" || c.EditedAt == nil {
		t.Fatalf("edited = %+v", c)
	}
	e.ok(e.do("bob", "POST", "/api/issues/DEMO-1/comments", CommentRequest{Body: "second"}), http.StatusCreated, nil)
	e.ok(e.do("admin", "DELETE", "/api/issues/DEMO-1/comments/"+c.ID, nil), http.StatusNoContent, nil)
	var list []CommentView
	e.ok(e.do("bob", "GET", "/api/issues/DEMO-1/comments", nil), http.StatusOK, &list)
	if len(list) != 2 || !list[0].Deleted || list[0].Body != "" || list[1].Body != "second" {
		t.Fatalf("comments = %+v", list)
	}
	e.ok(e.do("bob", "GET", "/api/issues/DEMO-1/comments?limit=1&offset=1", nil), http.StatusOK, &list)
	if len(list) != 1 || list[0].Body != "second" {
		t.Fatalf("page = %+v", list)
	}
	if !hasEvent(e.history("DEMO-1"), "comment") {
		t.Fatal("no comment event")
	}
}

func TestTrackerSettingsColumnsAndKey(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.settings("admin", "p1")
	cols := make([]ColumnRequest, 0, len(s.Columns))
	for _, c := range s.Columns {
		if c.Category == "review" { // removed: empty
			continue
		}
		cr := ColumnRequest{ID: c.ID, Name: c.Name, Category: c.Category}
		if c.Category == "in_progress" {
			cr.Name, cr.WIPLimit = "Doing", 3
		}
		cols = append(cols, cr)
	}
	cols = append(cols, ColumnRequest{Name: "QA", Category: "review"})
	var got TrackerSettingsView
	e.ok(e.do("admin", "PUT", "/api/projects/p1/tracker", TrackerSettingsRequest{Version: s.Version, Provider: "local",
		Key: "SHOP", Columns: cols, StateMap: map[string]string{"VERIFYING": "review"}}), http.StatusOK, &got)
	if got.Key != "SHOP" || len(got.Columns) != 6 || got.Columns[2].Name != "Doing" || got.Columns[2].WIPLimit != 3 ||
		got.Columns[5].Name != "QA" || got.StateMap["VERIFYING"] != "review" {
		t.Fatalf("settings = %+v", got)
	}
	if w := e.do("admin", "PUT", "/api/projects/p1/tracker", TrackerSettingsRequest{Version: s.Version, Provider: "local",
		Key: "SHOP", Columns: cols}); w.Code != http.StatusConflict {
		t.Fatalf("stale settings = %d %s", w.Code, w.Body)
	}
	v := e.create("alice", "p1", CreateIssueRequest{Title: "A", ColumnID: got.Columns[0].ID})
	if v.Key != "SHOP-1" {
		t.Fatalf("key = %s", v.Key)
	}
	// the key is locked now, and a non-empty column cannot go
	got = e.settings("admin", "p1")
	req := TrackerSettingsRequest{Version: got.Version, Provider: "local", Key: "OTHERKEY", Columns: nil}
	for _, c := range got.Columns {
		req.Columns = append(req.Columns, ColumnRequest{ID: c.ID, Name: c.Name, Category: c.Category})
	}
	if w := e.do("admin", "PUT", "/api/projects/p1/tracker", req); w.Code != http.StatusConflict || errCode(t, w) != "key_locked" {
		t.Fatalf("locked key = %d %s", w.Code, w.Body)
	}
	req.Key, req.Columns = "SHOP", req.Columns[1:]
	if w := e.do("admin", "PUT", "/api/projects/p1/tracker", req); w.Code != http.StatusConflict || errCode(t, w) != "column_not_empty" {
		t.Fatalf("non-empty column = %d %s", w.Code, w.Body)
	}
	if w := e.do("admin", "PUT", "/api/projects/p3/tracker", TrackerSettingsRequest{Provider: "local", Key: "SHOP",
		Columns: cols[:1]}); w.Code != http.StatusNotFound && w.Code != http.StatusConflict && w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("p3 = %d", w.Code)
	}
	kinds := e.auditKinds()
	if !contains(kinds, app.KindSettingsChanged) || !contains(kinds, app.KindColumnChanged) {
		t.Fatalf("audit = %v", kinds)
	}
}

func TestKeyTakenByAnotherProject(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.settings("owner", "p1") // DEMO
	s := e.settings("owner", "p3")
	req := TrackerSettingsRequest{Version: s.Version, Provider: "local", Key: "DEMO"}
	for _, c := range s.Columns {
		req.Columns = append(req.Columns, ColumnRequest{ID: c.ID, Name: c.Name, Category: c.Category})
	}
	if w := e.do("owner", "PUT", "/api/projects/p3/tracker", req); w.Code != http.StatusConflict || errCode(t, w) != "key_taken" {
		t.Fatalf("taken key = %d %s", w.Code, w.Body)
	}
}

func TestLabels(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var l LabelView
	e.ok(e.do("alice", "POST", "/api/projects/p1/labels", LabelRequest{Name: "ui", Color: "#3b82f6"}), http.StatusCreated, &l)
	if w := e.do("alice", "POST", "/api/projects/p1/labels", LabelRequest{Name: "UI", Color: "#3b82f6"}); w.Code != http.StatusConflict {
		t.Fatalf("duplicate label = %d", w.Code)
	}
	if w := e.do("alice", "POST", "/api/projects/p1/labels", LabelRequest{Name: "x", Color: "red"}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bad color = %d", w.Code)
	}
	v := e.create("alice", "p1", CreateIssueRequest{Title: "A", LabelIDs: []string{l.ID}})
	var board BoardView
	e.ok(e.do("alice", "GET", "/api/projects/p1/board?label="+l.ID, nil), http.StatusOK, &board)
	if len(board.Issues) != 1 || len(board.Labels) != 1 || board.Issues[0].LabelIDs[0] != l.ID {
		t.Fatalf("board = %+v", board)
	}
	if w := e.do("alice", "DELETE", "/api/projects/p1/labels/"+l.ID, nil); w.Code != http.StatusForbidden {
		t.Fatalf("member deletes label = %d", w.Code)
	}
	e.ok(e.do("admin", "DELETE", "/api/projects/p1/labels/"+l.ID, nil), http.StatusNoContent, nil)
	var got IssueView
	e.ok(e.do("alice", "GET", "/api/issues/"+v.Key, nil), http.StatusOK, &got)
	if len(got.LabelIDs) != 0 {
		t.Fatalf("labels after delete = %v", got.LabelIDs)
	}
}

// Review of KIN-241: the settings token changes only with the settings, so a busy board does not make the settings
// form stale; a missing version is refused rather than overwriting someone else's columns.
func TestSettingsVersionIgnoresCardChanges(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.settings("admin", "p1")
	e.create("alice", "p1", CreateIssueRequest{Title: "busy board"})
	if again := e.settings("admin", "p1"); again.Version != s.Version {
		t.Fatalf("settings version moved with a card: %d -> %d", s.Version, again.Version)
	}
	req := TrackerSettingsRequest{Provider: "local", Key: "DEMO"}
	for _, c := range s.Columns {
		req.Columns = append(req.Columns, ColumnRequest{ID: c.ID, Name: c.Name, Category: c.Category})
	}
	if w := e.do("admin", "PUT", "/api/projects/p1/tracker", req); w.Code != http.StatusUnprocessableEntity ||
		errCode(t, w) != "version:version_required" {
		t.Fatalf("no version = %d %s", w.Code, w.Body)
	}
	req.Version = s.Version
	req.Columns[0].Name = "Ideas"
	var got TrackerSettingsView
	e.ok(e.do("admin", "PUT", "/api/projects/p1/tracker", req), http.StatusOK, &got)
	if got.Version == s.Version {
		t.Fatal("the settings version did not change with the settings")
	}
}

func TestBoardETagHonoursFiltersAndWeakValidators(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.create("alice", "p1", CreateIssueRequest{Title: "A", Priority: "high"})
	all := e.do("alice", "GET", "/api/projects/p1/board", nil).Header().Get("ETag")
	high := e.do("alice", "GET", "/api/projects/p1/board?priority=high", nil).Header().Get("ETag")
	if all == high {
		t.Fatalf("filtered boards share the ETag %s", all)
	}
	if w := e.do("alice", "GET", "/api/projects/p1/board?priority=high", nil, "If-None-Match", all); w.Code != http.StatusOK {
		t.Fatalf("another view's validator = %d", w.Code)
	}
	if w := e.do("alice", "GET", "/api/projects/p1/board", nil, "If-None-Match", `"x", W/`+all); w.Code != http.StatusNotModified {
		t.Fatalf("weak validator in a list = %d", w.Code)
	}
}

func TestDeletesAreAuditedAndLinksNotDuplicated(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	var l LabelView
	e.ok(e.do("alice", "POST", "/api/projects/p1/labels", LabelRequest{Name: "ui", Color: "#3b82f6"}), http.StatusCreated, &l)
	e.create("alice", "p1", CreateIssueRequest{Title: "A", LabelIDs: []string{l.ID}})
	e.create("alice", "p1", CreateIssueRequest{Title: "B"})
	var c CommentView
	e.ok(e.do("alice", "POST", "/api/issues/demo-1/comments", CommentRequest{Body: "hi"}), http.StatusCreated, &c)
	e.ok(e.do("admin", "DELETE", "/api/issues/DEMO-1/comments/"+c.ID, nil), http.StatusNoContent, nil)
	e.ok(e.do("admin", "DELETE", "/api/projects/p1/labels/"+l.ID, nil), http.StatusNoContent, nil)
	kinds := e.auditKinds()
	if !contains(kinds, app.KindCommentDeleted) || !contains(kinds, app.KindLabelDeleted) {
		t.Fatalf("audit = %v", kinds)
	}
	if !hasEvent(e.history("DEMO-1"), "labels") {
		t.Fatal("a deleted label leaves no trace on its cards")
	}
	e.ok(e.do("alice", "POST", "/api/issues/DEMO-1/links", AddLinkRequest{Kind: "relates", IssueKey: "DEMO-2"}), http.StatusNoContent, nil)
	if w := e.do("alice", "POST", "/api/issues/DEMO-2/links", AddLinkRequest{Kind: "relates", IssueKey: "DEMO-1"}); w.Code != http.StatusConflict || errCode(t, w) != "link_exists" {
		t.Fatalf("duplicate link = %d %s", w.Code, w.Body)
	}
}

// KIN-248: the provider switches only without active agent tasks (owner decision §12-3), by the settings form or by
// linking a YouTrack project; members may not switch it.
func TestProviderSwitch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.settings("admin", "p1")
	if s.Provider != "local" || s.DefaultStateMap["VERIFYING"] != "review" {
		t.Fatalf("settings = %+v", s)
	}
	req := TrackerSettingsRequest{Version: s.Version, Provider: "youtrack", Key: s.Key}
	for _, c := range s.Columns {
		req.Columns = append(req.Columns, ColumnRequest{ID: c.ID, Name: c.Name, Category: c.Category})
	}
	if w := e.do("alice", "PUT", "/api/projects/p1/tracker", req); w.Code != http.StatusForbidden {
		t.Fatalf("member switches = %d", w.Code)
	}
	e.wf.active = []string{"t1"}
	if w := e.do("admin", "PUT", "/api/projects/p1/tracker", req); w.Code != http.StatusConflict || errCode(t, w) != "active_tasks" {
		t.Fatalf("switch with active tasks = %d %s", w.Code, w.Body)
	}
	owner := projects.Actor{UserID: "u-owner", Login: "owner", Owner: true}
	if err := e.svc.UseYouTrack(t.Context(), owner, "p1"); !errors.Is(err, domain.ErrActiveTasks) {
		t.Fatalf("link with active tasks: %v", err)
	}
	if yt, err := e.svc.UsesYouTrack(t.Context(), "p1"); err != nil || yt {
		t.Fatalf("uses YouTrack = %v %v", yt, err)
	}
	e.wf.active = nil
	if err := e.svc.UseYouTrack(t.Context(), owner, "p1"); err != nil {
		t.Fatal(err)
	}
	if yt, err := e.svc.UsesYouTrack(t.Context(), "p1"); err != nil || !yt {
		t.Fatalf("uses YouTrack = %v %v", yt, err)
	}
	s = e.settings("admin", "p1")
	req.Version, req.Provider = s.Version, "local"
	e.ok(e.do("admin", "PUT", "/api/projects/p1/tracker", req), http.StatusOK, &s)
	if s.Provider != "local" || !contains(e.auditKinds(), app.KindProviderSwitched) {
		t.Fatalf("switched back = %+v", s)
	}
}

// KIN-688: a card says what it is linked with in numbers, and nothing when it is linked with nothing that counts.
func TestBoardCardsCarryTheRelationSummary(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, title := range []string{"A", "B", "C", "D", "E", "F"} {
		e.create("alice", "p1", CreateIssueRequest{Title: title})
	}
	link := func(from, kind, to string) {
		t.Helper()
		e.ok(e.do("alice", "POST", "/api/issues/"+from+"/links", AddLinkRequest{Kind: kind, IssueKey: to}), http.StatusNoContent, nil)
	}
	link("DEMO-1", "parent", "DEMO-2")
	link("DEMO-1", "parent", "DEMO-3")
	link("DEMO-1", "blocks", "DEMO-4")
	link("DEMO-5", "blocks", "DEMO-1")
	link("DEMO-1", "relates", "DEMO-6")
	done := func(key string) {
		t.Helper()
		var v IssueView
		e.ok(e.do("alice", "GET", "/api/issues/"+key, nil), http.StatusOK, &v)
		e.ok(e.do("alice", "POST", "/api/issues/"+key+"/move", MoveIssueRequest{ColumnID: e.column("p1", domain.CategoryDone),
			Version: v.Version}), http.StatusOK, nil)
	}
	board := func(query string) (map[string]string, string) {
		t.Helper()
		w := e.do("alice", "GET", "/api/projects/p1/board"+query, nil)
		var b struct {
			Issues []struct {
				Key       string          `json:"key"`
				Relations json.RawMessage `json:"relations"`
			} `json:"issues"`
		}
		e.ok(w, http.StatusOK, &b)
		out := map[string]string{}
		for _, c := range b.Issues {
			out[c.Key] = string(c.Relations)
		}
		return out, w.Header().Get("ETag")
	}
	got, etag := board("")
	for key, want := range map[string]string{
		"DEMO-1": `{"blockedBy":1,"blocks":1,"subtasks":{"done":0,"total":2}}`,
		"DEMO-2": `{"parent":true}`,
		"DEMO-4": `{"blockedBy":1}`,
		"DEMO-5": `{"blocks":1}`,
		"DEMO-6": "", // relates is not counted
	} {
		if got[key] != want {
			t.Errorf("%s: relations %s, want %s", key, got[key], want)
		}
	}

	done("DEMO-2")
	done("DEMO-5")
	got, after := board("")
	if after == etag {
		t.Error("a finished subtask keeps the board's tag")
	}
	// A done subtask counts as done, a done blocker holds nothing and a done card blocks nothing.
	if got["DEMO-1"] != `{"blocks":1,"subtasks":{"done":1,"total":2}}` || got["DEMO-5"] != "" {
		t.Errorf("after done: DEMO-1 %s, DEMO-5 %s", got["DEMO-1"], got["DEMO-5"])
	}
	// The other end counts even when the filter hides it.
	if got, _ := board("?q=DEMO-1"); got["DEMO-1"] != `{"blocks":1,"subtasks":{"done":1,"total":2}}` {
		t.Errorf("a filtered board: %s", got["DEMO-1"])
	}
}

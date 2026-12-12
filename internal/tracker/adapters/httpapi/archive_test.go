package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-261 (RFC KB KIN-A-34 §9): the built-in board of a project whose tracker is YouTrack is a read-only archive.

// writeRoutes reads the write routes this package registers from its source, so a new one cannot be forgotten. A
// pattern that is not a string literal fails the test: it could not be checked.
func writeRoutes(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := c.Fun.(*ast.SelectorExpr)
			if !ok || len(c.Args) != 2 || (sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle") {
				return true
			}
			lit, ok := c.Args[0].(*ast.BasicLit)
			if !ok {
				t.Errorf("a route without a literal pattern: %v", c.Args[0])
				return true
			}
			pattern, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(pattern, "GET ") {
				out = append(out, pattern)
			}
			return true
		})
	}
	return out
}

// trackerRows is everything the tracker and the audit log store, to prove that a refused write left nothing.
func (e *env) trackerRows() string {
	e.t.Helper()
	var b strings.Builder
	for _, table := range e.query("SELECT name FROM sqlite_master WHERE type = 'table' AND (name LIKE 'tracker\\_%' ESCAPE '\\' OR name LIKE 'audit%') ORDER BY name") {
		for _, row := range e.query("SELECT * FROM " + table) {
			b.WriteString(table + ": " + row + "\n")
		}
	}
	return b.String()
}

// query returns each row's values as one text.
func (e *env) query(q string) []string {
	e.t.Helper()
	rows, err := e.db.QueryContext(e.t.Context(), q)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		vals, text := make([]any, len(cols)), make([]string, len(cols))
		for i := range vals {
			vals[i] = new(any)
		}
		if err := rows.Scan(vals...); err != nil {
			e.t.Fatal(err)
		}
		for i, v := range vals {
			text[i] = fmt.Sprint(*v.(*any))
		}
		out = append(out, strings.Join(text, " "))
	}
	if err := rows.Err(); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) provider(projectID string, p domain.Provider) {
	e.t.Helper()
	if _, err := e.db.ExecContext(e.t.Context(), "UPDATE tracker_settings SET provider = ? WHERE project_id = ?", string(p), projectID); err != nil {
		e.t.Fatal(err)
	}
}

// archive is a project that filled its board and then switched to YouTrack.
type archive struct {
	*attachEnv
	card, other IssueView
	label       LabelView
	comment     CommentView
	file        CardAttachmentView
	settings    TrackerSettingsView
}

func newArchive(t *testing.T) *archive {
	t.Helper()
	a := &archive{attachEnv: newAttachEnv(t, workflow.DefaultAttachmentLimits())}
	e := a.env
	(&RunHandler{Runs: &app.Runs{Repo: sqlite.New(e.db), Access: e.svc.Access, Audit: e.svc.Audit, Workflow: e.wf,
		Tx: e.svc.Tx}}).Register(e.mux)
	(&ImportHandler{Imports: &app.Imports{Board: e.svc, Store: sqlite.New(e.db)}, Errors: &Handler{Service: e.svc}}).Register(e.mux)
	a.card = e.create("alice", "p1", CreateIssueRequest{Title: "Login", Description: "Old text"})
	a.other = e.create("alice", "p1", CreateIssueRequest{Title: "Signup"})
	e.ok(e.do("alice", "POST", "/api/projects/p1/labels", LabelRequest{Name: "ui", Color: "#3b82f6"}), http.StatusCreated, &a.label)
	e.ok(e.do("admin", "POST", "/api/issues/"+a.card.Key+"/comments", CommentRequest{Body: "First"}), http.StatusCreated, &a.comment)
	e.ok(e.do("alice", "POST", "/api/issues/"+a.card.Key+"/links", AddLinkRequest{Kind: "relates", IssueKey: a.other.Key}), http.StatusNoContent, nil)
	e.ok(a.upload("alice", a.card.Key, "notes.md", []byte("# notes\n")), http.StatusCreated, &a.file)
	e.ok(e.do("admin", "GET", "/api/projects/p1/tracker", nil), http.StatusOK, &a.settings)
	e.provider("p1", domain.ProviderYouTrack)
	e.ok(e.do("admin", "GET", "/api/projects/p1/tracker", nil), http.StatusOK, &a.settings)
	e.ok(e.do("alice", "GET", "/api/issues/"+a.card.Key, nil), http.StatusOK, &a.card)
	return a
}

// settingsRequest is the PUT body that keeps the saved settings.
func (a *archive) settingsRequest() TrackerSettingsRequest {
	s := a.settings
	r := TrackerSettingsRequest{Version: s.Version, Provider: s.Provider, Key: s.Key, AutoRunColumnID: s.AutoRunColumnID, StateMap: s.StateMap}
	for _, c := range s.Columns {
		r.Columns = append(r.Columns, ColumnRequest{ID: c.ID, Name: c.Name, Category: c.Category, WIPLimit: c.WIPLimit})
	}
	return r
}

// AC (KIN-261): every write route of the tracker answers 409 not_local_tracker in a YouTrack project and changes
// nothing, for people who may do it on a local board. A write route registered without a case here fails the test:
// guard its use case with project.change (app/service.go) and add it.
func TestArchiveRefusesEveryWrite(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	title := "New"
	card, done := "/api/issues/"+a.card.Key, a.settings.Columns[len(a.settings.Columns)-1].ID
	renamed := a.settingsRequest()
	renamed.Columns[0].Name = "Ideas"
	type call struct {
		path string
		body any
	}
	cases := map[string]call{
		"POST /api/projects/{id}/issues":                 {"/api/projects/p1/issues", CreateIssueRequest{Title: title}},
		"PUT /api/projects/{id}/tracker":                 {"/api/projects/p1/tracker", renamed},
		"POST /api/projects/{id}/labels":                 {"/api/projects/p1/labels", LabelRequest{Name: "api", Color: "#3b82f6"}},
		"PATCH /api/projects/{id}/labels/{labelId}":      {"/api/projects/p1/labels/" + a.label.ID, LabelRequest{Name: "web", Color: "#3b82f6"}},
		"DELETE /api/projects/{id}/labels/{labelId}":     {"/api/projects/p1/labels/" + a.label.ID, nil},
		"PATCH /api/issues/{key}":                        {card, PatchIssueRequest{Version: a.card.Version, Title: &title}},
		"DELETE /api/issues/{key}":                       {card + "?version=" + strconv.FormatInt(a.card.Version, 10), nil},
		"POST /api/issues/{key}/move":                    {card + "/move", MoveIssueRequest{ColumnID: done, Version: a.card.Version}},
		"POST /api/issues/{key}/links":                   {card + "/links", AddLinkRequest{Kind: "blocks", IssueKey: a.other.Key}},
		"DELETE /api/issues/{key}/links":                 {card + "/links", AddLinkRequest{Kind: "relates", IssueKey: a.other.Key}},
		"POST /api/issues/{key}/comments":                {card + "/comments", CommentRequest{Body: "More"}},
		"PATCH /api/issues/{key}/comments/{commentId}":   {card + "/comments/" + a.comment.ID, CommentRequest{Body: "Other"}},
		"DELETE /api/issues/{key}/comments/{commentId}":  {card + "/comments/" + a.comment.ID, nil},
		"POST /api/issues/{key}/attachments":             {card + "/attachments", nil}, // multipart, below
		"DELETE /api/issues/{key}/attachments/{id}":      {card + "/attachments/" + a.file.ID, nil},
		"POST /api/issues/{key}/run":                     {card + "/run", RunIssueRequest{}},
		"POST /api/projects/{id}/tracker/import/preview": {"/api/projects/p1/tracker/import/preview", nil},
		"POST /api/projects/{id}/tracker/import/start":   {"/api/projects/p1/tracker/import/start", StartImportRequest{ImportID: "x"}},
	}
	// Stopping an import that still runs is allowed: it adds nothing to the board.
	allowed := []string{"POST /api/projects/{id}/tracker/import/cancel"}

	routes := writeRoutes(t)
	if want := slices.Sorted(slices.Values(append(slices.Collect(maps.Keys(cases)), allowed...))); !slices.Equal(slices.Sorted(slices.Values(routes)), want) {
		t.Fatalf("write routes without an archive case, or cases without a route:\nroutes %q\ncases  %q", slices.Sorted(slices.Values(routes)), want)
	}
	before, files := a.trackerRows(), a.files()
	for _, route := range slices.Sorted(maps.Keys(cases)) {
		c := cases[route]
		method, _, _ := strings.Cut(route, " ")
		w := a.do("admin", method, c.path, c.body)
		if strings.HasSuffix(route, "{key}/attachments") {
			w = a.upload("admin", a.card.Key, "more.md", []byte("# more\n"))
		}
		var body struct{ Error string }
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != http.StatusConflict || body.Error != "not_local_tracker" {
			t.Errorf("%s = %d %s, want 409 not_local_tracker", route, w.Code, w.Body)
		}
	}
	if after := a.trackerRows(); after != before {
		t.Errorf("a refused write changed the tracker:\n%s\nbefore:\n%s", after, before)
	}
	if got := a.files(); !slices.Equal(got, files) {
		t.Errorf("a refused upload left files %v, want %v", got, files)
	}
	// Not a key_locked or column_not_empty either, nor a quiet 204 for a file that is gone already.
	rekeyed, shorter := a.settingsRequest(), a.settingsRequest()
	rekeyed.Key = "NEW"
	shorter.Columns = shorter.Columns[1:]
	for _, r := range []TrackerSettingsRequest{rekeyed, shorter} {
		if w := a.do("admin", "PUT", "/api/projects/p1/tracker", r); w.Code != http.StatusConflict || errCode(t, w) != "not_local_tracker" {
			t.Errorf("PUT tracker = %d %s", w.Code, w.Body)
		}
	}
	a.provider("p1", domain.ProviderLocal)
	a.ok(a.do("admin", "DELETE", card+"/attachments/"+a.file.ID, nil), http.StatusNoContent, nil)
	a.provider("p1", domain.ProviderYouTrack)
	if w := a.do("admin", "DELETE", card+"/attachments/"+a.file.ID, nil); errCode(t, w) != "not_local_tracker" {
		t.Errorf("deleting a removed file = %d %s", w.Code, w.Body)
	}
	// Who may not write at all still learns nothing new.
	a.ok(a.do("eve", "POST", "/api/projects/p1/issues", CreateIssueRequest{Title: title}), http.StatusNotFound, nil)
	a.ok(a.do("alice", "DELETE", card+"?version=1", nil), http.StatusForbidden, nil)
}

// AC (KIN-261): old cards stay readable: the board, the card, its comments, links, history and files.
func TestArchiveStaysReadable(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	card := "/api/issues/" + a.card.Key
	var b BoardView
	a.ok(a.do("alice", "GET", "/api/projects/p1/board", nil), http.StatusOK, &b)
	if b.Provider != "youtrack" || len(b.Issues) != 2 {
		t.Fatalf("board %+v", b)
	}
	if a.card.Description != "Old text" || len(a.card.Links) != 1 {
		t.Fatalf("card %+v", a.card)
	}
	for _, path := range []string{"/comments", "/history", "/runs", "/attachments/" + a.file.ID} {
		a.ok(a.do("alice", "GET", card+path, nil), http.StatusOK, nil)
	}
}

// AC (KIN-261): the archive is not a trap: PUT tracker still switches the project back, also when nothing else
// changes, and the board is writable again.
func TestArchiveSwitchesBackToTheBoard(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.ok(a.do("admin", "PUT", "/api/projects/p1/tracker", a.settingsRequest()), http.StatusOK, nil) // the same settings
	back := a.settingsRequest()
	back.Provider = "local"
	a.ok(a.do("admin", "PUT", "/api/projects/p1/tracker", back), http.StatusOK, nil)
	a.create("alice", "p1", CreateIssueRequest{Title: "Again"})
	a.ok(a.do("alice", "POST", "/api/issues/"+a.card.Key+"/comments", CommentRequest{Body: "Back"}), http.StatusCreated, nil)
}

// fakeLinked is the YouTrack project linked to p1; err while there is none.
type fakeLinked struct {
	project domain.ImportProject
	err     error
}

func (f *fakeLinked) LinkedProject(context.Context, string) (domain.ImportProject, error) {
	return f.project, f.err
}

// AC (KIN-261): the board and the card say why they are read-only and where the tasks are; nothing is offered as
// allowed, also to the Owner. A change of the link reaches a polling board (its ETag changes).
func TestArchiveTellsWhyAndWhere(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	linked := &fakeLinked{err: domain.ErrImportUnlinked}
	a.svc.Linked = linked
	board := func(hdr ...string) (*httptest.ResponseRecorder, BoardView) {
		w := a.do("owner", "GET", "/api/projects/p1/board", nil, hdr...)
		var v BoardView
		if w.Code == http.StatusOK {
			a.ok(w, http.StatusOK, &v)
		}
		return w, v
	}
	w, b := board()
	if b.Provider != "youtrack" || b.YouTrackProject != nil {
		t.Fatalf("not linked: %+v", b)
	}
	tag := w.Header().Get("ETag")
	if w, _ := board("If-None-Match", tag); w.Code != http.StatusNotModified {
		t.Fatalf("unchanged board = %d", w.Code)
	}
	linked.project, linked.err = domain.ImportProject{Key: "SHOP", Instance: "https://yt.example/"}, nil
	want := LinkedProjectView{Key: "SHOP", Href: "https://yt.example/issues/SHOP"}
	if w, b := board("If-None-Match", tag); w.Code != http.StatusOK || b.YouTrackProject == nil || *b.YouTrackProject != want {
		t.Fatalf("linked: %d %+v", w.Code, b.YouTrackProject)
	}
	var v IssueView
	a.ok(a.do("owner", "GET", "/api/issues/"+a.card.Key, nil), http.StatusOK, &v)
	if v.Provider != "youtrack" || v.CanRun || v.CanManage || v.YouTrackProject == nil || *v.YouTrackProject != want {
		t.Fatalf("card %+v", v)
	}
	if l := a.list("owner", a.card.Key); l.CanUpload || len(l.Attachments) != 1 || l.Attachments[0].CanDelete {
		t.Fatalf("files %+v", l)
	}
	a.provider("p1", domain.ProviderLocal)
	v = IssueView{}
	a.ok(a.do("owner", "GET", "/api/issues/"+a.card.Key, nil), http.StatusOK, &v)
	if v.Provider != "local" || !v.CanRun || !v.CanManage || v.YouTrackProject != nil {
		t.Fatalf("local card %+v", v)
	}
	if l := a.list("owner", a.card.Key); !l.CanUpload || !l.Attachments[0].CanDelete {
		t.Fatalf("local files %+v", l)
	}
}

// KIN-261: a switch to YouTrack while a file is being received refuses it and keeps nothing.
func TestArchiveRefusesAnUploadInFlight(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.provider("p1", domain.ProviderLocal)
	files := a.files()
	a.svc.Intake = switchingIntake{FileIntake: a.svc.Intake, received: func() { a.provider("p1", domain.ProviderYouTrack) }}
	w := a.upload("alice", a.card.Key, "late.md", []byte("# late\n"))
	if w.Code != http.StatusConflict || errCode(t, w) != "not_local_tracker" {
		t.Fatalf("upload = %d %s", w.Code, w.Body)
	}
	if got := a.files(); !slices.Equal(got, files) {
		t.Fatalf("files %v, want %v", got, files)
	}
}

// switchingIntake calls received after it stored the file, before the upload's row is written.
type switchingIntake struct {
	app.FileIntake
	received func()
}

func (s switchingIntake) Receive(ctx context.Context, userID, issueID, id, name string, body io.Reader) (app.StoredFile, func(), error) {
	f, release, err := s.FileIntake.Receive(ctx, userID, issueID, id, name, body)
	s.received()
	return f, release, err
}

// KIN-253 (decision): retention goes on in an archive. Nobody can delete its files by hand, so without it they would stay
// forever; their names, sizes and reasons stay on the cards.
func TestRetentionGoesOnInAnArchive(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	if w := a.do("admin", "DELETE", "/api/issues/"+a.card.Key+"/attachments/"+a.file.ID, nil); w.Code != http.StatusConflict {
		t.Fatalf("delete by hand = %d", w.Code)
	}
	if n, err := a.svc.SweepAttachments(t.Context()); err != nil || n != 0 {
		t.Fatalf("a fresh file was removed: %d %v", n, err)
	}
	a.later(31 * 24 * time.Hour)
	if n, err := a.svc.SweepAttachments(t.Context()); err != nil || n != 1 {
		t.Fatalf("removed %d, %v", n, err)
	}
	l := a.list("alice", a.card.Key)
	if len(l.Attachments) != 1 || l.Attachments[0].Name != "notes.md" || l.Attachments[0].PurgeReason != "expired" || len(a.files()) != 0 {
		t.Fatalf("after retention: %+v, files %v", l.Attachments, a.files())
	}
}

package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	approvals "github.com/tr1gl1de/kindevai/internal/approvals/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	trackerhttp "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// call sends a request of the person to the tracker's API and decodes the answer into out.
func (e *acceptanceEnv) call(t *testing.T, p auth.Principal, method, path string, body any, status int, out any) string {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(auth.WithPrincipal(t.Context(), p), method, path, bytes.NewReader(b))
	r.Header.Set("Content-Type", "application/json")
	return e.send(t, r, status, out)
}

func (e *acceptanceEnv) send(t *testing.T, r *http.Request, status int, out any) string {
	t.Helper()
	w := httptest.NewRecorder()
	e.api.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s = %d, want %d: %s", r.Method, r.URL.Path, w.Code, status, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	return w.Body.String()
}

func (e *acceptanceEnv) column(t *testing.T, category string) string {
	t.Helper()
	var v trackerhttp.TrackerSettingsView
	e.call(t, ownerP, "GET", "/api/projects/p1/tracker", nil, 200, &v)
	i := slices.IndexFunc(v.Columns, func(c trackerhttp.ColumnView) bool { return c.Category == category })
	return v.Columns[i].ID
}

func (e *acceptanceEnv) auditCount(t *testing.T, kind string) int {
	t.Helper()
	var n int
	if err := e.cp.inst.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM audit_events WHERE kind = ?", kind).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// planCard plays the planner of the card's task: it gets the card's text and file, and answers with a one-step plan.
func (e *acceptanceEnv) planCard(t *testing.T, taskID string, wants ...string) {
	t.Helper()
	ctx, now := t.Context(), time.Now()
	if err := e.cp.wf.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	a := lastAssign(t, e.cp, e.runnerID)
	if a.Role != "planner" || len(a.Scope) != 0 || a.BypassPermissions {
		t.Fatalf("planner assignment %+v", a)
	}
	for _, w := range wants {
		if !strings.Contains(a.Prompt, w) {
			t.Fatalf("the planner's prompt lacks %q:\n%s", w, a.Prompt)
		}
	}
	if len(a.Attachments) != 1 || a.Attachments[0].Name != "notes.md" {
		t.Fatalf("the planner's files %+v", a.Attachments)
	}
	plan := workflow.Plan{Risk: workflow.RiskL0, MaxParallel: 1, Summary: "Add the login endpoint", Tests: []string{"login test"},
		Docs:  []string{acceptArticle},
		Steps: []workflow.PlanStep{{Key: "api", Title: "Add the endpoint", Repository: "acme/app", Scope: []string{"api/**"}}}}
	answer, err := plan.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	ex, sc := runnerExecutions{e.cp.wf}, runnerScope{apv: e.cp.approvals, wf: e.cp.wf}
	if err := ex.StartAttempt(ctx, e.runnerID, a.Step, a.Fence, now, a.Adapter); err != nil {
		t.Fatal(err)
	}
	if err := sc.CheckChanges(ctx, e.runnerID, a.Step, a.Fence, protocol.WorkspaceChanges{}); err != nil {
		t.Fatal(err)
	}
	if err := ex.RecordAgentReport(ctx, e.runnerID, a.Step, a.Fence, protocol.AgentReport{Session: "s", Result: string(answer)}); err != nil {
		t.Fatal(err)
	}
	if err := sc.ChangesMissing(ctx, e.runnerID, a.Step, a.Fence); err != nil {
		t.Fatal(err)
	}
	if d := e.cp.detail(t, taskID); d.Task.State != workflow.TaskReady {
		t.Fatalf("after the plan: %s", describe(d))
	}
}

// KIN-253, the epic's acceptance (KIN-A-33 F1-F6): a project without any external tracker, from its first card to the
// merge and a second run, on a Control Plane wired like serve: cards, a file, a blocking card, the refusal, the Owner's
// audited override, planning with the card's text and file, review, pull request, CI, merge, the card in Done with the
// agent's notes; nothing is written to YouTrack.
func TestCardFromTheBoardToTheMergeWithoutYouTrack(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	e.autonomy(t, approvals.Autonomy{Merge: true}) // KIN-508: the risk policy merges only where Merge is on
	ctx := t.Context()
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('m1', 'mia', 'h', 'user', '2026-11-25T00:00:00Z'), ('a1', 'ada', 'h', 'user', '2026-11-25T00:00:00Z')",
		"INSERT INTO project_memberships(project_id, user_id, role, created_at) VALUES ('p1', 'm1', 'member', '2026-11-25T00:00:00Z'), ('p1', 'a1', 'project_admin', '2026-11-25T00:00:00Z')",
	} {
		if _, err := e.cp.inst.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	member, admin := auth.Principal{UserID: "m1", Login: "mia"}, auth.Principal{UserID: "a1", Login: "ada"}

	var board trackerhttp.BoardView
	e.call(t, member, "GET", "/api/projects/p1/board", nil, 200, &board)
	if board.Provider != "local" || len(board.Columns) != 6 || len(board.Issues) != 0 {
		t.Fatalf("a new project's board: %+v", board)
	}
	var first, card trackerhttp.IssueView
	e.call(t, member, "POST", "/api/projects/p1/issues", trackerhttp.CreateIssueRequest{Title: "Prepare the users table"}, 201, &first)
	e.call(t, member, "POST", "/api/projects/p1/issues", trackerhttp.CreateIssueRequest{Title: "Add a login endpoint",
		Description: "POST /api/login checks the password.", Assignee: "agent"}, 201, &card)
	path := "/api/issues/" + card.Key
	e.call(t, member, "POST", path+"/comments", trackerhttp.CommentRequest{Body: "Use bcrypt."}, 201, nil)
	e.call(t, member, "POST", path+"/links", trackerhttp.AddLinkRequest{Kind: "blocked_by", IssueKey: first.Key}, 204, nil)

	var form bytes.Buffer
	mw := multipart.NewWriter(&form)
	part, _ := mw.CreateFormFile("file", "notes.md")
	_, _ = part.Write([]byte("# Notes\nSessions last a day.\n"))
	_ = mw.Close()
	up := httptest.NewRequestWithContext(auth.WithPrincipal(ctx, member), "POST", path+"/attachments", &form)
	up.Header.Set("Content-Type", mw.FormDataContentType())
	e.send(t, up, 201, nil)

	// A member does not run the agent; a blocked card does not start; the admin cannot override, the Owner can.
	e.call(t, member, "POST", path+"/run", nil, 403, nil)
	if body := e.call(t, admin, "POST", path+"/run", nil, 409, nil); !strings.Contains(body, "blocked_by_open_issue") || !strings.Contains(body, first.Key) {
		t.Fatalf("a blocked card: %s", body)
	}
	e.call(t, admin, "POST", path+"/run", trackerhttp.RunIssueRequest{Force: true}, 403, nil)
	var held trackerhttp.BlockersView
	e.call(t, member, "GET", "/api/blockers?issue="+card.Key, nil, 200, &held)
	if len(held.Blockers) != 1 || held.Blockers[0].Kind != "dependency" || held.Blockers[0].BlockedBy == nil ||
		held.Blockers[0].BlockedBy.Key != first.Key || held.Blockers[0].Where.Href != "/issues/"+first.Key {
		t.Fatalf("blockers of the card: %+v", held.Blockers)
	}
	if n := e.auditCount(t, trackerapp.KindRunForced); n != 0 {
		t.Fatalf("%d overrides audited before one", n)
	}
	var run trackerhttp.RunIssueResponse
	e.call(t, ownerP, "POST", path+"/run", trackerhttp.RunIssueRequest{Force: true}, 200, &run)
	if n := e.auditCount(t, trackerapp.KindRunForced); n != 1 {
		t.Fatalf("%d overrides audited, want 1", n)
	}
	e.call(t, member, "GET", path, nil, 200, &card)
	if card.ColumnID != e.column(t, "in_progress") || card.Task == nil || card.Task.ID != run.TaskID {
		t.Fatalf("the card of a running task: %+v", card)
	}
	if body := e.call(t, admin, "POST", path+"/run", nil, 409, nil); !strings.Contains(body, "active") && !strings.Contains(body, "blocked") {
		t.Fatalf("a second run: %s", body)
	}
	// Only who manages the project stops the agent by moving its card.
	e.call(t, member, "POST", path+"/move", trackerhttp.MoveIssueRequest{ColumnID: e.column(t, "todo"), Version: card.Version, CancelTask: true}, 403, nil)

	e.planCard(t, run.TaskID, "POST /api/login checks the password.", "Use bcrypt.", "is blocked by "+first.Key)
	e.implementAndPublish(t, run.TaskID)
	e.call(t, member, "GET", path, nil, 200, &card)
	if card.ColumnID != e.column(t, "review") {
		t.Errorf("the card of a published task is not in Review: %+v", card)
	}
	e.gh.set(func(f *acceptGitHub) { f.conclusion = "success" })
	e.checkSuite(t, run.TaskID, "delivery-1", "success")
	eventually(t, "the card in Done", func() bool {
		e.call(t, member, "GET", path, nil, 200, &card)
		return card.Task != nil && card.Task.State == "COMPLETED" && card.ColumnID == e.column(t, "done")
	})
	if merges, _, protected := e.gh.snapshot(); len(merges) != 1 || len(protected) != 0 {
		t.Fatalf("merges %v, writes to main/master %v", merges, protected)
	}
	var comments []trackerhttp.CommentView
	e.call(t, member, "GET", path+"/comments", nil, 200, &comments)
	said := ""
	for _, c := range comments {
		if c.AuthorKind == "agent" && c.TaskID == run.TaskID {
			said += c.Body + "\n"
		}
	}
	for _, w := range []string{"Add the login endpoint", "github.com/acme/app/pull/12", "POST /api/login signs a user in."} {
		if !strings.Contains(said, w) {
			t.Errorf("the agent's notes on the card lack %q:\n%s", w, said)
		}
	}

	// The blocking card is done: the next run needs no override, makes a new task and keeps the way to the last one.
	e.call(t, member, "GET", "/api/issues/"+first.Key, nil, 200, &first)
	e.call(t, member, "POST", "/api/issues/"+first.Key+"/move", trackerhttp.MoveIssueRequest{ColumnID: e.column(t, "done"), Version: first.Version}, 200, nil)
	var again trackerhttp.RunIssueResponse
	e.call(t, admin, "POST", path+"/run", nil, 200, &again)
	if again.TaskID == run.TaskID || e.auditCount(t, trackerapp.KindRunForced) != 1 {
		t.Fatalf("the second run: task %s (first %s), %d overrides", again.TaskID, run.TaskID, e.auditCount(t, trackerapp.KindRunForced))
	}
	var runs []trackerhttp.IssueRunView
	e.call(t, member, "GET", path+"/runs", nil, 200, &runs)
	if len(runs) != 2 || runs[0].TaskID != again.TaskID && runs[1].TaskID != again.TaskID {
		t.Fatalf("runs of the card: %+v", runs)
	}
	e.call(t, member, "GET", path, nil, 200, &card)
	if card.ColumnID != e.column(t, "in_progress") || card.Task.ID != again.TaskID {
		t.Fatalf("the card of the second run: %+v", card)
	}

	var n int
	if err := e.cp.inst.DB.QueryRowContext(ctx, "SELECT count(*) FROM outbox_events WHERE adapter = 'youtrack' AND topic != 'youtrack.check'").Scan(&n); err != nil || n != 0 {
		t.Errorf("%d messages for YouTrack, %v", n, err)
	}
	if cs, article, _ := e.yt.snapshot(); len(cs) != 0 || !strings.Contains(article, "Not yet.") {
		t.Errorf("YouTrack was written to: %v %q", cs, article)
	}
}

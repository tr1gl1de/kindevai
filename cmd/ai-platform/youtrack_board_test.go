package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// shopBoard links project p1 to a strict YouTrack project SHOP and reads its issues.
func shopBoard(t *testing.T, e *acceptanceEnv, access string, issues ...youtracktest.Issue) *youtracktest.Server {
	t.Helper()
	yt := youtracktest.New(t, "SHOP", youtracktest.State{Name: "Open"}, youtracktest.State{Name: "In Progress"}, youtracktest.State{Name: "Done", Resolved: true})
	yt.Add(issues...)
	ctx := t.Context()
	if _, err := e.integ.Service.ConfigureYouTrack(ctx, ownerP, yt.URL, yt.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := e.integ.Service.BindYouTrackProject(ctx, ownerP, "p1", "SHOP", access); err != nil {
		t.Fatal(err)
	}
	if err := e.intake.Board.SyncOnce(ctx); err != nil {
		t.Fatal(err)
	}
	return yt
}

func (e *acceptanceEnv) onBoard(t *testing.T, p auth.Principal, method, path, body, etag string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(auth.WithPrincipal(t.Context(), p), method, "/api/projects/p1/youtrack/"+path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if etag != "" {
		r.Header.Set("If-None-Match", etag)
	}
	w := httptest.NewRecorder()
	e.api.ServeHTTP(w, r)
	return w
}

func (e *acceptanceEnv) youtrackBoard(t *testing.T, p auth.Principal) httpapi.YouTrackBoard {
	t.Helper()
	w := e.onBoard(t, p, http.MethodGet, "board", "", "")
	var v httpapi.YouTrackBoard
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK {
		t.Fatalf("board: %d %s", w.Code, w.Body)
	}
	return v
}

// member adds an account to the project.
func (e *acceptanceEnv) member(t *testing.T, id, role string) auth.Principal {
	t.Helper()
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('" + id + "', '" + id + "', 'h', 'user', '2026-12-01T00:00:00Z')",
		"INSERT INTO project_memberships(project_id, user_id, role, created_at) VALUES ('p1', '" + id + "', '" + role + "', '2026-12-01T00:00:00Z')",
	} {
		if _, err := e.cp.inst.DB.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	return auth.Principal{UserID: id, Login: id}
}

func TestYouTrackBoardShowsTheAgentsWorkAndWhoMustAct(t *testing.T) {
	t.Parallel()
	e := newStoppedAcceptanceEnv(t, 0)
	now := time.Now().UnixMilli()
	shopBoard(t, e, "members", youtracktest.Issue{ID: "SHOP-1", Summary: "Pay by card", State: "Open", Updated: now},
		youtracktest.Issue{ID: "SHOP-2", Summary: "Quiet", State: "Done", Resolved: true, Updated: now - 1})
	task, err := e.cp.wf.CreateTask(t.Context(), "p1", "SHOP-1: Pay by card", "SHOP-1", "owner1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.cp.wf.StartAnalysis(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.cp.inst.DB.ExecContext(t.Context(), "UPDATE tasks SET state = 'FAILED', reason = 'x' WHERE id = ?", task.ID); err != nil {
		t.Fatal(err)
	}
	bob := e.member(t, "bob", "member")
	v := e.youtrackBoard(t, bob)
	if len(v.Columns) != 3 || v.Columns[0].Count != 1 || len(v.Issues) != 2 || v.Status.SyncedAt == nil || v.Status.Columns != "field" {
		t.Fatalf("%+v", v)
	}
	i := v.Issues[0]
	if i.ID != "SHOP-1" || i.Task == nil || i.Task.ID != task.ID || len(i.Blockers) != 1 || i.Blockers[0].Kind != "failed" || i.Blockers[0].Who.Kind != "role" {
		t.Fatalf("the card of a failed task: %+v", i)
	}
	if v.Issues[1].Task != nil {
		t.Fatalf("a card without work: %+v", v.Issues[1])
	}

	w := e.onBoard(t, bob, http.MethodGet, "board", "", "")
	if w = e.onBoard(t, bob, http.MethodGet, "board", "", w.Header().Get("ETag")); w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Fatalf("an unchanged board: %d", w.Code)
	}
	if w = e.onBoard(t, bob, http.MethodGet, "board?q=x", "", w.Header().Get("ETag")); w.Code != http.StatusOK {
		t.Fatalf("another filter: %d", w.Code)
	}
	for _, c := range []struct {
		who          auth.Principal
		method, path string
		body         string
		status       int
		code         string
	}{
		{auth.Principal{UserID: "eve"}, http.MethodGet, "board", "", http.StatusNotFound, "not_found"},
		{bob, http.MethodGet, "issues/SHOP-9", "", http.StatusNotFound, "issue_not_found"},
		{bob, http.MethodGet, "issues/SHOP-1", "", http.StatusOK, ""},
		{bob, http.MethodPost, "board/refresh", "", http.StatusAccepted, ""},
		{bob, http.MethodPut, "board/access", `{"access":"members"}`, http.StatusForbidden, "forbidden"},
		{ownerP, http.MethodPut, "board/access", `{"access":"all"}`, http.StatusUnprocessableEntity, "validation"},
		{ownerP, http.MethodPut, "board/access", `{"access":"owner"}`, http.StatusOK, ""},
		{bob, http.MethodGet, "issues", "", http.StatusForbidden, "board_closed"},
		{ownerP, http.MethodGet, "issues", "", http.StatusOK, ""},
	} {
		w := e.onBoard(t, c.who, c.method, c.path, c.body, "")
		if w.Code != c.status || !strings.Contains(w.Body.String(), c.code) {
			t.Errorf("%s %s by %s: %d %s", c.method, c.path, c.who.UserID, w.Code, w.Body)
		}
	}
}

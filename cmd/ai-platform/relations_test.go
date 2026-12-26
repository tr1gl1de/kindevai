package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	trackerhttp "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
)

// relationsByKey reads "relations" of each entry of the list under field, keyed by the entry's key field.
func relationsByKey(t *testing.T, w *httptest.ResponseRecorder, field string, key func(map[string]json.RawMessage) string) map[string]string {
	t.Helper()
	var v map[string]json.RawMessage
	var list []map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(v[field], &list); err != nil {
		t.Fatalf("%s: %v", field, err)
	}
	out := map[string]string{}
	for _, x := range list {
		out[key(x)] = string(x["relations"])
	}
	return out
}

func rawString(r json.RawMessage) string {
	var s string
	_ = json.Unmarshal(r, &s)
	return s
}

func (e *acceptanceEnv) taskRelations(t *testing.T, p auth.Principal) map[string]string {
	t.Helper()
	r := httptest.NewRequestWithContext(auth.WithPrincipal(t.Context(), p), http.MethodGet, "/api/tasks?projectId=p1", nil)
	w := httptest.NewRecorder()
	mux := http.NewServeMux()
	(&workflowhttp.Handler{Service: e.cp.wf}).Register(mux)
	mux.ServeHTTP(w, r)
	return relationsByKey(t, w, "tasks", func(x map[string]json.RawMessage) string {
		var ref struct{ Key string }
		_ = json.Unmarshal(x["issue"], &ref)
		return ref.Key
	})
}

func linkTo(name, direction string, ids ...string) youtracktest.Link {
	return youtracktest.Link{Name: name, Direction: direction, SourceToTarget: "s2t", TargetToSource: "t2s", Issues: ids}
}

// KIN-688: YouTrack's cards, list rows and tasks carry the numbers of their links, read with the copy, and count only
// what the reader may see in this project.
func TestYouTrackCardsAndListsCarryRelationCounts(t *testing.T) {
	t.Parallel()
	e := newStoppedAcceptanceEnv(t, 0)
	now := time.Now().UnixMilli()
	issue := func(id string, links ...youtracktest.Link) youtracktest.Issue {
		return youtracktest.Issue{ID: id, Summary: id, State: "Open", Updated: now, Links: links}
	}
	done := issue("SHOP-3", linkTo("Subtask", "INWARD", "SHOP-1"))
	done.State, done.Resolved = "Done", true
	hidden := issue("SHOP-4", linkTo("Subtask", "INWARD", "SHOP-1"), linkTo("Depend", "OUTWARD", "SHOP-1"))
	hidden.Limited = true
	other := issue("OPS-1") // another project: the copy never holds it
	yt := shopBoard(t, e, "members",
		issue("SHOP-1", linkTo("Subtask", "OUTWARD", "SHOP-2", "SHOP-3", "SHOP-4", "OPS-1"), linkTo("Depend", "INWARD", "SHOP-4", "SHOP-5", "OPS-1"),
			linkTo("Depend", "OUTWARD", "SHOP-6"), linkTo("Relates", "BOTH", "SHOP-7")),
		issue("SHOP-2", linkTo("Subtask", "INWARD", "SHOP-1")), done, hidden,
		issue("SHOP-5", linkTo("Depend", "OUTWARD", "SHOP-1")), issue("SHOP-6", linkTo("Depend", "INWARD", "SHOP-1")),
		issue("SHOP-7", linkTo("Relates", "BOTH", "SHOP-1")), other)
	bob := e.member(t, "bob", "member")
	if _, err := e.cp.wf.CreateTask(t.Context(), "p1", "SHOP-1: x", "SHOP-1", "owner1"); err != nil {
		t.Fatal(err)
	}

	id := func(x map[string]json.RawMessage) string { return rawString(x["id"]) }
	board := func(p auth.Principal) map[string]string {
		return relationsByKey(t, e.onBoard(t, p, http.MethodGet, "board", "", ""), "issues", id)
	}
	list := func(p auth.Principal) map[string]string {
		return relationsByKey(t, e.onBoard(t, p, http.MethodGet, "issues", "", ""), "issues", id)
	}
	member := `{"blockedBy":1,"blocks":1,"subtasks":{"done":1,"total":2}}`
	ownerSees := `{"blockedBy":2,"blocks":1,"subtasks":{"done":1,"total":3}}`
	for name, got := range map[string]map[string]string{"board": board(bob), "list": list(bob), "tasks": e.taskRelations(t, bob)} {
		if got["SHOP-1"] != member {
			t.Errorf("a member's %s: %s, want %s", name, got["SHOP-1"], member)
		}
	}
	for name, got := range map[string]map[string]string{"board": board(ownerP), "list": list(ownerP), "tasks": e.taskRelations(t, ownerP)} {
		if got["SHOP-1"] != ownerSees {
			t.Errorf("the Owner's %s: %s, want %s", name, got["SHOP-1"], ownerSees)
		}
	}
	got := board(bob)
	if got["SHOP-2"] != `{"parent":true}` || got["SHOP-5"] != `{"blocks":1}` || got["SHOP-6"] != `{"blockedBy":1}` || got["SHOP-7"] != "" {
		t.Errorf("the other ends: %v", got)
	}

	// The copy is read in pages: no request asks for one issue, neither by the sync nor by a list.
	seen := yt.Seen("/api/issues/")
	board(bob)
	list(bob)
	e.taskRelations(t, bob)
	if seen != 0 || yt.Seen("/api/issues/") != 0 {
		t.Errorf("%d requests for single issues", yt.Seen("/api/issues/"))
	}

	// A subtask that is finished changes its parent's numbers although the parent did not change, and the board's tag.
	etag := e.onBoard(t, bob, http.MethodGet, "board", "", "").Header().Get("ETag")
	two := issue("SHOP-2", linkTo("Subtask", "INWARD", "SHOP-1"))
	two.State, two.Resolved, two.Updated = "Done", true, now+1000
	yt.Add(two)
	e.exec(t, "UPDATE youtrack_boards SET checked_at = NULL")
	if err := e.intake.Board.SyncOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w := e.onBoard(t, bob, http.MethodGet, "board", "", etag); w.Code != http.StatusOK {
		t.Errorf("a finished subtask: %d", w.Code)
	}
	if got := board(bob)["SHOP-1"]; got != `{"blockedBy":1,"blocks":1,"subtasks":{"done":2,"total":2}}` {
		t.Errorf("after the subtask is done: %s", got)
	}

	// A board closed to members gives them no numbers through the tasks either.
	if w := e.onBoard(t, ownerP, http.MethodPut, "board/access", `{"access":"owner"}`, ""); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := e.taskRelations(t, bob)["SHOP-1"]; got != "" {
		t.Errorf("a closed board tells a member %s", got)
	}
}

func (e *acceptanceEnv) exec(t *testing.T, q string) {
	t.Helper()
	if _, err := e.cp.inst.DB.ExecContext(t.Context(), q); err != nil {
		t.Fatal(err)
	}
}

// KIN-688: the tasks of the built-in board's cards carry their numbers too, one query for the whole list.
func TestLocalTasksCarryRelationCounts(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	var a, b trackerhttp.IssueView
	e.call(t, ownerP, "POST", "/api/projects/p1/issues", trackerhttp.CreateIssueRequest{Title: "A"}, http.StatusCreated, &a)
	e.call(t, ownerP, "POST", "/api/projects/p1/issues", trackerhttp.CreateIssueRequest{Title: "B"}, http.StatusCreated, &b)
	e.call(t, ownerP, "POST", "/api/issues/"+a.Key+"/links", trackerhttp.AddLinkRequest{Kind: "parent", IssueKey: b.Key}, http.StatusNoContent, nil)
	e.call(t, ownerP, "POST", "/api/issues/"+a.Key+"/run", nil, http.StatusOK, nil)
	if got := e.taskRelations(t, ownerP)[a.Key]; got != `{"subtasks":{"done":0,"total":1}}` {
		t.Errorf("tasks: %s", got)
	}
}

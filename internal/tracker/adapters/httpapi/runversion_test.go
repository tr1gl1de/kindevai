package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
)

// KIN-385 AC: "Run with agent" sends the card's runVersion the person saw; a comment (or any change the agent
// would read) made since is 409 card_changed and starts nothing, the card read again starts.
func TestRunRefusesAStaleCardVersion(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	(&RunHandler{Runs: &app.Runs{Repo: sqlite.New(e.db), Access: e.svc.Access, Audit: e.svc.Audit, Workflow: e.wf,
		Tx: e.svc.Tx}}).Register(e.mux)
	card := e.create("admin", "p1", CreateIssueRequest{Title: "Login", Description: "Text"})
	var seen IssueView
	e.ok(e.do("admin", "GET", "/api/issues/"+card.Key, nil), http.StatusOK, &seen)
	if seen.RunVersion == "" {
		t.Fatal("no runVersion")
	}
	e.ok(e.do("alice", "POST", "/api/issues/"+card.Key+"/comments", CommentRequest{Body: "Also drop the old table"}),
		http.StatusCreated, nil)
	rec := e.do("admin", "POST", "/api/issues/"+card.Key+"/run", RunIssueRequest{Version: seen.RunVersion})
	var body struct{ Error string }
	if _ = json.Unmarshal(rec.Body.Bytes(), &body); rec.Code != http.StatusConflict || body.Error != "card_changed" {
		t.Fatalf("stale run: %d %s", rec.Code, rec.Body)
	}
	var again IssueView
	e.ok(e.do("admin", "GET", "/api/issues/"+card.Key, nil), http.StatusOK, &again)
	if again.Task != nil || again.RunVersion == seen.RunVersion {
		t.Fatalf("after the refusal: task %+v, version %q", again.Task, again.RunVersion)
	}
	e.ok(e.do("admin", "POST", "/api/issues/"+card.Key+"/run", RunIssueRequest{Version: again.RunVersion}), http.StatusOK, nil)
}

package httpapi_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

// commandsSetup is a chat with a run loop, a project and the two people of mine{}: the owner and an admin, who has a
// main chat of their own and no right on the project's.
func commandsSetup(t *testing.T) (*http.ServeMux, *onePlacer) {
	t.Helper()
	d := dbtest.Open(t)
	for _, q := range []string{
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x')",
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('owner','owner','h','owner','x'), ('admin','admin','h','user','x')",
	} {
		if _, err := d.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	svc := &app.Service{Repo: sqlite.New(d), Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Tx: db.Transactor{DB: d},
		Access: access{}, Projects: mine{}, Tasks: noTasks{}, Now: time.Now, NewID: func() string { n++; return fmt.Sprint("id", n) }}
	pl := &onePlacer{}
	mux := http.NewServeMux()
	(&httpapi.Handler{Service: svc, Runs: &app.Runs{Svc: svc, Placer: pl, Brief: oneBrief{}}}).Register(mux)
	return mux, pl
}

func commandNames(t *testing.T, body []byte) string {
	t.Helper()
	var v httpapi.CommandsView
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	var names []string
	for _, c := range v.Commands {
		if c.Description == "" {
			t.Errorf("%s has no description", c.Name)
		}
		names = append(names, c.Name)
	}
	return strings.Join(names, " ")
}

// The catalog is served to whoever may use the chat: not to a stranger, not for a project that is not theirs, and no
// path names another person's main chat.
func TestCommandsCatalogNeedsAccessToTheChat(t *testing.T) {
	t.Parallel()
	mux, _ := commandsSetup(t)
	const project, main = "/api/projects/p1/orchestrator/commands", "/api/orchestrator/commands"
	if rec := do(mux, "", "GET", project, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous %d", rec.Code)
	}
	if rec := do(mux, "", "GET", main, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous, main chat %d", rec.Code)
	}
	rec := do(mux, "owner", "GET", project, "")
	if rec.Code != http.StatusOK || commandNames(t, rec.Body.Bytes()) != "help tasks waiting new report clear" {
		t.Fatalf("owner %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"name":"new","description":"Create a task from the text; you confirm it on a card","argument":true`) {
		t.Fatalf("the wire form: %s", rec.Body)
	}
	if rec := do(mux, "owner", "GET", main, ""); rec.Code != http.StatusOK || commandNames(t, rec.Body.Bytes()) != "help tasks waiting clear" {
		t.Fatalf("owner's main chat %d %s", rec.Code, rec.Body)
	}
	for _, c := range []struct{ user, path string }{
		{"stranger", project}, // not their project
		{"admin", project},    // a main chat of their own gives no right on the project's
		{"stranger", main},    // nothing to manage: no main chat
		{"admin", "/api/projects/user:owner/orchestrator/commands"}, // another person's main chat
		{"owner", "/api/projects/user:owner/orchestrator/commands"}, // not even one's own by that path
	} {
		if rec := do(mux, c.user, "GET", c.path, ""); rec.Code != http.StatusNotFound {
			t.Errorf("%s GET %s: %d %s", c.user, c.path, rec.Code, rec.Body)
		}
	}
}

// A posted command is stored as one, answered by the platform's message next to it, and starts no run; sent again under
// its request key it is not run twice.
func TestPostedCommandIsAnsweredWithoutARun(t *testing.T) {
	t.Parallel()
	mux, pl := commandsSetup(t)
	const msgs = "/api/projects/p1/orchestrator/messages"
	first := do(mux, "owner", "POST", msgs, `{"text":"/new Fix the login","requestKey":"abcdef0123456789"}`)
	again := do(mux, "owner", "POST", msgs, `{"text":"/new Fix the login","requestKey":"abcdef0123456789"}`)
	if first.Code != http.StatusCreated || again.Code != http.StatusOK || first.Body.String() != again.Body.String() {
		t.Fatalf("%d %s / %d %s", first.Code, first.Body, again.Code, again.Body)
	}
	if !strings.Contains(first.Body.String(), `"command":"new"`) {
		t.Fatalf("the message does not say it is a command: %s", first.Body)
	}
	if rec := do(mux, "owner", "POST", msgs, `{"text":"/deploy"}`); rec.Code != http.StatusCreated {
		t.Fatalf("unknown command %d %s", rec.Code, rec.Body)
	}
	if pl.placed != 0 {
		t.Fatalf("a run was placed %d times", pl.placed)
	}
	var list httpapi.MessagesView
	if err := json.Unmarshal(do(mux, "owner", "GET", msgs, "").Body.Bytes(), &list); err != nil || len(list.Messages) != 4 {
		t.Fatalf("messages %+v %v", list, err)
	}
	unknown, typed, held, command := list.Messages[0], list.Messages[1], list.Messages[2], list.Messages[3]
	if command.Command != "new" || command.Role != "user" || held.Role != "system" || held.Code != "command_held" || held.Params.Command != "new" || held.Command != "" {
		t.Fatalf("%+v / %+v", command, held)
	}
	if typed.Command != "deploy" || unknown.Code != "command_unknown" || unknown.Params.Command != "deploy" || !strings.Contains(unknown.Text, "/help") {
		t.Fatalf("%+v / %+v", typed, unknown)
	}
	var acts httpapi.ActionsView
	if err := json.Unmarshal(do(mux, "owner", "GET", "/api/projects/p1/orchestrator/actions", "").Body.Bytes(), &acts); err != nil || len(acts.Actions) != 1 {
		t.Fatalf("actions %+v %v", acts, err)
	}
	if a := acts.Actions[0]; a.Type != "create_task" || a.Status != "pending_confirmation" || a.MessageID != command.ID || a.Proposal == nil || a.Proposal.Title != "Fix the login" {
		t.Fatalf("action %+v", a)
	}
	// An ordinary message still starts its run.
	if rec := do(mux, "owner", "POST", msgs, `{"text":"what does /new do?"}`); rec.Code != http.StatusCreated || pl.placed != 1 {
		t.Fatalf("post %d placed %d", rec.Code, pl.placed)
	}
	if rec := do(mux, "stranger", "POST", msgs, `{"text":"/new sneak in"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("a stranger's command %d", rec.Code)
	}
}

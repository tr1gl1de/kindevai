package httpapi_test

import (
	"context"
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
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

type onePlacer struct {
	placed int
	fence  int64
}

func (p *onePlacer) Place(_ context.Context, r app.PlaceRequest) (app.Placement, bool, error) {
	p.placed++
	p.fence = r.Fence
	return app.Placement{RunnerID: "r1", Agent: "claude", Timeout: time.Minute}, true, nil
}
func (*onePlacer) Cancel(context.Context, string, string, int64, string) error { return nil }

type oneBrief struct{}

func (oneBrief) Tasks(context.Context, string) ([]domain.TaskLine, error) { return nil, nil }

type oneTools struct{ after []int64 }

func (o *oneTools) Tools(_ context.Context, _ string, _, c int64, _ bool) (app.ToolsPage, error) {
	o.after = append(o.after, c)
	return app.ToolsPage{Calls: map[string]any{"calls": []string{"x"}}, Next: c + 3, Capped: true}, nil
}

// KIN-539: a posted message starts a run; the live endpoint serves its tool calls from the reader's cursor, only to
// someone who may use the project.
func TestPostStartsRunAndLiveServesToolsFromCursor(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(t.Context(), "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x')"); err != nil {
		t.Fatal(err)
	}
	n := 0
	svc := &app.Service{Repo: sqlite.New(d), Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Tx: db.Transactor{DB: d},
		Access: access{}, Tasks: noTasks{}, Now: time.Now, NewID: func() string { n++; return fmt.Sprint("id", n) }}
	pl, tools := &onePlacer{}, &oneTools{}
	runs := &app.Runs{Svc: svc, Placer: pl, Brief: oneBrief{}, Tools: tools}
	mux := http.NewServeMux()
	(&httpapi.Handler{Service: svc, Runs: runs}).Register(mux)

	const live = "/api/projects/p1/orchestrator/live"
	var v httpapi.LiveView
	rec := do(mux, "owner", "GET", live, "")
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil || v.State != "" || v.Running {
		t.Fatalf("idle: %d %s", rec.Code, rec.Body)
	}
	if rec := do(mux, "owner", "POST", "/api/projects/p1/orchestrator/messages", `{"text":"hi"}`); rec.Code != http.StatusCreated || pl.placed != 1 {
		t.Fatalf("post %d placed %d", rec.Code, pl.placed)
	}
	rec = do(mux, "owner", "GET", live+"?toolsAfter=4", "")
	v = httpapi.LiveView{}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil || v.State != "running" || !v.Running || v.ToolsNext != 7 || !v.ToolsCapped ||
		v.Tools == nil || tools.after[0] != 4 || v.RunID == "" {
		t.Fatalf("live: %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("live must not be cached")
	}
	// KIN-700: the reply while it is written, from the reader's position; absent before the first word.
	if strings.Contains(rec.Body.String(), `"reply"`) {
		t.Fatalf("a reply before its text: %s", rec.Body)
	}
	if err := runs.AddAnswer("c1", "r1", domain.StepPrefix+v.RunID, pl.fence, `{"reply":"Hello","actions":[{"title":"ACTION"}]}`); err != nil {
		t.Fatal(err)
	}
	rec = do(mux, "owner", "GET", live+"?toolsAfter=4&replyAfter=2", "")
	if !strings.Contains(rec.Body.String(), `"reply":{"text":"llo","from":2,"next":5}`) || strings.Contains(rec.Body.String(), "ACTION") {
		t.Fatalf("live reply: %s", rec.Body)
	}
	for _, c := range []struct {
		user, path string
		code       int
	}{{"", live, 401}, {"stranger", live, 404}, {"owner", live + "?toolsAfter=-1", 400}, {"owner", live + "?toolsAfter=x", 400},
		{"owner", live + "?replyAfter=-1", 400}, {"stranger", live + "?replyAfter=0", 404}} {
		if rec := do(mux, c.user, "GET", c.path, ""); rec.Code != c.code {
			t.Fatalf("%q %s: %d", c.user, c.path, rec.Code)
		}
	}
}

// KIN-576: stop ends the current run for whoever may write to the chat; another run is a 409, a stranger's a 404.
func TestStopRoute(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(t.Context(), "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x')"); err != nil {
		t.Fatal(err)
	}
	n := 0
	svc := &app.Service{Repo: sqlite.New(d), Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Tx: db.Transactor{DB: d},
		Access: access{}, Tasks: noTasks{}, Now: time.Now, NewID: func() string { n++; return fmt.Sprint("id", n) }}
	runs := &app.Runs{Svc: svc, Placer: noPlacer{}, Brief: oneBrief{}}
	mux := http.NewServeMux()
	(&httpapi.Handler{Service: svc, Runs: runs}).Register(mux)
	const base = "/api/projects/p1/orchestrator/"
	live := func() (v httpapi.LiveView) {
		t.Helper()
		rec := do(mux, "owner", "GET", base+"live", "")
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil {
			t.Fatalf("live %d %s", rec.Code, rec.Body)
		}
		return v
	}
	if rec := do(mux, "owner", "POST", base+"messages", `{"text":"hi"}`); rec.Code != http.StatusCreated {
		t.Fatalf("post %d", rec.Code)
	}
	v := live()
	if v.State != "waiting" || v.Wait != "runners_busy" {
		t.Fatalf("live %+v", v)
	}
	body := `{"runId":"` + v.RunID + `"}`
	for _, c := range []struct {
		user, body string
		code       int
		err        string
	}{
		{"", body, 401, "unauthenticated"}, {"stranger", body, 404, "not_found"}, {"stranger", `{"runId":"nope"}`, 404, "not_found"},
		{"owner", `{"runId":"nope"}`, 409, "not_running"}, {"owner", `{}`, 409, "not_running"}, {"owner", `[`, 400, ""},
	} {
		if rec := do(mux, c.user, "POST", base+"stop", c.body); rec.Code != c.code || !strings.Contains(rec.Body.String(), c.err) {
			t.Fatalf("%q %s: %d %s", c.user, c.body, rec.Code, rec.Body)
		}
	}
	var m httpapi.MessageView
	rec := do(mux, "owner", "POST", base+"stop", body)
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &m) != nil || m.Code != "stopped" || m.Cursor == 0 || m.Params == nil {
		t.Fatalf("stop %d %s", rec.Code, rec.Body)
	}
	if rec := do(mux, "owner", "POST", base+"stop", body); rec.Code != 409 {
		t.Fatalf("twice %d", rec.Code)
	}
	if v := live(); v.State != "stopped" || v.Running || v.Wait != "" {
		t.Fatalf("live %+v", v)
	}
	// In the database too the message counts as answered (a restart finds nothing to do) and the audit has its entry.
	if ids, err := sqlite.New(d).ProjectsWithUnanswered(t.Context()); err != nil || len(ids) != 0 {
		t.Fatalf("unanswered %v %v", ids, err)
	}
	var kinds int
	if err := d.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM audit_events WHERE kind = 'orchestrator.run_stopped'").Scan(&kinds); err != nil || kinds != 1 {
		t.Fatalf("audit %d %v", kinds, err)
	}
	if msgs := do(mux, "owner", "GET", base+"messages", "").Body.String(); !strings.Contains(msgs, `"code":"stopped"`) {
		t.Fatalf("messages %s", msgs)
	}
}

type noPlacer struct{}

func (noPlacer) Place(context.Context, app.PlaceRequest) (app.Placement, bool, error) {
	return app.Placement{Wait: domain.WaitRunnersBusy}, false, nil
}
func (noPlacer) Cancel(context.Context, string, string, int64, string) error { return nil }

// KIN-539: confirm and dismiss are routes of the people who may use the project; a decided action is a 409.
func TestConfirmAndDismissRoutes(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(t.Context(), "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x')"); err != nil {
		t.Fatal(err)
	}
	n := 0
	svc := &app.Service{Repo: sqlite.New(d), Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Tx: db.Transactor{DB: d},
		Access: access{}, Tasks: noTasks{}, Now: time.Now, NewID: func() string { n++; return fmt.Sprint("id", n) }}
	mux := http.NewServeMux()
	(&httpapi.Handler{Service: svc}).Register(mux)
	hold := func(*domain.Action) (app.Verdict, string) { return app.VerdictHold, "" }
	var recs []domain.ActionRecord
	for range 2 {
		rec, err := svc.SubmitWith(t.Context(), auth.Principal{UserID: "owner"}, "p1", "", []byte(`{"type":"create_task","title":"x"}`), hold)
		if err != nil {
			t.Fatal(err)
		}
		recs = append(recs, rec)
	}
	base := "/api/projects/p1/orchestrator/actions/"
	if rec := do(mux, "stranger", "POST", base+recs[0].ID+"/confirm", "{}"); rec.Code != http.StatusNotFound {
		t.Fatalf("stranger %d", rec.Code)
	}
	if rec := do(mux, "", "POST", base+recs[0].ID+"/confirm", "{}"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous %d", rec.Code)
	}
	var v httpapi.ActionView
	rec := do(mux, "owner", "POST", base+recs[0].ID+"/dismiss", "{}")
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil || v.Status != "dismissed" {
		t.Fatalf("dismiss %d %s", rec.Code, rec.Body)
	}
	if rec := do(mux, "owner", "POST", base+recs[0].ID+"/confirm", "{}"); rec.Code != http.StatusConflict {
		t.Fatalf("decided twice %d", rec.Code)
	}
	if rec := do(mux, "owner", "POST", base+"nope/confirm", "{}"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown %d", rec.Code)
	}
	// With no executor wired the confirmed action is accepted and nothing else happens.
	rec = do(mux, "owner", "POST", base+recs[1].ID+"/confirm", fmt.Sprintf(`{"payloadHash":%q}`, recs[1].PayloadHash))
	v = httpapi.ActionView{}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &v) != nil || v.Status != "accepted" {
		t.Fatalf("confirm %d %s", rec.Code, rec.Body)
	}
}

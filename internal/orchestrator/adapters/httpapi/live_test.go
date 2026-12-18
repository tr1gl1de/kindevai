package httpapi_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

type onePlacer struct{ placed int }

func (p *onePlacer) Place(context.Context, app.PlaceRequest) (app.Placement, bool, error) {
	p.placed++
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
	for _, c := range []struct {
		user, path string
		code       int
	}{{"", live, 401}, {"stranger", live, 404}, {"owner", live + "?toolsAfter=-1", 400}, {"owner", live + "?toolsAfter=x", 400}} {
		if rec := do(mux, c.user, "GET", c.path, ""); rec.Code != c.code {
			t.Fatalf("%q %s: %d", c.user, c.path, rec.Code)
		}
	}
}

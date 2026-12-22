package httpapi_test

import (
	"context"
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

type oneTask struct{ noTasks }

func (oneTask) InProject(_ context.Context, project string, ids, _ []string) ([]domain.TaskRef, error) {
	for _, id := range ids {
		if id == "t1" && project == "p1" {
			return []domain.TaskRef{{ID: "t1", Title: "Add login", State: "PLANNING"}}, nil
		}
	}
	return nil, nil
}

type creates struct{}

func (creates) Execute(context.Context, string, string, auth.Principal, domain.Action) (domain.Outcome, error) {
	return domain.Outcome{TaskID: "t1"}, nil
}

// KIN-572: the wire shape of an action's tasks and a message's code, from real rows; a row written before the columns
// existed shows its text and no code.
func TestOutcomesOverHTTP(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	exec := func(q string) {
		t.Helper()
		if _, err := d.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x')")
	n := 0
	svc := &app.Service{Repo: sqlite.New(d), Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Tx: db.Transactor{DB: d},
		Access: access{}, Tasks: oneTask{}, Executor: creates{}, Now: time.Now, NewID: func() string { n++; return fmt.Sprint("id", n) }}
	mux := http.NewServeMux()
	(&httpapi.Handler{Service: svc}).Register(mux)
	p := auth.Principal{UserID: "owner"}

	for _, a := range []string{`{"type":"create_task","title":"x"}`, `{"type":"cancel_task","taskId":"KIN-12"}`} {
		if _, err := svc.Submit(t.Context(), p, "p1", "", []byte(a)); err != nil {
			t.Fatal(err)
		}
	}
	body := do(mux, "owner", "GET", "/api/projects/p1/orchestrator/actions", "").Body.String()
	if strings.Count(body, `"tasks":[{"id":"t1","title":"Add login","state":"PLANNING"}]`) != 1 || strings.Count(body, `"tasks":[]`) != 1 {
		t.Fatalf("actions %s", body)
	}

	if err := svc.PostSystem(t.Context(), "p1", "k1", "Add login: merged (PR #5)",
		domain.TaskNotice(domain.NoticeTaskMerged, "t1", 5, "Add login", "Done it")); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO orchestrator_messages(id, session_id, project_id, role, text, created_at)
		SELECT 'old', id, 'p1', 'system', 'Old: merged', 'x' FROM orchestrator_sessions`)
	body = do(mux, "owner", "GET", "/api/projects/p1/orchestrator/messages", "").Body.String()
	if !strings.Contains(body, `"code":"task_merged","params":{"taskId":"t1","pullRequest":5,"untrusted":{"title":"Add login","summary":"Done it"}}`) ||
		!strings.Contains(body, `"text":"Add login: merged (PR #5)"`) || !strings.Contains(body, `"text":"Old: merged"`) ||
		strings.Count(body, `"code"`) != 1 || strings.Count(body, `"params"`) != 1 {
		t.Fatalf("messages %s", body)
	}
}

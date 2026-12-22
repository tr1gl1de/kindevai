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
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

type plan struct{ rev *int }

func (p plan) CurrentSteps(context.Context, string) (int, []domain.Step, error) {
	return *p.rev, []domain.Step{{Key: "auth", Title: "Check auth"}}, nil
}

type ran struct{ got *domain.Action }

func (r ran) Execute(_ context.Context, _, _ string, _ auth.Principal, a domain.Action) (domain.Outcome, error) {
	*r.got = a
	return domain.Outcome{}, nil
}

type held struct{ oneTask }

func (held) ProjectOf(context.Context, string) (string, error) { return "p1", nil }

// KIN-582: a held action shows the server's decode of it, and a tap confirms that and nothing else.
func TestProposalIsShownAndConfirmationIsBoundToIt(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	if _, err := d.ExecContext(t.Context(), "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1','a','A','x')"); err != nil {
		t.Fatal(err)
	}
	n, rev := 0, 3
	var got domain.Action
	svc := &app.Service{Repo: sqlite.New(d), Audit: &auditapp.Service{Repo: auditdb.New(d), Now: time.Now}, Tx: db.Transactor{DB: d},
		Access: access{}, Tasks: held{}, Executor: ran{&got}, Plans: plan{&rev}, Now: time.Now, NewID: func() string { n++; return fmt.Sprint("id", n) }}
	mux := http.NewServeMux()
	(&httpapi.Handler{Service: svc}).Register(mux)
	hold := func(*domain.Action) (app.Verdict, string) { return app.VerdictHold, "" }
	rec, err := svc.SubmitWith(t.Context(), auth.Principal{UserID: "owner"}, "p1", "",
		[]byte(`{"type":"revise_plan","taskId":"t1","steps":[{"key":"new","title":"Tests\u202e"}]}`), hold)
	if err != nil {
		t.Fatal(err)
	}
	var page httpapi.ActionsView
	list := do(mux, "owner", "GET", "/api/projects/p1/orchestrator/actions", "").Body.Bytes()
	if err := json.Unmarshal(list, &page); err != nil || len(page.Actions) != 1 {
		t.Fatalf("%s %v", list, err)
	}
	q := page.Actions[0].Proposal
	if q == nil || q.PlanRevision != 3 || len(q.Steps) != 1 || q.Steps[0].Title != "Tests" || q.Steps[0].Change != "added" ||
		len(q.Removed) != 1 || q.Removed[0].Key != "auth" {
		t.Fatalf("proposal %s", list)
	}

	url := "/api/projects/p1/orchestrator/actions/" + rec.ID + "/confirm"
	body := func(hash string, rev int) string {
		return fmt.Sprintf(`{"payloadHash":%q,"planRevision":%d}`, hash, rev)
	}
	for _, stale := range []string{`{}`, body("other", 3), body(rec.PayloadHash, 2)} {
		if w := do(mux, "owner", "POST", url, stale); w.Code != http.StatusConflict {
			t.Fatalf("%s: %d %s", stale, w.Code, w.Body)
		}
	}
	rev = 4 // somebody revised the plan since
	if w := do(mux, "owner", "POST", url, body(rec.PayloadHash, 3)); w.Code != http.StatusConflict {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := do(mux, "owner", "POST", url, body(rec.PayloadHash, 4)); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got.BaseRevision != 4 || string(got.Steps) != `[{"key":"new","title":"Tests"}]` {
		t.Fatalf("ran %d %s", got.BaseRevision, got.Steps)
	}
}

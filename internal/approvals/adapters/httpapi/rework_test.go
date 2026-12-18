package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/approvals/app"
	"github.com/tr1gl1de/kindevai/internal/approvals/domain"
	wf "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// reworkWF is the real workflow port, except that the task already waits VERIFYING and rework only counts calls.
type reworkWF struct {
	app.Workflow
	mu      sync.Mutex
	comment []string
	err     error
}

func (w *reworkWF) Task(ctx context.Context, id string) (app.TaskRef, error) {
	t, err := w.Workflow.Task(ctx, id)
	t.State = app.TaskVerifying
	return t, err
}

func (w *reworkWF) ReopenForRework(_ context.Context, _ string, _ int, c string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.err != nil {
		return w.err
	}
	w.comment = append(w.comment, c)
	return nil
}

// reworkTask is an L2 task whose plan was accepted: its merge approval is pending.
func reworkTask(t *testing.T) (stack, *reworkWF, string, map[string]any) {
	t.Helper()
	s := newStack(t)
	task, err := s.wf.CreateTask(t.Context(), "p1", "Add billing tables", "", "u-bob")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.wf.StartAnalysis(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.wf.SubmitPlan(t.Context(), task.ID, plan(wf.RiskL1, "v1", "db/migrations"), "planner"); err != nil {
		t.Fatal(err)
	}
	var merge map[string]any
	for _, it := range s.list(t, "owner", "?state=pending") {
		if it["scope"] == "integrate_dev" {
			merge = it
		}
	}
	if merge == nil {
		t.Fatal("no pending merge approval")
	}
	w := &reworkWF{Workflow: s.apv.Workflow}
	s.apv.Workflow = w
	return s, w, task.ID, merge
}

func TestReviewRework_NonOwnerForbiddenOverHTTP(t *testing.T) {
	t.Parallel()
	s, w, id, m := reworkTask(t)
	body := map[string]any{"planRevision": m["planRevision"], "planHash": m["planHash"], "comment": "rename it"}
	for _, u := range []string{"alice", "bob", "carol", "nobody"} {
		rec, out := s.do(t, u, "POST", "/api/tasks/"+id+"/review/rework", body)
		if rec.Code != http.StatusForbidden && rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s: %d %v", u, rec.Code, out)
		}
	}
	if len(w.comment) != 0 {
		t.Fatal("a non-owner reworked")
	}
	if rec, _ := s.do(t, "owner", "POST", "/api/approvals/"+m["id"].(string)+"/approve", map[string]any{}); rec.Code == http.StatusOK {
		t.Fatal("an empty approve passed")
	}
}

func TestReviewRework_OwnerOnlyAndStepUp(t *testing.T) {
	t.Parallel()
	s, w, id, m := reworkTask(t)
	body := map[string]any{"planRevision": m["planRevision"], "planHash": m["planHash"], "comment": "rename it"}
	for _, u := range []string{"alice", "bob", "carol"} {
		if rec, _ := s.do(t, u, "POST", "/api/tasks/"+id+"/review/rework", body); rec.Code != http.StatusForbidden {
			t.Fatalf("%s: %d", u, rec.Code)
		}
	}
	if len(w.comment) != 0 {
		t.Fatal("a non-owner reworked")
	}
	// Like a rejection it asks no step-up (it grants nothing), even where the fake step-up refuses everything.
	s.refuse.Store(true)
	if rec, out := s.do(t, "owner", "POST", "/api/tasks/"+id+"/review/rework", body); rec.Code != http.StatusOK || out["state"] != "superseded" {
		t.Fatalf("owner: %d %v", rec.Code, out)
	}
	if rec, out := s.do(t, "owner", "POST", "/api/tasks/"+id+"/review/rework", body); rec.Code != http.StatusConflict || out["error"] != "not_ready" {
		t.Fatalf("double click: %d %v", rec.Code, out)
	}
	if len(w.comment) != 1 || w.comment[0] != "rename it" {
		t.Fatalf("rounds %v", w.comment)
	}
}

func TestReviewRework_APIValidationAndExhaustion(t *testing.T) {
	t.Parallel()
	s, w, id, m := reworkTask(t)
	path := "/api/tasks/" + id + "/review/rework"
	mk := func(comment, hash, key string) map[string]any {
		return map[string]any{"planRevision": m["planRevision"], "planHash": hash, "comment": comment, "requestKey": key}
	}
	hash := m["planHash"].(string)
	if rec, out := s.do(t, "owner", "POST", path, mk(" ", hash, "")); rec.Code != http.StatusUnprocessableEntity || out["field"] != "comment" {
		t.Fatalf("empty: %d %v", rec.Code, out)
	}
	if rec, _ := s.do(t, "owner", "POST", path, mk("x", strings.Repeat("0", 64), "")); rec.Code != http.StatusConflict {
		t.Fatalf("stale: %d", rec.Code)
	}
	if rec, _ := s.do(t, "owner", "POST", path, mk("x", hash, "no good")); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("key: %d", rec.Code)
	}
	w.err = wfExhausted()
	if rec, out := s.do(t, "owner", "POST", path, mk("x", hash, "")); rec.Code != http.StatusConflict || out["error"] != "rework_exhausted" {
		t.Fatalf("exhausted: %d %v", rec.Code, out)
	}
	w.err = nil
	if rec, _ := s.do(t, "owner", "POST", path, mk("x", hash, "")); rec.Code != http.StatusOK { // it stayed pending
		t.Fatalf("after: %d", rec.Code)
	}
}

func wfExhausted() error { return domain.ErrReworkExhausted }

package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	wf "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-618: an approval that waits on a plan stored with characters the Owner cannot see is refused with that reason;
// the request stays pending and can be rejected.
func TestPendingApprovalOfAPlanWithHiddenCharacters(t *testing.T) {
	t.Parallel()
	s := newStack(t)
	ctx := t.Context()
	task, err := s.wf.CreateTask(ctx, "p1", "Add billing tables", "", "u-bob")
	if err != nil {
		t.Fatal(err)
	}
	s.hold(t, task.ID)
	if _, err := s.wf.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	rev, err := s.wf.SubmitPlan(ctx, task.ID, plan(wf.RiskL1, "v1", "db/migrations"), "planner")
	if err != nil {
		t.Fatal(err)
	}
	old := rev.Plan()
	old.Summary += "\U000E0070"
	raw, err := old.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	hash, err := old.Hash()
	if err != nil {
		t.Fatal(err)
	}
	// The stored rows as the previous version wrote them.
	for _, q := range []struct {
		query string
		args  []any
	}{
		{"DROP TRIGGER task_plan_revisions_immutable", nil},
		{"UPDATE task_plan_revisions SET plan_json = ?, plan_hash = ?", []any{string(raw), hash}},
		{"UPDATE approvals SET plan_hash = ?", []any{hash}},
	} {
		if _, err := s.d.ExecContext(ctx, q.query, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	id := pendingExecute(t, s.list(t, "owner", "?state=pending"))["id"].(string)
	decide := map[string]any{"planRevision": 1, "planHash": hash, "comment": "new plan please"}

	w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+id+"/approve", decide)
	if w.Code != http.StatusConflict || body["error"] != "hidden_text" || !strings.Contains(body["message"].(string), "request a new plan on the task page") {
		t.Fatalf("approve = %d %v", w.Code, body)
	}
	pendingExecute(t, s.list(t, "owner", "?state=pending"))
	// Refused before anybody is asked to prove who they are.
	s.refuse.Store(true)
	if w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+id+"/approve", decide); w.Code != http.StatusConflict ||
		body["error"] != "hidden_text" {
		t.Fatalf("approve without a step-up = %d %v", w.Code, body)
	}
	s.refuse.Store(false)
	if w, body := s.do(t, "owner", http.MethodPost, "/api/approvals/"+id+"/reject", decide); w.Code != http.StatusOK {
		t.Fatalf("reject = %d %v", w.Code, body)
	}
}

package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
)

// KIN-441 review: merging without CI needs a fresh step-up (sensitive, autonomy family) once the use case would
// accept it; a task that is not blocked on CI, or a member, is refused before any prompt; without a step-up service
// the merge is refused.
func TestMergeWithoutCINeedsStepUp(t *testing.T) {
	t.Parallel()
	var asked []string
	srv, svc, d := newServerWith(t, func(scope func(*http.Request) string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asked = append(asked, scope(r))
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"step_up_required","scope":"` + scope(r) + `"}`))
		})
	})
	task, err := svc.CreateTask(t.Context(), "p1", "Export", "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/tasks/" + task.ID + "/merge-without-ci"
	if c := call(t, srv, "owner", "POST", path, `{"confirm":true}`, nil); c != http.StatusConflict || len(asked) != 0 {
		t.Fatalf("not blocked on CI = %d, asked %v", c, asked)
	}
	if _, err := d.ExecContext(t.Context(), "UPDATE tasks SET state = 'BLOCKED', block_reason = 'ci', blocked_from = 'VERIFYING' WHERE id = ?", task.ID); err != nil {
		t.Fatal(err)
	}
	if c := call(t, srv, "member", "POST", path, `{"confirm":true}`, nil); c != http.StatusForbidden || len(asked) != 0 {
		t.Fatalf("member = %d, asked %v", c, asked)
	}
	var body map[string]string
	if c := call(t, srv, "owner", "POST", path, `{"confirm":true}`, &body); c != http.StatusForbidden || body["scope"] != MergeWithoutCIScope(task.ID) ||
		!strings.HasPrefix(body["scope"], "merge_without_ci:") {
		t.Fatalf("without step-up = %d %v", c, body)
	}
	stepuptest.Covers(t, "POST /api/tasks/{id}/merge-without-ci", "merge_without_ci:id")
}

func TestMergeWithoutCIRefusedWithoutStepUpService(t *testing.T) {
	t.Parallel()
	srv, svc, d := newServerWith(t, nil)
	task, _ := svc.CreateTask(t.Context(), "p1", "Export", "", "owner")
	if _, err := d.ExecContext(t.Context(), "UPDATE tasks SET state = 'BLOCKED', block_reason = 'ci', blocked_from = 'VERIFYING' WHERE id = ?", task.ID); err != nil {
		t.Fatal(err)
	}
	var body map[string]string
	if c := call(t, srv, "owner", "POST", "/api/tasks/"+task.ID+"/merge-without-ci", `{"confirm":true}`, &body); c != http.StatusForbidden || body["error"] != "step_up_required" {
		t.Fatalf("without a step-up service = %d %v", c, body)
	}
}

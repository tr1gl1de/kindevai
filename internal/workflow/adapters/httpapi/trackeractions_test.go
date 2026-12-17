package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-487): GET /api/tasks/{id}/tracker-actions lists the task's actions for any member of the project, read-only
// roles included: kind, issue, stage, commit, status, reason, time; the comment text is cut at 200 characters; a
// stranger gets 404.
func TestTrackerActionsAPI(t *testing.T) {
	t.Parallel()
	srv, svc := newServer(t)
	svc.Access = access{"owner": {"p1": app.RoleOwner}, "viewer": {"p1": "viewer"}, "outsider": {"p2": app.RoleProjectAdmin}}
	task, err := svc.CreateTask(t.Context(), "p1", "T", "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	svc.TrackerOutcomes = func(_ context.Context, taskID string) ([]domain.TrackerOutcome, error) {
		if taskID != task.ID {
			t.Errorf("task %q", taskID)
		}
		return []domain.TrackerOutcome{
			{Kind: "close", Issue: "KIN-5", Commit: strings.Repeat("a", 40), Repository: "acme/app", Status: "rejected",
				Reason: "commit_not_referencing_issue", CreatedAt: at, UpdatedAt: at},
			{Kind: "comment", Issue: "KIN-6", Text: strings.Repeat("я", 300), Status: "applied", CreatedAt: at.Add(time.Minute), UpdatedAt: at},
		}, nil
	}
	path := "/api/tasks/" + task.ID + "/tracker-actions"
	var got TrackerActionsView
	if code := call(t, srv, "viewer", http.MethodGet, path, "", &got); code != http.StatusOK || len(got.Actions) != 2 {
		t.Fatalf("viewer: %d %+v", code, got)
	}
	a, c := got.Actions[0], got.Actions[1]
	if a.Kind != "close" || a.Issue != "KIN-5" || a.Status != "rejected" || a.Reason != "commit_not_referencing_issue" ||
		a.Commit != strings.Repeat("a", 40) || a.CommitURL != "https://github.com/acme/app/commit/"+strings.Repeat("a", 40) || !a.CreatedAt.Equal(at) {
		t.Fatalf("view %+v", a)
	}
	if n := len([]rune(c.Text)); n != 200 || !c.TextCut {
		t.Fatalf("text %d runes, cut %v", n, c.TextCut)
	}
	if code := call(t, srv, "outsider", http.MethodGet, path, "", nil); code != http.StatusNotFound {
		t.Fatalf("outsider: %d", code)
	}
	svc.TrackerOutcomes = nil
	if code := call(t, srv, "viewer", http.MethodGet, path, "", &got); code != http.StatusOK || len(got.Actions) != 0 {
		t.Fatalf("none: %d %+v", code, got)
	}
}

// Review KIN-487: the agent's words lose bidi, zero-width and control characters before the cut.
func TestTrackerActionViewCleansText(t *testing.T) {
	t.Parallel()
	v := trackerActionView(domain.TrackerOutcome{Kind: "cl\u202Eose", Issue: "KIN-\u200B5", Stage: "In\x00 Review",
		Commit: "ab\u202Ec", Text: "x\u202Ey\u200Bz\x1b!\nok", Status: "rejected"})
	if v.Kind != "close" || v.Issue != "KIN-5" || v.Stage != "In Review" || v.Commit != "abc" || v.Text != "xyz!\nok" {
		t.Fatalf("%+v", v)
	}
}

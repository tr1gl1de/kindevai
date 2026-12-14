package httpapi

import (
	"context"
	"net/http"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// gate is the approvals context as the discussion needs it: it notes who was named as a starter.
type gate struct{ named []string }

func (g *gate) TaskStarted(_ context.Context, t domain.Task, user string) error {
	g.named = append(g.named, t.ID+"/"+user)
	return nil
}
func (g *gate) PlanNeedsOwner(context.Context, domain.Task, domain.PlanRevision) (bool, error) {
	return true, nil
}
func (g *gate) RequestStart(context.Context, domain.Task, domain.PlanRevision) error { return nil }
func (g *gate) AuthorizeStart(context.Context, domain.Task, domain.PlanRevision) (app.StartDecision, error) {
	return app.StartNeedsApproval, nil
}

// KIN-384: where the Owner has not let members start agents, every refusal says so.
func TestAMemberIsToldWhyNothingStarts(t *testing.T) {
	t.Parallel()
	do, upload, ownersBase, _, _ := attachServer(t, domain.DefaultAttachmentLimits())
	if c := upload("member", "a.png", pngBytes, nil); c != http.StatusForbidden {
		t.Fatalf("a file on the Owner's task: %d", c)
	}
	ownersTask := ownersBase[:len(ownersBase)-len("/discussion")]
	var body struct {
		Error string `json:"error"`
	}
	if c := do("member", "POST", "/api/tasks", `{"projectId":"p1","title":"Mine"}`, &body); c != http.StatusForbidden || body.Error != "member_starts_off" {
		t.Fatalf("off: %d %s", c, body.Error)
	}
	var d DetailView
	if c := do("member", "GET", ownersTask, "", &d); c != http.StatusOK || d.CanWork || d.WhyNot != "member_starts_off" || d.CanManage {
		t.Fatalf("off: %d %+v", c, d)
	}
}

// KIN-384: a member creates a task, writes in its plan chat and cancels it; others' tasks stay closed to them.
func TestAMemberWorksWhereAllowed(t *testing.T) {
	t.Parallel()
	srv, ownersID, svc, _ := discussionSetup(t)
	g := &gate{}
	svc.Starts = g
	svc.Access.(access)["member"]["p1"] = "starter"
	do := func(user, method, path, body string, out any) int { return call(t, srv, user, method, path, body, out) }
	var body struct {
		Error string `json:"error"`
	}
	for _, path := range []string{"/plan", "/cancel", "/retry", "/resume", "/merge-without-ci", "/retry-merge", "/discussion/messages"} {
		payload := map[string]string{"/discussion/messages": `{"text":"hi"}`, "/cancel": `{"reason":"x"}`, "/merge-without-ci": `{"confirm":true}`}[path]
		c := do("member", "POST", "/api/tasks/"+ownersID+path, payload, &body)
		if c != http.StatusForbidden && c != http.StatusServiceUnavailable {
			t.Errorf("%s on the Owner's task: %d %s", path, c, body.Error)
		}
	}
	var d DetailView
	if c := do("member", "POST", "/api/tasks", `{"projectId":"p1","title":"Mine"}`, &d); c != http.StatusCreated || !d.CanWork || d.CanManage || d.StartedBy != "member" {
		t.Fatalf("create: %d %+v", c, d)
	}
	id := d.Task.ID
	if _, err := svc.StartAnalysis(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	plan := domain.Plan{Summary: "S", Risk: domain.RiskL1, MaxParallel: 1, Steps: []domain.PlanStep{{Key: "a", Title: "A",
		Repository: "acme/app", Scope: []string{"x/**"}}}}
	if _, err := svc.SubmitPlan(t.Context(), id, plan, "planner/claude"); err != nil {
		t.Fatal(err)
	}
	var m MessageView
	if c := do("member", "POST", "/api/tasks/"+id+"/discussion/messages", `{"text":"Do more"}`, &m); c != http.StatusAccepted {
		t.Fatalf("chat: %d", c)
	}
	if len(g.named) != 1 || g.named[0] != id+"/member" {
		t.Fatalf("the chat did not name the member: %v", g.named)
	}
	var th ThreadView
	if c := do("member", "GET", "/api/tasks/"+id+"/discussion", "", &th); c != http.StatusOK || !th.CanWrite {
		t.Fatalf("thread %d %+v", c, th)
	}
	if c := do("member", "GET", "/api/tasks/"+ownersID+"/discussion", "", &th); c != http.StatusOK || th.CanWrite {
		t.Fatalf("the Owner's thread %d %+v", c, th)
	}
	if c := do("member", "POST", "/api/tasks/"+id+"/cancel", `{"reason":"not needed"}`, &d); c != http.StatusOK || d.Task.State != "CANCELLED" {
		t.Fatalf("cancel %d %+v", c, d.Task)
	}
	if c := do("outsider", "GET", "/api/tasks/"+id, "", nil); c != http.StatusNotFound {
		t.Fatalf("outsider %d", c)
	}
}

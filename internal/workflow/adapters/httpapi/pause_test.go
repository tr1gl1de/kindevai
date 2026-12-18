package httpapi

import (
	"net/http"
	"testing"
)

// KIN-533: POST /api/tasks/{id}/pause and /resume.
func TestPauseAndResumeAPI(t *testing.T) {
	t.Parallel()
	srv, svc := newServer(t)
	var d DetailView
	if c := call(t, srv, "owner", "POST", "/api/tasks", `{"projectId":"p1","title":"Pause me"}`, &d); c != http.StatusCreated {
		t.Fatalf("create %d", c)
	}
	id := d.Task.ID
	if c := call(t, srv, "owner", "POST", "/api/tasks/"+id+"/pause", "", nil); c != http.StatusConflict {
		t.Fatalf("a CREATED task is not pausable: %d", c)
	}
	if c := call(t, srv, "owner", "POST", "/api/tasks/"+id+"/mock-run", `{"scenario":"success"}`, &d); c != http.StatusAccepted {
		t.Fatalf("mock run %d", c)
	}
	if c := call(t, srv, "stranger", "POST", "/api/tasks/"+id+"/pause", "", nil); c != http.StatusNotFound {
		t.Fatalf("non-member pause %d", c)
	}
	if c := call(t, srv, "member", "POST", "/api/tasks/"+id+"/pause", "", nil); c != http.StatusForbidden {
		t.Fatalf("member pause %d", c)
	}
	for range 2 { // idempotent
		if c := call(t, srv, "owner", "POST", "/api/tasks/"+id+"/pause", "", &d); c != http.StatusOK || !d.Task.Paused || d.Task.State != "READY" {
			t.Fatalf("pause %d %+v", c, d.Task)
		}
	}
	if err := svc.Schedule(t.Context()); err != nil {
		t.Fatal(err)
	}
	if c := call(t, srv, "owner", "GET", "/api/tasks/"+id, "", &d); c != http.StatusOK || d.Task.State != "READY" || !d.Task.Paused {
		t.Fatalf("a paused task is not started: %d %+v", c, d.Task)
	}
	if c := call(t, srv, "stranger", "POST", "/api/tasks/"+id+"/resume", "", nil); c != http.StatusNotFound {
		t.Fatalf("non-member resume %d", c)
	}
	d = DetailView{}
	if c := call(t, srv, "owner", "POST", "/api/tasks/"+id+"/resume", "", &d); c != http.StatusOK || d.Task.Paused {
		t.Fatalf("resume %d %+v", c, d.Task)
	}
	if c := call(t, srv, "owner", "POST", "/api/tasks/"+id+"/resume", "", nil); c != http.StatusConflict {
		t.Fatalf("resume of a task that is not paused %d", c)
	}
}

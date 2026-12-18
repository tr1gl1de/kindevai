package httpapi

import (
	"net/http"
	"testing"
)

// KIN-538: POST /api/tasks/{id}/raise, /pin and /unpin.
func TestRaisePinUnpinAPI(t *testing.T) {
	t.Parallel()
	srv, _ := newServer(t)
	var d DetailView
	if c := call(t, srv, "owner", "POST", "/api/tasks", `{"projectId":"p1","title":"Queue me"}`, &d); c != http.StatusCreated {
		t.Fatalf("create %d", c)
	}
	id := d.Task.ID
	for _, a := range []string{"raise", "pin"} {
		if c := call(t, srv, "owner", "POST", "/api/tasks/"+id+"/"+a, "", nil); c != http.StatusConflict {
			t.Fatalf("%s of a CREATED task: %d", a, c)
		}
	}
	if c := call(t, srv, "owner", "POST", "/api/tasks/"+id+"/mock-run", `{"scenario":"success"}`, &d); c != http.StatusAccepted {
		t.Fatalf("mock run %d", c)
	}
	for _, a := range []string{"raise", "pin", "unpin"} {
		if c := call(t, srv, "member", "POST", "/api/tasks/"+id+"/"+a, "", nil); c != http.StatusForbidden {
			t.Fatalf("member %s: %d", a, c)
		}
		if c := call(t, srv, "stranger", "POST", "/api/tasks/"+id+"/"+a, "", nil); c != http.StatusNotFound {
			t.Fatalf("stranger %s: %d", a, c)
		}
	}
	if c := call(t, srv, "owner", "POST", "/api/tasks/"+id+"/raise", "", &d); c != http.StatusOK {
		t.Fatalf("raise %d", c)
	}
	for range 2 {
		if c := call(t, srv, "owner", "POST", "/api/tasks/"+id+"/pin", "", &d); c != http.StatusOK || !d.Task.Pinned {
			t.Fatalf("pin %d %+v", c, d.Task)
		}
	}
	d = DetailView{}
	if c := call(t, srv, "owner", "POST", "/api/tasks/"+id+"/unpin", "", &d); c != http.StatusOK || d.Task.Pinned {
		t.Fatalf("unpin %d %+v", c, d.Task)
	}
}

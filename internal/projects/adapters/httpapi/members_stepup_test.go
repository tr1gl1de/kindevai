package httpapi

import (
	"net/http"
	"testing"
)

// KIN-441 AC: adding, changing and removing a project member needs a fresh step-up for this very member. Without
// one the Owner gets 403 step_up_required with the scope and the membership stays as it was; a refused change (an
// unknown user, a caller who may not manage members) comes without a prompt.
func TestMemberChangesNeedStepUp(t *testing.T) {
	t.Parallel()
	var refuse bool
	h, d := stackStepUp(t, nil, func(scope func(*http.Request) string, next http.Handler) http.Handler {
		return confirmMemberRole(nil)(scope, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if refuse {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"step_up_required","scope":"` + scope(r) + `"}`))
				return
			}
			next.ServeHTTP(w, r)
		}))
	})
	_, web, _ := do(t, h, "owner", "POST", "/api/projects", `{"name":"Web","slug":"web"}`)
	id := web["id"].(string)
	members := func() int {
		var n int
		if err := d.QueryRowContext(t.Context(), "SELECT count(*) FROM project_memberships WHERE project_id = ?", id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	refused := func(method, path, body, scope string) {
		t.Helper()
		code, b, _ := do(t, h, "owner", method, path, body)
		if code != http.StatusForbidden || b["error"] != "step_up_required" || b["scope"] != scope {
			t.Fatalf("%s %s without step-up = %d %v", method, path, code, b)
		}
	}

	refuse = true
	path := "/api/projects/" + id + "/members/alice"
	refused("PUT", path, `{"role":"member"}`, MemberRoleScope(id, "alice"))
	if n := members(); n != 0 {
		t.Fatalf("members after a refused add = %d", n)
	}
	if code, b, _ := do(t, h, "owner", "PUT", "/api/projects/"+id+"/members/ghost", `{"role":"member"}`); code != http.StatusNotFound {
		t.Fatalf("unknown user = %d %v", code, b)
	}
	if code, b, _ := do(t, h, "bob", "PUT", path, `{"role":"member"}`); code != http.StatusNotFound || b["error"] == "step_up_required" {
		t.Fatalf("outsider = %d %v", code, b)
	}
	refuse = false
	if code, b, _ := do(t, h, "owner", "PUT", path, `{"role":"member"}`); code != http.StatusOK {
		t.Fatalf("add with step-up = %d %v", code, b)
	}

	refuse = true
	refused("PUT", path, `{"role":"project_admin"}`, MemberRoleScope(id, "alice"))
	refused("DELETE", path, "", MemberRoleScope(id, "alice"))
	if n := members(); n != 1 {
		t.Fatalf("members after refused changes = %d", n)
	}
	refuse = false
	if code, b, _ := do(t, h, "owner", "DELETE", path, ""); code != http.StatusNoContent {
		t.Fatalf("remove with step-up = %d %v", code, b)
	}
}

// KIN-441 AC: without a step-up service member changes are refused (fail closed).
func TestMemberChangesRefusedWithoutStepUpService(t *testing.T) {
	t.Parallel()
	h, _ := stackStepUp(t, nil, nil)
	_, web, _ := do(t, h, "owner", "POST", "/api/projects", `{"name":"Web","slug":"web"}`)
	for _, c := range []struct{ method, body string }{{"PUT", `{"role":"member"}`}, {"DELETE", ""}} {
		if code, b, _ := do(t, h, "owner", c.method, "/api/projects/"+web["id"].(string)+"/members/alice", c.body); code != http.StatusForbidden || b["error"] != "step_up_required" {
			t.Errorf("%s without a step-up service = %d %v", c.method, code, b)
		}
	}
}

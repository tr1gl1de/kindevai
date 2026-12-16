package httpapi

import (
	"net/http"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// KIN-384: members start agents in a new project; only the Owner changes that, and allowing it needs a fresh step-up for
// this very project.
func TestMemberStartsAPI(t *testing.T) {
	t.Parallel()
	granted, asked := "", 0
	h, d := stackStepUp(t, nil, confirmMemberRole(func(scope func(*http.Request) string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			asked++
			if scope(r) != granted {
				httpx.WriteError(w, http.StatusForbidden, "step_up_required", "confirm")
				return
			}
			next.ServeHTTP(w, r)
		})
	}))
	_, web, _ := do(t, h, "owner", "POST", "/api/projects", `{"name":"Web","slug":"web"}`)
	_, api, _ := do(t, h, "owner", "POST", "/api/projects", `{"name":"API","slug":"api"}`)
	webID, apiID := web["id"].(string), api["id"].(string)
	do(t, h, "owner", "PUT", "/api/projects/"+webID+"/members/alice", `{"role":"project_admin"}`)
	do(t, h, "owner", "PUT", "/api/projects/"+webID+"/members/bob", `{"role":"member"}`)
	path := "/api/projects/" + webID + "/member-starts"
	canStart := func(user string) any {
		_, p, _ := do(t, h, user, "GET", "/api/projects/"+webID, "")
		_, _, list := do(t, h, user, "GET", "/api/projects", "")
		for _, x := range list {
			if x := x.(map[string]any); x["id"] == webID && x["canStartAgent"] != p["canStartAgent"] {
				t.Errorf("%s: the list and the project disagree", user)
			}
		}
		return p["canStartAgent"]
	}
	if _, v, _ := do(t, h, "owner", "GET", path, ""); v["enabled"] != true || v["decided"] != true || v["setBy"] != "owner" {
		t.Fatalf("a new project: %v", v)
	}
	if canStart("bob") != true || canStart("alice") != true || canStart("owner") != true {
		t.Fatal("a new project's member may start agents")
	}
	for _, c := range []struct {
		user, method, path string
		code               int
	}{{"alice", "GET", path, 200}, {"alice", "PUT", path, 403}, {"bob", "GET", path, 403}, {"bob", "PUT", path, 403},
		{"", "GET", path, 401}, {"", "PUT", path, 401}, {"bob", "GET", "/api/projects/" + apiID + "/member-starts", 404},
		{"bob", "PUT", "/api/projects/" + apiID + "/member-starts", 404}, {"owner", "PUT", "/api/projects/gone/member-starts", 404}} {
		body := ""
		if c.method == "PUT" {
			body = `{"enabled":true}`
		}
		if code, v, _ := do(t, h, c.user, c.method, c.path, body); code != c.code {
			t.Errorf("%q %s %s: %d %v", c.user, c.method, c.path, code, v)
		}
	}
	if code, v, _ := do(t, h, "owner", "PUT", path, `{"enabled":false}`); code != 200 || v["enabled"] != false || asked != 0 {
		t.Fatalf("off: %d %v, asked %d", code, v, asked)
	}
	if canStart("bob") != false || canStart("alice") != true {
		t.Fatal("off stops members only")
	}
	for _, g := range []string{"", MemberStartsScope(apiID), MemberStartsNoticeScope([]string{webID})} {
		granted = g
		if code, _, _ := do(t, h, "owner", "PUT", path, `{"enabled":true}`); code != 403 {
			t.Fatalf("grant %q: %d", g, code)
		}
	}
	granted = MemberStartsScope(webID)
	if code, v, _ := do(t, h, "owner", "PUT", path, `{"enabled":true}`); code != 200 || v["enabled"] != true {
		t.Fatalf("on: %d %v", code, v)
	}

	// An existing project from before the setting.
	if _, err := d.ExecContext(t.Context(), "DELETE FROM project_member_starts"); err != nil {
		t.Fatal(err)
	}
	const notice = "/api/member-starts/notice"
	_, n, _ := do(t, h, "owner", "GET", notice, "")
	if ps := n["projects"].([]any); len(ps) != 1 || ps[0].(map[string]any)["id"] != webID { // API has no members
		t.Fatalf("notice %v", n)
	}
	if canStart("bob") != false {
		t.Fatal("an update widened a member's rights")
	}
	if _, n, _ := do(t, h, "alice", "GET", notice, ""); len(n["projects"].([]any)) != 0 {
		t.Fatalf("an admin's notice %v", n)
	}
	answer := func(user, allow string) int {
		code, _, _ := do(t, h, user, "POST", notice, `{"projects":["`+webID+`"],"allow":`+allow+`}`)
		return code
	}
	if c := answer("bob", "true"); c != 403 {
		t.Fatalf("a member answers: %d", c)
	}
	if c := answer("owner", "true"); c != 403 {
		t.Fatalf("without a step-up: %d", c)
	}
	granted = MemberStartsNoticeScope([]string{webID, apiID}) // confirmed for another list
	if c := answer("owner", "true"); c != 403 {
		t.Fatalf("another list's step-up: %d", c)
	}
	granted = MemberStartsNoticeScope([]string{webID})
	if c := answer("owner", "true"); c != 200 || canStart("bob") != true {
		t.Fatalf("allow: %d", c)
	}
	if _, n, _ := do(t, h, "owner", "GET", notice, ""); len(n["projects"].([]any)) != 0 {
		t.Fatalf("after the answer %v", n)
	}
	do(t, h, "owner", "PUT", path, `{"enabled":false}`)
	if answer("owner", "true"); canStart("bob") != false {
		t.Fatal("a late answer to the notice overrode a decision")
	}
}

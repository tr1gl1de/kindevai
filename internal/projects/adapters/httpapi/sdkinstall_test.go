package httpapi

import (
	"testing"
)

// The project's "runners install a missing SDK" setting: on by default, read and changed by the Owner only.
func TestSDKInstallAPI(t *testing.T) {
	t.Parallel()
	h, d := stackWith(t, nil)
	_, web, _ := do(t, h, "owner", "POST", "/api/projects", `{"name":"Web","slug":"web"}`)
	_, api, _ := do(t, h, "owner", "POST", "/api/projects", `{"name":"API","slug":"api"}`)
	webID, apiID := web["id"].(string), api["id"].(string)
	do(t, h, "owner", "PUT", "/api/projects/"+webID+"/members/alice", `{"role":"project_admin"}`)
	do(t, h, "owner", "PUT", "/api/projects/"+webID+"/members/bob", `{"role":"member"}`)
	path := "/api/projects/" + webID + "/sdk-install"
	if code, v, _ := do(t, h, "owner", "GET", path, ""); code != 200 || v["enabled"] != true || v["decided"] != false || v["setAt"] != nil {
		t.Fatalf("default: %d %v", code, v)
	}
	for _, c := range []struct {
		user, method, path string
		code               int
	}{{"alice", "GET", path, 403}, {"alice", "PUT", path, 403}, {"bob", "GET", path, 403}, {"bob", "PUT", path, 403},
		{"", "GET", path, 401}, {"", "PUT", path, 401}, {"bob", "GET", "/api/projects/" + apiID + "/sdk-install", 404},
		{"bob", "PUT", "/api/projects/" + apiID + "/sdk-install", 404}, {"owner", "PUT", "/api/projects/gone/sdk-install", 404},
		{"owner", "GET", "/api/projects/gone/sdk-install", 404}} {
		body := ""
		if c.method == "PUT" {
			body = `{"enabled":false}`
		}
		if code, v, _ := do(t, h, c.user, c.method, c.path, body); code != c.code {
			t.Errorf("%q %s %s: %d %v", c.user, c.method, c.path, code, v)
		}
	}
	if code, v, _ := do(t, h, "owner", "GET", path, ""); code != 200 || v["enabled"] != true {
		t.Fatalf("a refused change turned it off: %d %v", code, v)
	}
	if code, v, _ := do(t, h, "owner", "PUT", path, `{}`); code != 422 {
		t.Fatalf("a body without enabled: %d %v", code, v)
	}
	if code, v, _ := do(t, h, "owner", "PUT", path, `{"enabled":false}`); code != 200 || v["enabled"] != false || v["decided"] != true ||
		v["setBy"] != "owner" || v["setAt"] == nil {
		t.Fatalf("off: %d %v", code, v)
	}
	if _, v, _ := do(t, h, "owner", "GET", "/api/projects/"+apiID+"/sdk-install", ""); v["enabled"] != true {
		t.Fatalf("another project: %v", v)
	}
	if code, v, _ := do(t, h, "owner", "PUT", path, `{"enabled":true}`); code != 200 || v["enabled"] != true {
		t.Fatalf("on: %d %v", code, v)
	}
	var n int
	if err := d.QueryRowContext(t.Context(), `SELECT count(*) FROM audit_events WHERE kind IN ('project.sdk_install_off',
		'project.sdk_install_on') AND project_id = ?`, webID).Scan(&n); err != nil || n != 2 {
		t.Fatalf("audited %d changes, %v", n, err)
	}
}

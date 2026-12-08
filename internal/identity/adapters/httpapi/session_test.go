package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// KIN-203: the sign-in page's session probe answers a signed-out visitor with 200 {authenticated:false}, so the
// browser logs no failed request; GET /api/auth/me keeps answering 401 for API clients.
func TestSessionProbe(t *testing.T) {
	t.Parallel()
	env := authStackEnv(t, 100)
	probe := func(cookie string) (int, map[string]any) {
		rec := doCall(t, env.h, call{method: "GET", target: "/api/auth/session", cookie: cookie})
		var v map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		if cc := rec.Header().Get("Cache-Control"); rec.Code == 200 && cc != "no-store" {
			t.Errorf("Cache-Control = %q, want no-store", cc)
		}
		return rec.Code, v
	}

	if code, v := probe(""); code != 200 || v["authenticated"] != false || v["user"] != nil {
		t.Fatalf("signed out: %d %v", code, v)
	}
	if code, v := probe("not-a-session"); code != 200 || v["authenticated"] != false || v["user"] != nil {
		t.Fatalf("unknown cookie: %d %v", code, v)
	}
	if rec := doCall(t, env.h, call{method: "GET", target: "/api/auth/me"}); rec.Code != 401 {
		t.Fatalf("me signed out = %d, want 401 (unchanged contract)", rec.Code)
	}

	c := sessionCookie(t, doCall(t, env.h, call{method: "POST", target: "/api/auth/login", body: goodLogin}))
	code, v := probe(c.Value)
	user, _ := v["user"].(map[string]any)
	if code != 200 || v["authenticated"] != true || user["login"] != "owner" || user["role"] != "owner" || user["id"] != "u1" {
		t.Fatalf("signed in: %d %v", code, v)
	}

	doCall(t, env.h, call{method: "POST", target: "/api/auth/logout", cookie: c.Value})
	if code, v := probe(c.Value); code != 200 || v["authenticated"] != false {
		t.Fatalf("after logout: %d %v", code, v)
	}
}

func TestSessionProbeIsReadOnly(t *testing.T) {
	t.Parallel()
	h := authStack(t, 100)
	if rec := doCall(t, h, call{method: "POST", target: "/api/auth/session"}); rec.Code != 405 {
		t.Fatalf("POST = %d, want 405", rec.Code)
	}
}

// A database failure while resolving the cookie is not "signed out": the probe fails instead of sending a signed-in
// user to the sign-in page.
func TestSessionProbeFailsOnDatabaseError(t *testing.T) {
	t.Parallel()
	env := authStackEnv(t, 100)
	c := sessionCookie(t, doCall(t, env.h, call{method: "POST", target: "/api/auth/login", body: goodLogin}))
	_ = env.db.Close()
	rec := doCall(t, env.h, call{method: "GET", target: "/api/auth/session", cookie: c.Value})
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "authenticated") {
		t.Fatalf("probe with broken DB = %d %s", rec.Code, rec.Body)
	}
	// Without a cookie nothing is looked up: still a plain signed-out answer.
	if rec := doCall(t, env.h, call{method: "GET", target: "/api/auth/session"}); rec.Code != 200 {
		t.Fatalf("probe without cookie and broken DB = %d", rec.Code)
	}
}

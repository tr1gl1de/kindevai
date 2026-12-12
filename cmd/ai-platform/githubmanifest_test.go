package main

import (
	"net/http"
	"strings"
	"testing"
)

// AC (KIN-280): on the served Control Plane creating the GitHub App needs a step-up, the way out and back is bound to
// the Owner's session, and only the hand-over page's CSP names github.com.
func TestGitHubManifestIsWired(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, false)
	s.owner.hdr = map[string]string{"Origin": s.base}
	const path = "/api/integrations/github/manifest"
	view := s.owner.must(200, "GET", path, nil)
	if view.body["available"] != true || view.body["webhook"] != true {
		t.Fatalf("view = %s", view.raw)
	}
	body := map[string]any{"organization": "", "administration": true, "webhook": true}
	if r := s.owner.must(403, "POST", path, body); r.body["error"] != "step_up_required" || r.body["scope"] != "github_app:connect" {
		t.Fatalf("start without a step-up = %s", r.raw)
	}
	s.owner.must(200, "POST", "/api/auth/step-up", map[string]string{"method": "password", "scope": "github_app:connect", "password": secOwnerPass})
	page, _ := s.owner.must(201, "POST", path, body).body["path"].(string)

	get := func(c *secClient, path string) *http.Response {
		t.Helper()
		hc := *c.c
		hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		req, _ := http.NewRequestWithContext(t.Context(), "GET", s.base+path, nil)
		resp, err := hc.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp
	}
	if r := get(s.owner, page); r.StatusCode != 200 || !strings.Contains(r.Header.Get("Content-Security-Policy"), "form-action https://github.com;") {
		t.Fatalf("hand-over page = %d %s", r.StatusCode, r.Header.Get("Content-Security-Policy"))
	}
	if r := get(s.owner, "/integrations/github/callback?code=x&state=y"); r.StatusCode != 200 ||
		strings.Contains(r.Header.Get("Content-Security-Policy"), "github.com") {
		t.Fatalf("the dashboard's CSP must stay = %d %s", r.StatusCode, r.Header.Get("Content-Security-Policy"))
	}
	// A second browser of the same Owner neither leaves nor returns with this flow.
	other := s.client(t)
	other.must(200, "POST", "/api/auth/login", map[string]string{"login": "owner", "password": secOwnerPass})
	if r := get(other, page); r.StatusCode != http.StatusSeeOther {
		t.Fatalf("other session's page = %d", r.StatusCode)
	}
	if r := other.must(409, "POST", path+"/return", map[string]string{"code": "abc", "state": "forged"}); r.body["error"] != "manifest_state" {
		t.Fatalf("other session's return = %s", r.raw)
	}
	if r := get(s.client(t), page); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous page = %d", r.StatusCode)
	}
}

// AC (KIN-280): GitHub Enterprise Server leads to the manual way.
func TestGitHubManifestLeavesEnterpriseToTheManualWay(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, false, "--github-api-url", "https://ghes.example.com/api/v3")
	if v := s.owner.must(200, "GET", "/api/integrations/github/manifest", nil); v.body["available"] != false || v.body["reason"] != "enterprise" {
		t.Fatalf("view = %s", v.raw)
	}
}

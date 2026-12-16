package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

// KIN-441 AC: creating and revoking enrolment tokens and revoking a runner need a fresh step-up. Without a grant the
// Owner gets 403 step_up_required with the action's scope and nothing changes; with one the action goes through. A
// member is refused by the use case itself, before any step-up.
func TestTokensAndRunnerRevokeNeedStepUp(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	refused := func(what, method, path, scope string) {
		t.Helper()
		w := e.do(t, "owner", method, path, nil)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "step_up_required") ||
			!strings.Contains(w.Body.String(), `"scope":"`+scope+`"`) {
			t.Fatalf("%s without step-up = %d %s", what, w.Code, w.Body)
		}
		if w := e.do(t, "bob", method, path, nil); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "step_up") {
			t.Fatalf("%s by a member = %d %s", what, w.Code, w.Body)
		}
	}
	countTokens := func() int {
		var n int
		if err := e.db.QueryRowContext(t.Context(), "SELECT count(*) FROM runner_enrollment_tokens").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	refused("create token", "POST", "/api/runners/enrollment-tokens", EnrollmentTokenScope)
	if n := countTokens(); n != 0 {
		t.Fatalf("%d tokens created without a step-up", n)
	}
	e.stepUps.Add(1)
	if w := e.do(t, "owner", "POST", "/api/runners/enrollment-tokens", nil); w.Code != http.StatusCreated {
		t.Fatalf("create token with step-up = %d %s", w.Code, w.Body)
	}
	id := decode[[]TokenView](t, e.do(t, "owner", "GET", "/api/runners/enrollment-tokens", nil))[0].ID

	revokeToken := "/api/runners/enrollment-tokens/" + id + "/revoke"
	refused("revoke token", "POST", revokeToken, EnrollmentTokenRevokeScope(id))
	if s := decode[[]TokenView](t, e.do(t, "owner", "GET", "/api/runners/enrollment-tokens", nil))[0].State; s != "pending" {
		t.Fatalf("token state after a refused revoke = %s", s)
	}
	e.stepUps.Add(1)
	if w := e.do(t, "owner", "POST", revokeToken, nil); w.Code != http.StatusNoContent {
		t.Fatalf("revoke token with step-up = %d %s", w.Code, w.Body)
	}

	runner := e.approvedRunner(t)
	revoke := "/api/runners/" + runner + "/revoke"
	refused("revoke runner", "POST", revoke, RevokeScope(runner))
	if v := decode[RunnerView](t, e.do(t, "owner", "GET", "/api/runners/"+runner, nil)); v.Status == "revoked" {
		t.Fatal("runner revoked without a step-up")
	}
	e.stepUps.Add(1)
	if w := e.do(t, "owner", "POST", revoke, nil); w.Code != http.StatusOK || decode[RunnerView](t, w).Status != "revoked" {
		t.Fatalf("revoke runner with step-up = %d %s", w.Code, w.Body)
	}
}

// KIN-441 AC: without a step-up service the guarded runner actions are refused (fail closed), never open.
func TestTokensAndRunnerRevokeRefusedWithoutStepUpService(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	runner := e.approvedRunner(t)
	e.token(t)
	var tok string
	for _, v := range decode[[]TokenView](t, e.do(t, "owner", "GET", "/api/runners/enrollment-tokens", nil)) {
		if v.State == "pending" {
			tok = v.ID
		}
	}
	e.handler.StepUp = nil
	for _, path := range []string{"/api/runners/enrollment-tokens", "/api/runners/enrollment-tokens/" + tok + "/revoke", "/api/runners/" + runner + "/revoke"} {
		if w := e.do(t, "owner", "POST", path, nil); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "step_up_required") {
			t.Errorf("%s without a step-up service = %d %s", path, w.Code, w.Body)
		}
	}
}

// KIN-441 review: a refused action (unknown runner or token, a revoked runner, an unknown project) is answered before
// the step-up and keeps the grant; approving a runner and changing its projects need a step-up too.
func TestRefusedRunnerActionsKeepTheGrant(t *testing.T) {
	t.Parallel()
	e := newEnv(t, 100)
	e.stepUps.Add(1) // one grant, kept through every refusal below
	for _, c := range []struct {
		method, path string
		body         any
		code         int
	}{
		{"POST", "/api/runners/nope/revoke", nil, http.StatusNotFound},
		{"POST", "/api/runners/enrollment-tokens/nope/revoke", nil, http.StatusNotFound},
		{"POST", "/api/runners/nope/approve", ProjectsRequest{ProjectIDs: []string{"p1"}}, http.StatusNotFound},
		{"PUT", "/api/runners/nope/projects", ProjectsRequest{ProjectIDs: []string{"p1"}}, http.StatusNotFound},
	} {
		if w := e.do(t, "owner", c.method, c.path, c.body); w.Code != c.code {
			t.Fatalf("%s %s = %d %s, want %d", c.method, c.path, w.Code, w.Body, c.code)
		}
	}
	if n := e.stepUps.Load(); n != 1 {
		t.Fatalf("grants left = %d, want 1 (a refusal used one up)", n)
	}
	e.stepUps.Add(-1)
	w := e.do(t, "", "POST", "/api/runners/enroll", enrollBody(e.token(t), newKey(t)))
	id := decode[EnrollResult](t, w).RunnerID

	approve := "/api/runners/" + id + "/approve"
	e.stepUps.Add(1)
	if w := e.do(t, "owner", "POST", approve, ProjectsRequest{ProjectIDs: []string{"nope"}}); w.Code != http.StatusUnprocessableEntity || e.stepUps.Load() != 1 {
		t.Fatalf("approve for an unknown project = %d %s, grants %d", w.Code, w.Body, e.stepUps.Load())
	}
	e.stepUps.Add(-1)
	if w := e.do(t, "owner", "POST", approve, ProjectsRequest{ProjectIDs: []string{"p1"}}); w.Code != http.StatusForbidden ||
		!strings.Contains(w.Body.String(), `"scope":"`+ApproveScope(id)+`"`) {
		t.Fatalf("approve without step-up = %d %s", w.Code, w.Body)
	}
	if v := decode[RunnerView](t, e.do(t, "owner", "GET", "/api/runners/"+id, nil)); v.Status != "pending" {
		t.Fatalf("runner %s after a refused approve", v.Status)
	}
	e.stepUps.Add(1)
	if w := e.do(t, "owner", "POST", approve, ProjectsRequest{ProjectIDs: []string{"p1"}}); w.Code != http.StatusOK {
		t.Fatalf("approve with step-up = %d %s", w.Code, w.Body)
	}
	projects := "/api/runners/" + id + "/projects"
	if w := e.do(t, "owner", "PUT", projects, ProjectsRequest{ProjectIDs: []string{"p1"}}); w.Code != http.StatusForbidden ||
		!strings.Contains(w.Body.String(), `"scope":"`+ProjectsScope(id)+`"`) {
		t.Fatalf("projects without step-up = %d %s", w.Code, w.Body)
	}
	e.stepUps.Add(1)
	if w := e.do(t, "owner", "PUT", projects, ProjectsRequest{ProjectIDs: []string{"p1"}}); w.Code != http.StatusOK {
		t.Fatalf("projects with step-up = %d %s", w.Code, w.Body)
	}
	// Revoked once, revoking again is refused before the step-up.
	e.stepUps.Add(1)
	if w := e.do(t, "owner", "POST", "/api/runners/"+id+"/revoke", nil); w.Code != http.StatusOK {
		t.Fatalf("revoke = %d %s", w.Code, w.Body)
	}
	e.stepUps.Add(1)
	if w := e.do(t, "owner", "POST", "/api/runners/"+id+"/revoke", nil); w.Code == http.StatusOK || e.stepUps.Load() != 1 {
		t.Fatalf("second revoke = %d %s, grants %d", w.Code, w.Body, e.stepUps.Load())
	}
}

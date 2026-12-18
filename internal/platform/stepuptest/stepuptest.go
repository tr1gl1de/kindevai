// Package stepuptest lets a handler test prove, and declare, which guarded route it covers (KIN-462). A test sends
// the request without a grant and passes the answer to Covers, which is itself the assertion: it fails the test
// unless the answer is 403 step_up_required naming exactly the expected scope. The step-up bypass matrix
// (cmd/ai-platform/stepup_matrix_e2e_test.go) reads the calls from the test sources, because tests of different
// packages run in different binaries and cannot share memory or an ordering. For the matrix the route must be a
// string literal and the scope a literal ("passkey:revoke") or a concatenation that starts with a literal action
// ("approval:" + stepupscope.Target(id, hash)); the matrix accepts only calls that are statements of the test
// function (or of a t.Run body) and not in functions that skip.
package stepuptest

import (
	"encoding/json"
	"strings"
	"testing"

	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// ErrStepUpRequired is the error code of a refused step-up.
const ErrStepUpRequired = "step_up_required"

// Covers asserts that the answer (HTTP status code and JSON body) of route ("METHOD /pattern", as in the route
// table), sent without a grant, is 403 step_up_required with scope exactly wantScope, a registered scope with a
// non-empty target, and thereby records that the calling test proves the route. Call it right after the request.
func Covers(t testing.TB, route, wantScope string, code int, body []byte) {
	t.Helper()
	CoversError(t, route, wantScope, ErrStepUpRequired, code, body)
}

// CoversError is Covers for a route that refuses with another error code that still names the step-up scope (the
// passkey registration answers "reauth_required" with the scope to confirm).
func CoversError(t testing.TB, route, wantScope, wantError string, code int, body []byte) {
	t.Helper()
	if m, p, ok := strings.Cut(route, " "); !ok || m == "" || !strings.HasPrefix(p, "/") {
		t.Fatalf("stepuptest: route %q is not \"METHOD /pattern\"", route)
	}
	sc, err := identity.NewStepUpScope(wantScope)
	if err != nil || sc.Target() == "" {
		t.Fatalf("stepuptest: scope %q for %s is not a registered step-up scope with a target: %v", wantScope, route, err)
	}
	var got struct {
		Error string `json:"error"`
		Scope string `json:"scope"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatalf("%s: answer %d %q is not JSON: %v", route, code, body, err)
	}
	if code != 403 || got.Error != wantError || got.Scope != wantScope {
		t.Fatalf("%s without a grant = %d %s, want 403 %s with scope %q", route, code, body, wantError, wantScope)
	}
}

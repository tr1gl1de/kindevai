// Package stepuptest lets a handler test declare which guarded route it proves (KIN-462). A test that asserts "403
// step_up_required" for a route calls Covers right after that assertion; the step-up bypass matrix
// (cmd/ai-platform/stepup_matrix_e2e_test.go) reads those calls from the test sources, because tests of different
// packages run in different binaries and cannot share memory or an ordering. Only the call site matters to the
// matrix, so the arguments must be literals: Covers validates them at run time (the scope must be a well-formed
// scope of a registered action), and the matrix checks them statically against the routes it classifies.
package stepuptest

import (
	"strings"
	"testing"

	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// Covers records that the calling test has just proved that route ("METHOD /pattern", as in the route table) answers
// 403 step_up_required without a grant, for the step-up scope given. Pass a literal with a representative target
// ("approval:t1"): the matrix compares the action ("approval") only, since the target depends on the request.
// Call it after the assertion, never before, so a test that fails earlier records nothing.
func Covers(t testing.TB, route, scope string) {
	t.Helper()
	if m, p, ok := strings.Cut(route, " "); !ok || m == "" || !strings.HasPrefix(p, "/") {
		t.Fatalf("stepuptest.Covers: route %q is not \"METHOD /pattern\"", route)
	}
	if _, err := identity.NewStepUpScope(scope); err != nil {
		t.Fatalf("stepuptest.Covers: scope %q for %s is not a registered step-up scope: %v", scope, route, err)
	}
}

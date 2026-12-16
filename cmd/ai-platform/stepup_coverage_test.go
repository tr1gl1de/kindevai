package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"testing"
)

// KIN-462 AC: the matrix reads stepuptest.Covers calls from test sources, and counts only calls that really ran when
// the test passed: statements of the test function or of a t.Run body, in a test that does not skip, with a literal
// route and an "action:"-led scope. Anything else is reported (once per call), never recorded.
func TestCoversCallsAreReadFromSource(t *testing.T) {
	t.Parallel()
	const src = `package x
func TestOK(t *testing.T) {
	stepuptest.Covers(t, "POST /a", "approval:id", c, b)
	t.Run("sub", func(t *testing.T) { stepuptest.Covers(t, "POST /a", "approval_critical:"+id, c, b) })
	stepuptest.CoversError(t, "POST /c", "passkey:register", "reauth_required", c, b)
	other.Covers(t, "POST /b", "x:y", c, b)
}
func TestUnderIf(t *testing.T) {
	if x {
		stepuptest.Covers(t, "POST /a", "approval:id", c, b)
	}
}
func TestInClosure(t *testing.T) {
	f := func() { stepuptest.Covers(t, "POST /a", "approval:id", c, b) }
	f()
}
func TestSkips(t *testing.T) {
	t.Skip("x")
	stepuptest.Covers(t, "POST /a", "approval:id", c, b)
}
func TestComputed(t *testing.T) {
	stepuptest.Covers(t, route, "approval:id", c, b)
	stepuptest.Covers(t, "POST /a", scope, c, b)
	stepuptest.Covers(t, "POST /a", "approval", c, b)
	stepuptest.Covers(t, "POST /a", "approval:id")
}
func helper(t *testing.T) { stepuptest.Covers(t, "POST /a", "approval:id", c, b) }
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x_test.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		fn       string
		recorded []string // route:action
		errs     int
	}{
		{"TestOK", []string{"POST /a:approval", "POST /a:approval_critical", "POST /c:passkey"}, 0},
		{"TestUnderIf", []string{}, 1},
		{"TestInClosure", []string{}, 1},
		{"TestSkips", []string{}, 1},
		{"TestComputed", []string{}, 4},
		{"helper", []string{}, 1},
	} {
		var fn *ast.FuncDecl
		for _, d := range f.Decls {
			if d, ok := d.(*ast.FuncDecl); ok && d.Name.Name == tc.fn {
				fn = d
			}
		}
		var errs []string
		got := coversIn(func(format string, args ...any) { errs = append(errs, fmt.Sprintf(format, args...)) }, fset, fn)
		rec := []string{}
		for _, c := range got {
			rec = append(rec, c.route+":"+c.action)
		}
		if !slices.Equal(rec, tc.recorded) || len(errs) != tc.errs {
			t.Errorf("%s records %v with errors %v, want %v and %d errors", tc.fn, rec, errs, tc.recorded, tc.errs)
		}
	}
}

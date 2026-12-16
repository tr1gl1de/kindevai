package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// KIN-462 AC: the matrix reads stepuptest.Covers calls from test sources; a call with a computed route or scope, or
// none at all, is not recorded (the first is an error, so a hatch entry cannot be satisfied by an unreadable call).
func TestCoversCallsAreReadFromSource(t *testing.T) {
	t.Parallel()
	const src = `package x
func TestA(t *testing.T) {
	stepuptest.Covers(t, "POST /a", "approval:id")
	t.Run("sub", func(t *testing.T) { stepuptest.Covers(t, "POST /a", "approval_critical:id") })
	other.Covers(t, "POST /b", "x:y")
}
func TestB(t *testing.T) {}
`
	f, err := parser.ParseFile(token.NewFileSet(), "x_test.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	fns := map[string]*ast.FuncDecl{}
	for _, d := range f.Decls {
		fns[d.(*ast.FuncDecl).Name.Name] = d.(*ast.FuncDecl)
	}
	got := coversCalls(t, fns["TestA"])
	if len(got) != 1 || len(got["POST /a"]) != 2 || got["POST /a"][0] != "approval" || got["POST /a"][1] != "approval_critical" {
		t.Fatalf("TestA records %v", got)
	}
	if got := coversCalls(t, fns["TestB"]); len(got) != 0 {
		t.Fatalf("TestB records %v", got)
	}
}

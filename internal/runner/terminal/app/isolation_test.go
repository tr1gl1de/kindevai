package app

import (
	"os/exec"
	"strings"
	"testing"
)

const module = "github.com/tr1gl1de/kindevai/"

// deps lists the non-test transitive imports of the packages matching pattern.
func deps(t *testing.T, pattern string) []string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", "-f", "{{.ImportPath}}", pattern).Output()
	if err != nil {
		t.Fatalf("go list %s: %v", pattern, err)
	}
	return strings.Fields(string(out))
}

// AC: isolation from agents — the terminal imports nothing of the executor/agent, egress or workspace contexts, and
// none of them (nor anything they import) can reach the terminal: the only way in is its WSS link handler.
func TestTerminalIsIsolatedFromAgentPaths(t *testing.T) {
	t.Parallel()
	forbidden := []string{"internal/runner/session", "internal/runner/egress", "internal/runner/workspace"}
	for _, d := range deps(t, module+"internal/runner/terminal/...") {
		for _, f := range forbidden {
			if strings.HasPrefix(d, module+f) {
				t.Errorf("the terminal imports %s", d)
			}
		}
	}
	for _, f := range forbidden {
		for _, d := range deps(t, module+f+"/...") {
			if strings.HasPrefix(d, module+"internal/runner/terminal") {
				t.Errorf("%s reaches the terminal through %s", f, d)
			}
		}
	}
}

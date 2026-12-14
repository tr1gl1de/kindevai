package app

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/tr1gl1de/kindevai/"

// task-flow contexts: workflow (tasks, plans, plan chat, agents' attempts), approvals, routing (agent CLIs),
// integrations (YouTrack/GitHub/Telegram intake), the outbox and the runner channel's command stream.
var taskFlows = []string{"internal/workflow", "internal/approvals", "internal/routing", "internal/integrations",
	"internal/platform/messaging", "internal/alerts"}

func goList(t *testing.T, args ...string) []string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", append([]string{"list"}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list %v: %v", args, err)
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

// AC (never reachable from task flows): no workflow/outbox/agent/plan-chat package can reach the broker; only its
// own adapters and the Control Plane's wiring import it.
func TestOnlyTheHTTPAdapterAndWiringImportTheBroker(t *testing.T) {
	t.Parallel()
	self := module + "internal/runners/terminal/app"
	allowed := []string{module + "internal/runners/terminal/adapters/httpapi",
		module + "internal/runners/terminal/adapters/recording", module + "cmd/ai-platform"}
	for _, line := range goList(t, "-f", "{{.ImportPath}} {{join .Imports \" \"}}", module+"...") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] == self || !slices.Contains(f[1:], self) {
			continue
		}
		if !slices.Contains(allowed, f[0]) {
			t.Errorf("%s imports the terminal broker", f[0])
		}
	}
	for _, flow := range taskFlows {
		for _, d := range goList(t, "-deps", "-f", "{{.ImportPath}}", module+flow+"/...") {
			if strings.HasPrefix(d, module+"internal/runners/terminal") {
				t.Errorf("%s reaches the terminal through %s", flow, d)
			}
		}
	}
}

// AC: the only constructor of a session is the HTTP handler — app.OpenRequest (Broker.Open's argument) is built
// nowhere else in the Control Plane's code.
func TestOnlyTheHTTPHandlerOpensSessions(t *testing.T) {
	t.Parallel()
	root := strings.TrimSpace(goList(t, "-m", "-f", "{{.Dir}}")[0])
	var found []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "web" || d.Name() == "data" || strings.HasPrefix(d.Name(), ".")) && p != root {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "OpenRequest{") {
			rel, _ := filepath.Rel(root, p)
			found = append(found, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(found, []string{"internal/runners/terminal/adapters/httpapi/httpapi.go"}) {
		t.Fatalf("sessions are opened from %v", found)
	}
}

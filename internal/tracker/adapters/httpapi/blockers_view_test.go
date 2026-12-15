package httpapi

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/tracker/app"
)

// KIN-405: a no_runner blocker carries the missing tools and the runners that lack them; other blockers do not.
func TestBlockerViewCarriesTheMissingTools(t *testing.T) {
	t.Parallel()
	l := app.BlockerList{Blockers: []app.Blocker{
		{WorkBlocker: app.WorkBlocker{ID: "a", Kind: "no_runner", MissingTools: []string{"node"},
			LackingRunners: []app.BlockerRunner{{ID: "r1", Name: "box", Missing: []string{"node"}, OS: "linux", WSL: true}}}, Action: app.ActionInstallTool},
		{WorkBlocker: app.WorkBlocker{ID: "b", Kind: "failed"}, Action: app.ActionRetryTask},
	}}
	body, err := json.Marshal(blockersView(l))
	if err != nil {
		t.Fatal(err)
	}
	s := string(body)
	if !strings.Contains(s, `"action":"install_tool","where":{"href":""},"impact":0,"actionable":false,"mine":false,"missingTools":["node"],"lackingRunners":[{"id":"r1","name":"box","missing":["node"],"os":"linux","wsl":true}]}`) {
		t.Fatalf("view %s", s)
	}
	if strings.Count(s, "missingTools") != 1 {
		t.Fatalf("other blockers carry tools: %s", s)
	}
}

package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

// KIN-648: the panel's tools are an optional field of the assignment; without it the body is as before.
func TestAssignPanelToolsIsOptional(t *testing.T) {
	t.Parallel()
	b, err := json.Marshal(Assign{Step: "S1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "tools") {
		t.Fatalf("an assignment without tools names them: %s", b)
	}
}

// KIN-648 AC: a runner that does not advertise the capability gets no tools field.
func TestAssignForRunnerDropsToolsOfAnOlderRunner(t *testing.T) {
	t.Parallel()
	a := Assign{Step: "S1", Tools: &PanelTools{URL: "https://panel.example/mcp", Token: "t", Names: []string{"list_tasks"}}}
	for _, advertised := range [][]string{nil, {CommandAssign, CapabilityChat}} {
		if got := a.ForRunner(advertised); got.Tools != nil || got.Step != "S1" {
			t.Fatalf("advertised %v: %+v", advertised, got)
		}
	}
	if got := a.ForRunner([]string{CommandAssign, CapabilityTools}); got.Tools == nil {
		t.Fatal("a runner with the capability lost the tools")
	}
}

// KIN-654: an assignment with the panel's tools is not sendable to a runner that does not handle them.
func TestSendableRefusesToolsForAnOlderRunner(t *testing.T) {
	t.Parallel()
	a := Assign{Tools: &PanelTools{}}
	if a.Sendable([]string{CommandAssign, CapabilityChat}) || !a.Sendable([]string{CapabilityTools}) {
		t.Fatal("wrong")
	}
}

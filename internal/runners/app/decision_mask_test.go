package app

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-480: the Control Plane masks every string of the agent's decision request itself (decoded, so a secret written
// with JSON escapes is masked too) before the workflow sees it; an unreadable request reaches it as unreadable, never
// unmasked.
func TestMaskedReportMasksTheDecisionStringByString(t *testing.T) {
	t.Parallel()
	raw := `{"version":1,"kind":"confirm","question":"push with token=ghp_Ab1Cd2Ef3Gh4Ij5Kl6Mn7\u0020now?"}`
	got := maskedReport(&protocol.AgentReport{Decision: json.RawMessage(raw)})
	var d struct {
		Version  int
		Kind     string
		Question string
	}
	if err := json.Unmarshal(got.Decision, &d); err != nil || d.Version != 1 || d.Kind != "confirm" ||
		strings.Contains(d.Question, "ghp_Ab1") || !strings.HasPrefix(d.Question, "push with") {
		t.Fatalf("%s (%v)", got.Decision, err)
	}
	bad := maskedReport(&protocol.AgentReport{Decision: json.RawMessage(`{"question":"ghp_Ab1Cd2Ef3Gh4Ij5Kl6Mn7`)})
	if json.Valid(bad.Decision) && strings.Contains(string(bad.Decision), "ghp_") || len(bad.Decision) == 0 {
		t.Fatalf("unreadable: %s", bad.Decision)
	}
	if strings.Contains(string(bad.Decision), "ghp_") {
		t.Fatalf("unmasked: %s", bad.Decision)
	}
	if none := maskedReport(&protocol.AgentReport{}); none.Decision != nil {
		t.Fatalf("none: %s", none.Decision)
	}
}

package httpapi

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-231: a command the runner's agent does not implement is refused with 409 agent_update_required.
func TestAgentUpdateRequiredIsAConflict(t *testing.T) {
	t.Parallel()
	w := httptest.NewRecorder()
	(&Handler{}).fail(w, fmt.Errorf("queueing runner command: %w", &protocol.UnsupportedCommandError{RunnerID: "r1", Kind: "x.y"}))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `"agent_update_required"`) {
		t.Fatalf("fail = %d %s", w.Code, w.Body)
	}
}

func TestBulkReportsAgentUpdateRequired(t *testing.T) {
	t.Parallel()
	if got := bulkCode(&protocol.UnsupportedCommandError{RunnerID: "r1", Kind: "x.y"}); got != "agent_update_required" {
		t.Fatalf("bulkCode = %q", got)
	}
}

package redact_test

import (
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// KIN-644: an MCP token pasted into a chat or a task is masked like any other token.
func TestOutboundMasksMCPTokens(t *testing.T) {
	t.Parallel()
	value := "kmcp_" + strings.Repeat("aB3", 14) + "x"
	if got := redact.Outbound("my token is " + value + " ok"); strings.Contains(got, value) {
		t.Fatalf("not masked: %s", got)
	}
}

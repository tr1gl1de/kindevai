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

// KIN-654: a run's own token is masked like a person's.
func TestOutboundMasksRunTokens(t *testing.T) {
	t.Parallel()
	value := "kmcp_run_" + strings.Repeat("A2B3C4D5E6", 5)
	if got := redact.Outbound("token " + value + " end"); strings.Contains(got, value[9:]) {
		t.Fatal(got)
	}
}

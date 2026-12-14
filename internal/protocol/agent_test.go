package protocol

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestSupportsCommand(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		advertised []string
		kind       string
		want       bool
	}{
		// A runner that predates the list (KIN-231) implements exactly the legacy kinds.
		{"legacy runner, legacy kind", nil, CommandAssign, true},
		{"legacy runner, workloads kind", nil, CommandWorkloadsApply, true},
		{"legacy runner, new kind", nil, "agent.update", false},
		{"advertised", []string{CommandAssign, "agent.update"}, "agent.update", true},
		{"not advertised", []string{CommandAssign}, CommandMirrorsPrune, false},
	} {
		if got := SupportsCommand(tc.advertised, tc.kind); got != tc.want {
			t.Errorf("%s: SupportsCommand = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestLegacyCommandsAreTheKindsBeforeAdvertising(t *testing.T) {
	t.Parallel()
	want := []string{CommandAssign, CommandCancel, CommandConfigUpdate, CommandNetworkTest, CommandUsageRefresh,
		CommandMirrorsPrune, CommandWorkloadsApply, CommandWorkloadsAction}
	if !slices.Equal(slices.Sorted(slices.Values(LegacyCommands())), slices.Sorted(slices.Values(want))) {
		t.Fatalf("LegacyCommands = %v; this list must never grow: new kinds are advertised", LegacyCommands())
	}
}

func TestValidateCommands(t *testing.T) {
	t.Parallel()
	if err := ValidateCommands([]string{CommandAssign, CommandCancel}); err != nil {
		t.Fatalf("valid list: %v", err)
	}
	many := make([]string, MaxCommands+1)
	for i := range many {
		many[i] = "k.k" + strings.Repeat("a", i)
	}
	for name, in := range map[string][]string{
		"bad kind":  {"Not A Kind"},
		"duplicate": {CommandAssign, CommandAssign},
		"too many":  many,
	} {
		if err := ValidateCommands(in); err == nil {
			t.Errorf("%s: ValidateCommands accepted %v", name, in)
		}
	}
}

func TestUnsupportedCommandErrorIsAgentUpdateRequired(t *testing.T) {
	t.Parallel()
	err := error(&UnsupportedCommandError{RunnerID: "r1", Kind: "agent.update"})
	if !errors.Is(err, ErrAgentUpdateRequired) || !strings.Contains(err.Error(), "agent.update") {
		t.Fatalf("err = %v", err)
	}
}

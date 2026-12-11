package main

import (
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-231: the runner advertises the command kinds its handlers take; workloads.* only with --ci-workloads.
func TestAdvertisedCommands(t *testing.T) {
	t.Parallel()
	base := advertisedCommands(false)
	for _, k := range []string{protocol.CommandAssign, protocol.CommandCancel, protocol.CommandConfigUpdate,
		protocol.CommandNetworkTest, protocol.CommandUsageRefresh, protocol.CommandMirrorsPrune} {
		if !slices.Contains(base, k) {
			t.Errorf("%s not advertised", k)
		}
	}
	if slices.Contains(base, protocol.CommandWorkloadsApply) || slices.Contains(base, protocol.CommandWorkloadsAction) {
		t.Errorf("workloads advertised without --ci-workloads: %v", base)
	}
	ci := advertisedCommands(true)
	if !slices.Contains(ci, protocol.CommandWorkloadsApply) || !slices.Contains(ci, protocol.CommandWorkloadsAction) {
		t.Errorf("workloads not advertised with --ci-workloads: %v", ci)
	}
	if err := protocol.ValidateCommands(ci); err != nil {
		t.Fatal(err)
	}
}

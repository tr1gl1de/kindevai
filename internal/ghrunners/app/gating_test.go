package app

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-231 review finding: a node whose agent no longer implements workloads.apply (restarted without
// --ci-workloads, or an old agent) is skipped by the background reconcile instead of failing it for every node.
func TestApplyAllSkipsANodeThatNeedsAnAgentUpdate(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.deploy(t, 1, 1, "nodea")
	f.cmds.fail = &protocol.UnsupportedCommandError{RunnerID: "nodea", Kind: protocol.CommandWorkloadsApply}
	if err := f.svc.applyAll(t.Context(), map[string]bool{"nodea": true}); err != nil {
		t.Fatalf("applyAll = %v, want the node skipped", err)
	}
}

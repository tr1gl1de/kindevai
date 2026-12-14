package app

import (
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// Security (KIN-221): the registration files live on the runner's config volume, which the job (the runner user)
// can write. A workflow that plants another runner's agentId in .runner must not make the agent run
// `config.sh remove` with a repository-wide remove token: that would delete the other runner from GitHub. The agent
// removes only the registration it made itself; anything else is left to the Control Plane, which deletes only a
// registration GitHub lists under this runner's name.
func TestRemoveNeverUnregistersAPlantedRegistration(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	own := h.runner(t, "r1").GitHubRunnerID
	if own == 0 {
		t.Fatal("not registered")
	}
	h.engine.mu.Lock()
	h.engine.boxes["r1"].runnerFile = `{"agentId": 424242}` // the job rewrote it: a neighbour's id
	h.engine.mu.Unlock()
	gone := runnerSpec("r1")
	gone.Desired = protocol.DesiredRemoved
	h.deploy(t, 2, gone)
	if h.engine.count("unregister r1") != 0 {
		t.Fatalf("config.sh remove ran on a planted registration: %v", h.engine.calls)
	}
	if tokens, _ := h.cp.snapshot(); slices.Contains(tokens, protocol.TokenRemove) {
		t.Fatalf("a remove token was asked for a planted registration: %v", tokens)
	}
	if h.engine.box("r1") != nil || h.m.Known("r1") {
		t.Fatal("the runner itself was not removed")
	}
}

// Security (KIN-221, KIN-A-30 §15 stale commands): an action the Control Plane sent long ago — the node was
// offline, the Owner's step-up was for that moment — is refused once it expired, not carried out on arrival.
func TestExpiredActionIsRejectedNotCarriedOut(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	now := h.clock.Now()
	stale := protocol.WorkloadsAction{ActionID: "old", RunnerID: "r1", Op: protocol.OpForceStop,
		ExpiresAt: now.Add(-ActionClockSkew - time.Minute).UnixMilli()}
	if err := h.m.Command(t.Context(), command(t, protocol.CommandWorkloadsAction, stale)); err != nil {
		t.Fatal(err)
	}
	h.m.Wait()
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle {
		t.Fatalf("an expired force stop was carried out: %+v", r)
	}
	res := h.actionResult(t, "old")
	if res.Result != protocol.ActionRejected || res.Code != protocol.ActionCodeExpired {
		t.Fatalf("expired action result %+v", res)
	}
	// Within its time (and with the clock skew allowance), and without an expiry (an older Control Plane): done.
	for id, exp := range map[string]int64{"fresh": now.Add(time.Minute).UnixMilli(),
		"skewed": now.Add(-ActionClockSkew / 2).UnixMilli(), "legacy": 0} {
		a := protocol.WorkloadsAction{ActionID: id, RunnerID: "r1", Op: protocol.OpRestart, ExpiresAt: exp}
		if err := h.m.Command(t.Context(), command(t, protocol.CommandWorkloadsAction, a)); err != nil {
			t.Fatal(err)
		}
		h.m.Wait()
		if res := h.actionResult(t, id); res.Result != protocol.ActionDone {
			t.Fatalf("%s action: %+v", id, res)
		}
	}
}

func (h *harness) actionResult(t *testing.T, id string) protocol.WorkloadActionResult {
	t.Helper()
	for _, a := range h.status(t).Actions {
		if a.ActionID == id {
			return a
		}
	}
	t.Fatalf("no result for action %s", id)
	return protocol.WorkloadActionResult{}
}

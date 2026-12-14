package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

func TestDeployRegistersWithAJustInTimeTokenAndGoesIdle(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	r := h.runner(t, "r1")
	if r.Actual != protocol.ActualIdle || r.GitHubRunnerID == 0 {
		t.Fatalf("runner = %+v", r)
	}
	tokens, _ := h.cp.snapshot()
	if !slices.Equal(tokens, []string{protocol.TokenRegistration}) {
		t.Fatalf("token requests = %v", tokens)
	}
	if len(h.engine.tokens) != 1 || !strings.HasPrefix(h.engine.tokens[0], "secret-token-") {
		t.Fatalf("config.sh got tokens %v", h.engine.tokens)
	}
	if strings.Contains(h.store.raw(), "secret-token") {
		t.Fatal("the registration token reached the state file")
	}
	if h.engine.count("create r1") != 1 || h.engine.count("register r1") != 1 {
		t.Fatalf("calls = %v", h.engine.calls)
	}
	if !slices.Contains(h.slices.calls, "apply r1") || !slices.Contains(h.slices.calls, "budget 0 0") {
		t.Fatalf("slices = %v", h.slices.calls)
	}
	// Reconciling again (and the same apply re-delivered) changes nothing: no second container or registration.
	if err := h.m.Command(t.Context(), command(t, protocol.CommandWorkloadsApply, apply(1, runnerSpec("r1")))); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t)
	h.reconcile(t)
	if h.engine.count("create r1") != 1 || h.engine.count("register r1") != 1 || h.engine.count("pull") != 2 {
		t.Fatalf("redeploy duplicated work: %v", h.engine.calls)
	}
}

func TestStaleGenerationIsIgnored(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 5, runnerSpec("r1"))
	old := runnerSpec("r1")
	old.Desired = protocol.DesiredDisabled
	for _, gen := range []int64{4, 5} {
		if err := h.m.Apply(t.Context(), apply(gen, old)); err != nil {
			t.Fatal(err)
		}
	}
	h.reconcile(t)
	if h.m.Generation() != 5 || h.runner(t, "r1").Actual != protocol.ActualIdle {
		t.Fatalf("stale apply took effect: gen %d, %+v", h.m.Generation(), h.runner(t, "r1"))
	}
	if err := h.m.Apply(t.Context(), apply(6, old)); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t)
	if h.m.Generation() != 6 || h.runner(t, "r1").Actual != protocol.ActualDisabled {
		t.Fatalf("newer apply ignored: %+v", h.runner(t, "r1"))
	}
}

func TestInvalidApplyIsAcknowledgedAndIgnored(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	bad := runnerSpec("r1")
	bad.Image = "ghcr.io/actions/actions-runner:latest"
	if err := h.m.Command(t.Context(), command(t, protocol.CommandWorkloadsApply, apply(1, bad))); err != nil {
		t.Fatal(err)
	}
	if h.m.Generation() != 0 || h.m.Known("r1") {
		t.Fatal("an invalid apply was taken")
	}
}

func TestRepeatedActionIDIsPerformedOnce(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.status(t)
	h.action(t, "a1", "r1", protocol.OpStop)
	h.action(t, "a1", "r1", protocol.OpStop)
	if n := h.engine.count("stop r1"); n != 1 {
		t.Fatalf("stopped %d times", n)
	}
	s := h.status(t)
	// The repeat is answered with the recorded result (one entry per action id in the status).
	if len(s.Actions) != 1 || s.Actions[0].ActionID != "a1" || s.Actions[0].Result != protocol.ActionDone {
		t.Fatalf("action results = %+v", s.Actions)
	}
	// The record survives a restart of the agent: the id is still not performed again.
	h.m = h.manager(t)
	h.action(t, "a1", "r1", protocol.OpStop)
	if h.engine.count("stop r1") != 1 {
		t.Fatal("a repeated action ran after a restart")
	}
}

func TestActionOnUnknownRunnerIsRejected(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.action(t, "a1", "nope", protocol.OpStart)
	s := h.status(t)
	if len(s.Actions) != 1 || s.Actions[0].Result != protocol.ActionRejected || s.Actions[0].Code != protocol.TokenCodeUnknownRunner {
		t.Fatalf("actions = %+v", s.Actions)
	}
}

func TestStopKeepsTheRegistrationAndStartBringsItBack(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	gh := h.runner(t, "r1").GitHubRunnerID
	h.action(t, "a1", "r1", protocol.OpStop)
	r := h.runner(t, "r1")
	if r.Actual != protocol.ActualDisabled || r.Reason != protocol.ReasonManual {
		t.Fatalf("after stop: %+v", r)
	}
	b := h.engine.box("r1")
	if b.running || b.runnerFile == "" || h.engine.count("unregister") != 0 || h.engine.count("remove") != 0 {
		t.Fatalf("stop removed something: %+v %v", b, h.engine.calls)
	}
	_, labels := h.cp.snapshot()
	if !slices.Equal(labels, []string{protocol.LabelsRemove}) {
		t.Fatalf("labels = %v", labels)
	}
	h.reconcile(t) // the hold survives reconcile passes
	if h.engine.box("r1").running {
		t.Fatal("reconcile restarted a stopped runner")
	}
	h.action(t, "a2", "r1", protocol.OpStart)
	r = h.runner(t, "r1")
	if r.Actual != protocol.ActualIdle || r.GitHubRunnerID != gh || h.engine.count("register") != 1 {
		t.Fatalf("after start: %+v %v", r, h.engine.calls)
	}
	_, labels = h.cp.snapshot()
	if !slices.Equal(labels, []string{protocol.LabelsRemove, protocol.LabelsRestore}) {
		t.Fatalf("labels = %v", labels)
	}
}

func TestDrainWaitsForTheWorkerBeforeStopping(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.engine.setWorker("r1", true)
	h.reconcile(t)
	if h.runner(t, "r1").Actual != protocol.ActualBusy {
		t.Fatalf("busy not seen: %+v", h.runner(t, "r1"))
	}
	stoppedWhileBusy := false
	h.clock.hook = func(n int) {
		if b := h.engine.box("r1"); !b.running && n < 4 {
			stoppedWhileBusy = true
		}
		if n == 3 {
			h.engine.setWorker("r1", false) // the job ends after three polls
		}
	}
	h.action(t, "a1", "r1", protocol.OpStop)
	if stoppedWhileBusy || h.engine.count("kill") != 0 {
		t.Fatalf("stopped before the job ended: %v", h.engine.calls)
	}
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualDisabled || r.Reason != protocol.ReasonManual {
		t.Fatalf("after drain: %+v", r)
	}
	if s := h.status(t); len(s.Decisions) != 0 {
		t.Fatalf("a graceful drain logged a forced stop: %+v", s.Decisions)
	}
}

func TestDrainTimeoutForcesTheStopWithAnEvent(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	spec := runnerSpec("r1")
	spec.DrainTimeoutSec = 30
	h.deploy(t, 1, spec)
	h.engine.setWorker("r1", true)
	h.action(t, "a1", "r1", protocol.OpStop)
	if h.engine.count("kill r1") != 1 {
		t.Fatalf("no kill after the timeout: %v", h.engine.calls)
	}
	if h.clock.Now().Sub(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)) < 30*time.Second {
		t.Fatal("killed before the drain timeout")
	}
	r := h.runner(t, "r1")
	if r.Actual != protocol.ActualDisabled || r.Reason != protocol.ReasonJobForceTerminated {
		t.Fatalf("after forced drain: %+v", r)
	}
	s := h.status(t)
	if len(s.Decisions) != 1 || s.Decisions[0].Action != protocol.DecisionForceStop ||
		s.Decisions[0].Reason != protocol.ReasonJobForceTerminated || s.Decisions[0].RunnerID != "r1" {
		t.Fatalf("decisions = %+v", s.Decisions)
	}
	if s := h.status(t); len(s.Decisions) != 0 {
		t.Fatal("a delivered decision was sent again")
	}
}

func TestRemoveDeletesContainersVolumesSliceAndRegistration(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"), runnerSpec("r2"))
	gone := runnerSpec("r1")
	gone.Desired = protocol.DesiredRemoved
	h.deploy(t, 2, gone, runnerSpec("r2"))
	if h.engine.box("r1") != nil || h.m.Known("r1") {
		t.Fatalf("r1 not removed: %v", h.engine.calls)
	}
	tokens, _ := h.cp.snapshot()
	if h.engine.count("unregister r1") != 1 || !slices.Contains(tokens, protocol.TokenRemove) {
		t.Fatalf("registration not removed: %v %v", h.engine.calls, tokens)
	}
	if !slices.Contains(h.slices.calls, "remove r1") || h.engine.count("remove r1 volumes=true") != 1 {
		t.Fatalf("slice/volumes kept: %v %v", h.slices.calls, h.engine.calls)
	}
	if h.engine.box("r2") == nil || !h.engine.box("r2").running {
		t.Fatal("removing r1 touched r2")
	}
	if s := h.status(t); len(s.Runners) != 1 || s.Runners[0].ID != "r2" {
		t.Fatalf("status = %+v", s.Runners)
	}
	// A runner dropped from the desired state is removed too.
	h.deploy(t, 3)
	if h.engine.box("r2") != nil || h.m.Known("r2") {
		t.Fatal("a dropped runner was kept")
	}
}

func TestRestartRestoresTheStateWithoutTheControlPlane(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 3, runnerSpec("r1"))
	h.cp.down = true
	h.m.stopOps()
	h.m.Wait()
	h.m = h.manager(t) // the agent restarts while the Control Plane is away
	if h.m.Generation() != 3 || !h.m.Known("r1") {
		t.Fatal("state not restored from the file")
	}
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle {
		t.Fatalf("after restart: %+v", r)
	}
	// The runner's container went away while the agent was down: it is rebuilt from the kept spec and its kept
	// registration (no token needed).
	h.engine.mu.Lock()
	h.engine.boxes["r1"].image, h.engine.boxes["r1"].running = "", false
	h.engine.mu.Unlock()
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle || h.engine.count("register") != 1 {
		t.Fatalf("not rebuilt without the Control Plane: %+v %v", r, h.engine.calls)
	}
}

func TestUpdateRecreatesWithTheSameRegistration(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	gh := h.runner(t, "r1").GitHubRunnerID
	spec := runnerSpec("r1")
	spec.Image = testImage2
	h.deploy(t, 2, spec)
	b := h.engine.box("r1")
	if b.image != "ghcr.io/actions/actions-runner@sha256:20b27a808cadac719f97ba54e0aad3f97de2809fae33a9d7c0e7173147952359" || !b.running {
		t.Fatalf("not recreated: %+v", b)
	}
	if h.engine.count("rmvol r1 externals") != 1 || h.engine.count("register") != 1 || h.runner(t, "r1").GitHubRunnerID != gh {
		t.Fatalf("update calls = %v", h.engine.calls)
	}
}

func TestPullFailureIsReportedWithBackoff(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.engine.pullFail = errors.New("manifest unknown")
	h.deploy(t, 1, runnerSpec("r1"))
	r := h.runner(t, "r1")
	if r.Actual != protocol.ActualFailed || r.Reason != protocol.ReasonImagePullFailed {
		t.Fatalf("runner = %+v", r)
	}
	h.reconcile(t)
	if n := h.engine.count("pull"); n != 1 {
		t.Fatalf("retried before the backoff: %d pulls", n)
	}
	h.clock.mu.Lock()
	h.clock.t = h.clock.t.Add(domain.BackoffMax)
	h.clock.mu.Unlock()
	h.engine.mu.Lock()
	h.engine.pullFail = nil
	h.engine.mu.Unlock()
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle {
		t.Fatalf("not recovered: %+v", r)
	}
}

func TestRegistrationLostIsRegisteredAgain(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	first := h.runner(t, "r1").GitHubRunnerID
	// GitHub deleted the runner: its listener exits; the labels probe says runner_not_found.
	h.engine.mu.Lock()
	h.engine.boxes["r1"].running = false
	h.engine.mu.Unlock()
	h.cp.mu.Lock()
	h.cp.labelsErr = &CodeError{Code: protocol.LabelsCodeRunnerNotFound}
	h.cp.mu.Unlock()
	h.reconcile(t)
	h.cp.mu.Lock()
	h.cp.labelsErr = nil
	h.cp.mu.Unlock()
	h.reconcile(t)
	r := h.runner(t, "r1")
	if h.engine.count("register r1") != 2 || r.GitHubRunnerID == first || r.Actual != protocol.ActualIdle {
		t.Fatalf("not re-registered: %+v %v", r, h.engine.calls)
	}
}

func TestRefusingNodeFailsClosed(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	refused := protocol.RefusedStrictSandbox
	h.m.Refusal = func(context.Context) string { return refused }
	h.reconcile(t)
	if h.engine.box("r1").running {
		t.Fatal("a runner kept running on a node that refuses workloads")
	}
	if err := h.m.Apply(t.Context(), apply(2, runnerSpec("r1"), runnerSpec("r2"))); err != nil {
		t.Fatal(err)
	}
	if h.m.Known("r2") || h.m.Generation() != 1 {
		t.Fatal("a refusing node took an apply")
	}
	if s := h.status(t); s.Refused != protocol.RefusedStrictSandbox {
		t.Fatalf("status = %+v", s)
	}
	h.action(t, "a1", "r1", protocol.OpStart)
	if s := h.status(t); s.Actions[0].Result != protocol.ActionRejected {
		t.Fatalf("actions = %+v", s.Actions)
	}
}

func TestForceStopKillsAndLogsTheJob(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.engine.setWorker("r1", true)
	h.reconcile(t)
	h.action(t, "a1", "r1", protocol.OpForceStop)
	if h.engine.count("kill r1") != 1 {
		t.Fatal("not killed")
	}
	s := h.status(t)
	if len(s.Decisions) != 1 || s.Decisions[0].Reason != protocol.ReasonJobForceTerminated {
		t.Fatalf("decisions = %+v", s.Decisions)
	}
}

func TestLogsActionAnswersWithTheTail(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.action(t, "a1", "r1", protocol.OpLogs)
	if len(h.cp.logs) != 1 || h.cp.logs[0].ActionID != "a1" || h.cp.logs[0].Data != "line 1\nline 2\n" {
		t.Fatalf("logs = %+v", h.cp.logs)
	}
}

func TestHostShutdownStopsRunnersWithReason(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.m.shutdown()
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualSuspended || r.Reason != protocol.ReasonHostShutdown {
		t.Fatalf("after shutdown: %+v", r)
	}
	h.reconcile(t) // after the boot the spec still wants it
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle {
		t.Fatalf("after boot: %+v", r)
	}
}

func TestInterruptedActionFailsAfterRestart(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.m.mu.Lock()
	h.m.st.putAction(ActionRecord{WorkloadActionResult: protocol.WorkloadActionResult{ActionID: "a9", RunnerID: "r1"}, Pending: true})
	_ = h.m.saveLocked()
	h.m.mu.Unlock()
	h.m = h.manager(t)
	s := h.status(t)
	if len(s.Actions) != 1 || s.Actions[0].Result != protocol.ActionFailed || s.Actions[0].Code != "interrupted" {
		t.Fatalf("actions = %+v", s.Actions)
	}
}

// Review finding: a Docker hiccup while draining must not end the drain and cancel the running job.
func TestDrainSurvivesADockerHiccup(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.engine.setWorker("r1", true)
	h.engine.failTop(3)
	stoppedWhileBusy := false
	h.clock.hook = func(n int) {
		if b := h.engine.box("r1"); !b.running && b.worker {
			stoppedWhileBusy = true
		}
		if n == 6 {
			h.engine.setWorker("r1", false)
		}
	}
	h.action(t, "a1", "r1", protocol.OpStop)
	if stoppedWhileBusy || h.engine.count("kill") != 0 || h.clock.n < 6 {
		t.Fatalf("drain ended on a Docker error: sleeps %d calls %v", h.clock.n, h.engine.calls)
	}
}

// Review finding: force_stop interrupts an operation that holds the runner (a long drain, a hung config.sh).
func TestForceStopInterruptsARunningOperation(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.engine.execHang = make(chan struct{}) // config.sh never returns
	if err := h.m.Apply(t.Context(), apply(1, runnerSpec("r1"))); err != nil {
		t.Fatal(err)
	}
	h.m.Reconcile(t.Context())
	deadline := time.Now().Add(5 * time.Second)
	for h.engine.box("r1") == nil || !h.engine.box("r1").running {
		if time.Now().After(deadline) {
			t.Fatal("not provisioned")
		}
		time.Sleep(time.Millisecond)
	}
	done := make(chan struct{})
	go func() { h.action(t, "a1", "r1", protocol.OpForceStop); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("force_stop waited behind a hung operation")
	}
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualDisabled {
		t.Fatalf("after force_stop: %+v", r)
	}
}

// Review finding: an action whose record could not be saved is handled as new when the Control Plane re-sends it.
func TestActionNotSavedIsRetriedOnResend(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.store.fail = errors.New("disk full")
	if err := h.m.Action(t.Context(), protocol.WorkloadsAction{ActionID: "a1", RunnerID: "r1", Op: protocol.OpStop}); err == nil {
		t.Fatal("an unsaved action was acknowledged")
	}
	h.store.fail = nil
	h.action(t, "a1", "r1", protocol.OpStop)
	if h.engine.count("stop r1") != 1 {
		t.Fatalf("the re-sent action did not run: %v", h.engine.calls)
	}
}

// Review finding: removal failures back off, and a container that cannot restart does not block the removal for good.
func TestRemovalBacksOffAndFinallyProceeds(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.cp.down = true // no remove token
	gone := runnerSpec("r1")
	gone.Desired = protocol.DesiredRemoved
	h.deploy(t, 2, gone)
	if !h.m.Known("r1") {
		t.Fatal("removed although the registration could not be")
	}
	before := h.engine.count("stop r1")
	h.reconcile(t) // inside the backoff: nothing happens
	if h.engine.count("stop r1") != before {
		t.Fatal("removal retried without backoff")
	}
	for i := 0; i < 4 && h.m.Known("r1"); i++ {
		h.clock.mu.Lock()
		h.clock.t = h.clock.t.Add(domain.BackoffMax)
		h.clock.mu.Unlock()
		h.reconcile(t)
	}
	if h.m.Known("r1") || h.engine.box("r1") != nil {
		t.Fatal("a removal that cannot unregister never completes")
	}
}

func TestUnsentResultsAreBounded(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	for i := range 3 * MaxUnsentActions {
		h.action(t, fmt.Sprintf("a%d", i), "nope", protocol.OpStart)
	}
	h.m.mu.Lock()
	n := len(h.m.unsent)
	h.m.mu.Unlock()
	if n > MaxUnsentActions {
		t.Fatalf("%d unsent results kept", n)
	}
}

// KIN-214 limits token and labels requests per node: a failing labels restore is retried with backoff, not on
// every reconcile pass.
func TestLabelsRestoreBacksOff(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	h.action(t, "a1", "r1", protocol.OpStop)
	h.cp.mu.Lock()
	h.cp.labelsErr = &CodeError{Code: protocol.LabelsCodeRateLimited}
	h.cp.mu.Unlock()
	h.action(t, "a2", "r1", protocol.OpStart)
	_, before := h.cp.snapshot()
	h.reconcile(t)
	h.reconcile(t)
	if _, after := h.cp.snapshot(); len(after) != len(before) {
		t.Fatalf("labels retried without backoff: %v", after)
	}
	h.cp.mu.Lock()
	h.cp.labelsErr = nil
	h.cp.mu.Unlock()
	h.clock.mu.Lock()
	h.clock.t = h.clock.t.Add(domain.BackoffMax)
	h.clock.mu.Unlock()
	h.reconcile(t)
	if _, after := h.cp.snapshot(); after[len(after)-1] != protocol.LabelsRestore || len(after) != len(before)+1 {
		t.Fatalf("labels not restored after the backoff: %v", after)
	}
}

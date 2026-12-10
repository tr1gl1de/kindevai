package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

func hostSocketSpec(id string) protocol.WorkloadRunner {
	s := runnerSpec(id)
	s.DockerMode, s.TrustedHostSocket, s.SidecarImage = protocol.DockerModeHostSocket, true, ""
	return s
}

// KIN-212/213 hand-off (KIN-217): a host-socket runner's work directory exists on the host at the path the job's
// sibling containers bind (the daemon refuses a missing bind source); removing the runner removes it.
func TestHostSocketWorkDirIsPreparedOnTheHostAndRemoved(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	root := t.TempDir()
	h.m.Host = Host{HostSocketPath: "/var/run/docker.sock", HostSocketGID: 999, HostWorkRoot: root}
	h.deploy(t, 1, hostSocketSpec("r1"))
	work := filepath.Join(root, "r1", "work")
	if fi, err := os.Stat(work); err != nil || !fi.IsDir() {
		t.Fatalf("host work dir: %v", err)
	}
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle {
		t.Fatalf("runner %+v", r)
	}
	h.deploy(t, 2)
	if _, err := os.Stat(filepath.Join(root, "r1")); !os.IsNotExist(err) {
		t.Fatalf("host work dir left after removal: %v", err)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Fatalf("left in the work root: %v", entries)
	}
}

// A host-socket runner without a host work root (the agent cannot prepare one) fails closed instead of starting.
func TestHostSocketWithoutWorkRootFails(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.m.Host = Host{HostSocketPath: "/var/run/docker.sock", HostSocketGID: 999}
	h.deploy(t, 1, hostSocketSpec("r1"))
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualFailed || h.engine.count("start r1") != 0 {
		t.Fatalf("runner %+v calls %v", r, h.engine.calls)
	}
}

// KIN-213 gap (b), agent side: the config volume (the registration) is lost while the Control Plane still counts
// the runner registered, so it refuses a registration token: the runner reports registration_lost (the Control
// Plane answers with reregister), not a misleading repo_unavailable, and never runs a listener without a
// registration. The reregister then registers it again.
func TestLostConfigVolumeReportsRegistrationLost(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.deploy(t, 1, runnerSpec("r1"))
	gh := h.runner(t, "r1").GitHubRunnerID
	spec := runnerSpec("r1")
	spec.GitHubRunnerID = gh
	h.deploy(t, 2, spec)
	h.engine.mu.Lock()
	delete(h.engine.boxes, "r1") // containers and volumes gone (e.g. a pruned host)
	h.engine.mu.Unlock()
	h.cp.mu.Lock()
	h.cp.tokenErr = &CodeError{Code: protocol.TokenCodeNotPermitted}
	h.cp.mu.Unlock()
	h.reconcile(t)
	r := h.runner(t, "r1")
	if r.Actual != protocol.ActualFailed || r.Reason != protocol.ReasonRegistrationLost {
		t.Fatalf("lost config volume reported as %+v", r)
	}
	h.cp.mu.Lock()
	h.cp.tokenErr = nil
	h.cp.mu.Unlock()
	h.clock.mu.Lock()
	h.clock.t = h.clock.t.Add(time.Hour)
	h.clock.mu.Unlock()
	h.action(t, "a1", "r1", protocol.OpReregister)
	r = h.runner(t, "r1")
	if h.engine.count("register r1") != 2 || r.Actual != protocol.ActualIdle || r.GitHubRunnerID == gh {
		t.Fatalf("not registered again: %+v %v", r, h.engine.calls)
	}
}

// KIN-217 (RFC KIN-A-31 §3.4 disk): between jobs, a dind runner whose volume's filesystem runs low prunes its own
// inner daemon — checked at most every DiskCheckEvery, never while a job runs, never for other modes.
func TestDindDiskIsPrunedBetweenJobsOnly(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	h.engine.mu.Lock()
	h.engine.diskTotal, h.engine.diskAvail = 100<<30, 5<<30
	h.engine.mu.Unlock()
	iso := runnerSpec("r2")
	iso.DockerMode, iso.SidecarImage = protocol.DockerModeIsolated, ""
	h.deploy(t, 1, runnerSpec("r1"), iso)
	if h.engine.count("prune r1") != 1 || h.engine.count("df r2") != 0 {
		t.Fatalf("calls %v", h.engine.calls)
	}
	h.reconcile(t)
	if h.engine.count("df r1") != 1 {
		t.Fatalf("checked again before DiskCheckEvery: %v", h.engine.calls)
	}
	h.engine.setWorker("r1", true)
	h.clock.mu.Lock()
	h.clock.t = h.clock.t.Add(DiskCheckEvery)
	h.clock.mu.Unlock()
	h.reconcile(t)
	if h.engine.count("prune r1") != 1 {
		t.Fatalf("pruned during a job: %v", h.engine.calls)
	}
	h.engine.setWorker("r1", false)
	h.reconcile(t) // the job finished: idle again
	h.reconcile(t)
	if h.engine.count("prune r1") != 2 {
		t.Fatalf("not pruned after the job: %v", h.engine.calls)
	}
	h.engine.mu.Lock()
	h.engine.diskAvail = 60 << 30
	h.engine.mu.Unlock()
	h.clock.mu.Lock()
	h.clock.t = h.clock.t.Add(DiskCheckEvery)
	h.clock.mu.Unlock()
	h.reconcile(t)
	if h.engine.count("prune r1") != 2 {
		t.Fatalf("pruned with enough free space: %v", h.engine.calls)
	}
}

// KIN-217: every status carries the current count of other applications' containers (nil: unknown).
func TestStatusCarriesTheForeignContainerCount(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	if s := h.status(t); s.ForeignContainers != nil {
		t.Fatalf("unknown count reported as %v", *s.ForeignContainers)
	}
	n := 3
	h.m.Foreign = func(context.Context) *int { return &n }
	if s := h.status(t); s.ForeignContainers == nil || *s.ForeignContainers != 3 {
		t.Fatalf("status %+v", s)
	}
}

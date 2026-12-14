package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	h.m.Host = Host{HostSocketPath: "/var/run/docker.sock", HostSocketGID: 999, HostWorkRoot: root, AllowHostSocket: true}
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
	h.m.Host = Host{HostSocketPath: "/var/run/docker.sock", HostSocketGID: 999, AllowHostSocket: true}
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

// KIN-225: the Owner's trust in the Control Plane is not enough: without the node owner's local opt-in
// (ai-runner run --allow-host-socket) the agent starts no host-socket runner, and one that runs is stopped once the
// opt-in is gone (fail closed). Other modes are unaffected.
func TestHostSocketRunnerNeedsTheNodesLocalOptIn(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	host := Host{DindSupported: true, HostSocketPath: "/var/run/docker.sock", HostSocketGID: 999, HostWorkRoot: t.TempDir()}
	var mu sync.Mutex
	h.m.HostFn = func() Host { mu.Lock(); defer mu.Unlock(); return host }
	h.deploy(t, 1, hostSocketSpec("r1"), runnerSpec("r2"))
	r := h.runner(t, "r1")
	if r.Actual != protocol.ActualDisabled || h.engine.count("create r1") != 0 || h.engine.count("pull") != 2 ||
		!strings.Contains(r.ReasonDetail, "--allow-host-socket") {
		t.Fatalf("host-socket without the opt-in: %+v calls %v", r, h.engine.calls)
	}
	if r2 := h.runner(t, "r2"); r2.Actual != protocol.ActualIdle {
		t.Fatalf("dind runner: %+v", r2)
	}
	mu.Lock()
	host.AllowHostSocket = true
	mu.Unlock()
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualIdle {
		t.Fatalf("with the opt-in: %+v", r)
	}
	mu.Lock()
	host.AllowHostSocket = false // the node owner took the flag away
	mu.Unlock()
	h.reconcile(t)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualDisabled || h.engine.box("r1").running {
		t.Fatalf("running host-socket runner after the opt-in went: %+v", r)
	}
}

// KIN-225: the privileged dind sidecar's image is checked on the agent before anything is pulled: a spec naming
// another image fails closed, the runner image is not pulled either.
func TestDindSidecarOutsideTheAllowlistIsNeverPulled(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	s := runnerSpec("r1")
	s.SidecarImage = "evil/docker:29.8.1-dind@sha256:3f3c01aaaebf7cce837356b688b7c059a4749f10bd7660dec7c58fc454a283f0"
	h.deploy(t, 1, s)
	if r := h.runner(t, "r1"); r.Actual != protocol.ActualFailed || h.engine.count("pull") != 0 || h.engine.count("create") != 0 {
		t.Fatalf("runner %+v calls %v", r, h.engine.calls)
	}
}

// KIN-225: the host work directory is the agent's own: a symlink planted at <root>/<id> or <root>/<id>/work is
// never followed — the runner fails instead of binding another host directory, and removing it removes only the
// link, never what it points at.
func TestHostWorkDirSymlinkIsNeverFollowed(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"r1", filepath.Join("r1", "work")} {
		h := newHarness(t)
		root, outside := t.TempDir(), t.TempDir()
		keep := filepath.Join(outside, "keep")
		if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, at)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(root, at)); err != nil {
			t.Fatal(err)
		}
		h.m.Host = Host{HostSocketPath: "/var/run/docker.sock", HostSocketGID: 999, HostWorkRoot: root, AllowHostSocket: true}
		h.deploy(t, 1, hostSocketSpec("r1"))
		if r := h.runner(t, "r1"); r.Actual != protocol.ActualFailed || h.engine.count("create r1") != 0 {
			t.Fatalf("%s: symlinked work dir used: %+v calls %v", at, r, h.engine.calls)
		}
		_ = h.clock.Sleep(t.Context(), time.Hour) // past the failure backoff
		h.deploy(t, 2)
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("%s: removal followed the link: %v", at, err)
		}
		if _, err := os.Lstat(filepath.Join(root, "r1")); !os.IsNotExist(err) {
			t.Fatalf("%s: left in the work root: %v", at, err)
		}
	}
}

// KIN-225: files a job container left as root (which a non-root agent cannot delete) are removed by a short-lived
// helper container from the runner's own pinned image, bound to the runner's directory only; then the directory
// goes.
func TestRootOwnedLeftoversAreRemovedByAHelperContainer(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root deletes everything itself")
	}
	h := newHarness(t)
	root := t.TempDir()
	h.m.Host = Host{HostSocketPath: "/var/run/docker.sock", HostSocketGID: 999, HostWorkRoot: root, AllowHostSocket: true}
	h.deploy(t, 1, hostSocketSpec("r1"))
	locked := filepath.Join(root, "r1", "work", "_temp")
	if err := os.MkdirAll(locked, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "root-owned"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o500); err != nil { // what the agent cannot delete, as with root's files
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	h.engine.cleanFn = func(dir string) error { // root in the helper container
		if err := os.Chmod(locked, 0o700); err != nil {
			return err
		}
		return os.RemoveAll(filepath.Join(dir, "work"))
	}
	// The fake runner container does not know find: the in-container cleanup fails, as when the container is gone.
	h.deploy(t, 2)
	pinned := "ghcr.io/actions/actions-runner@sha256:10b27a808cadac719f97ba54e0aad3f97de2809fae33a9d7c0e7173147952359"
	if h.engine.count("clean r1 "+pinned+" "+filepath.Join(root, "r1")) != 1 {
		t.Fatalf("helper container not used: %v", h.engine.calls)
	}
	if _, err := os.Lstat(filepath.Join(root, "r1")); !os.IsNotExist(err) {
		t.Fatalf("runner directory left: %v", err)
	}
}

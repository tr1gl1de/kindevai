//go:build integration && linux

package docker

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// Docker isolation modes (KIN-217): where the job's build processes land in cgroups per mode, that stopping a
// runner leaves none of its Kindevai-owned containers running, and that only Kindevai-owned objects are touched.

// parentCgroup is the cgroup every container of the runner is created under (its slice when privileged).
func (f *fixture) parentCgroup(id string) string {
	switch {
	case f.privileged:
		return f.cgroupPath(id)
	case f.host.Driver == domain.CgroupDriverCgroupfs:
		return "/docker"
	}
	return "/system.slice"
}

func marker() string { return strconv.Itoa(500000 + int(time.Now().UnixNano()%400000)) }

// AC: isolated — the job's processes (the runner's children) are in the runner's container cgroup under its
// slice; the job has no Docker at all; stopping the runner leaves nothing running there.
func TestIsolatedJobProcessesStayInTheRunnerSlice(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	pull(t, f.e, itRunnerImage)
	ctx := t.Context()
	id := "i" + randID(t, 4)
	f.reg.add(id)
	f.dropSliceLater(t, id)
	p := f.runnerSpec(t, id, domain.ModeIsolated, domain.Resources{CPUMillis: 500, MemoryBytes: 512 << 20})
	if err := f.e.Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := f.e.Start(ctx, p); err != nil {
		t.Fatal(err)
	}
	run := f.containerCgroup(t, id, domain.RoleRunner)
	if !strings.HasPrefix(run, f.parentCgroup(id)+"/") {
		t.Fatalf("runner in %q, outside %q", run, f.parentCgroup(id))
	}
	m := marker()
	if code, out, err := f.e.Exec(ctx, id, domain.RoleRunner, ExecSpec{Cmd: []string{"sh", "-c",
		"(sleep " + m + " > /dev/null 2>&1 &); docker version > /dev/null 2>&1; echo $?"}}, 1<<10); err != nil || code != 0 ||
		strings.TrimSpace(string(out)) == "0" {
		t.Fatalf("isolated job reached a Docker daemon (or failed): %d %q %v", code, out, err)
	}
	var cg string
	waitFor(t, ctx, "job process", func() bool { cg = cgroupOf("sleep " + m); return cg != "" })
	if !strings.HasPrefix(cg, run) {
		t.Fatalf("job process in %q, outside the runner's %q", cg, run)
	}
	if err := f.e.Stop(ctx, id, 1); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "job process gone", func() bool { return cgroupOf("sleep "+m) == "" })
}

// AC: host-socket is documented as no resource guarantee, and this proves why: the runner container is in its
// slice, but a container the job starts through the host's socket runs outside it (a sibling on the host daemon).
// The work directory is shared at the same host path. Stopping and removing the runner removes the runner's own
// container only; the job's sibling is not Kindevai's and is never touched (the runner's job cleanup removes it).
func TestHostSocketJobContainersRunOutsideTheSlice(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	pull(t, f.e, itRunnerImage)
	pull(t, f.e, itBusybox)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	id := "h" + randID(t, 4)
	f.reg.add(id)
	f.dropSliceLater(t, id)
	sock := "/var/run/docker.sock"
	if h, ok := strings.CutPrefix(os.Getenv("DOCKER_HOST"), "unix://"); ok {
		sock = h
	}
	fi, err := os.Stat(sock)
	if err != nil {
		t.Fatal(err)
	}
	gid := int(fi.Sys().(*syscall.Stat_t).Gid)
	if gid == 0 {
		t.Skip("the Docker socket belongs to group root here; host-socket needs a docker group")
	}
	work := filepath.Join(t.TempDir(), id, "work")
	if err := os.MkdirAll(work, 0o750); err != nil { // the workload manager does this on the host (hostdir.go)
		t.Fatal(err)
	}
	img, _ := domain.ParseImageRef(itRunnerImage)
	p, err := domain.NewPlan(domain.Host{Node: f.node, CgroupParent: f.parent(id), HostSocketPath: sock, HostSocketGID: gid,
		AllowHostSocket: true},
		domain.Spec{ID: id, Image: img, Mode: domain.ModeHostSocket, TrustedHostSocket: true, HostWorkDir: work,
			Resources: domain.Resources{CPUMillis: 500, MemoryBytes: 512 << 20}, Cmd: []string{"sleep", "infinity"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.e.Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := f.e.Start(ctx, p); err != nil { // chowns the host work dir to the runner user
		t.Fatal(err)
	}
	sibling := "kit-job-" + f.node + "-" + id
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), time.Minute)
		defer ccancel()
		cs, _ := f.c.ListContainers(cctx, map[string]string{"kit-test": f.node})
		for _, c := range cs {
			_ = f.c.RemoveContainer(cctx, c.ID)
		}
	})
	sh := func(script string) (int, string) {
		t.Helper()
		code, out, err := f.e.Exec(ctx, id, domain.RoleRunner, ExecSpec{Cmd: []string{"sh", "-c", script}}, 8<<10)
		if err != nil {
			t.Fatal(err)
		}
		return code, string(out)
	}
	// Give the files back to the test user before t.TempDir's cleanup (it runs after this one).
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), time.Minute)
		defer ccancel()
		_, _, _ = f.e.Exec(cctx, id, domain.RoleRunner, ExecSpec{User: "root", Cmd: []string{"chown", "-R",
			fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), work}}, 1<<10)
	})
	m := marker()
	if c, out := sh(`echo hi > ` + work + `/probe && docker run -d --name ` + sibling + ` --label kit-test=` + f.node +
		` -v ` + work + `:/w ` + itBusybox + ` sh -c 'cat /w/probe; sleep ` + m + `'`); c != 0 {
		t.Fatalf("job container through the host socket: %q", out)
	}
	run := f.containerCgroup(t, id, domain.RoleRunner)
	if !strings.HasPrefix(run, f.parentCgroup(id)+"/") {
		t.Fatalf("runner in %q, outside %q", run, f.parentCgroup(id))
	}
	var cg string
	waitFor(t, ctx, "job container", func() bool { cg = cgroupOf("sleep " + m); return cg != "" })
	if strings.HasPrefix(cg, run) || (f.privileged && strings.HasPrefix(cg, f.cgroupPath(id)+"/")) {
		t.Fatalf("a host-socket job container landed in the runner's cgroup %q: the risk documentation is wrong", cg)
	}
	if logs, err := f.c.Logs(ctx, sibling, 10, 1<<10); err != nil || !strings.Contains(string(logs), "hi") {
		t.Fatalf("the work dir is not shared at the same path: %q %v", logs, err)
	}
	if err := f.e.Stop(ctx, id, 1); err != nil {
		t.Fatal(err)
	}
	if err := f.e.Start(ctx, p); err != nil { // for the chown-back cleanup
		t.Fatal(err)
	}
	sc, err := f.c.InspectContainer(ctx, sibling)
	if err != nil || !sc.State.Running {
		t.Fatalf("a container that is not Kindevai's was touched: %+v %v", sc.State, err)
	}
	inv, err := f.e.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range inv {
		if o.Kind == "container" && o.Role != domain.RoleRunner {
			t.Fatalf("inventory claims a non-runner container: %+v", o)
		}
	}
}

// AC: dind — stopping the runner stops everything the job started inside its sidecar (no nested container keeps
// running or comes back); the disk clean-up prunes only the sidecar's own daemon; foreign containers and volumes
// on the host are untouched; removing the runner removes its Kindevai-owned volumes, the dind data included.
func TestDindStopAndPruneTouchOnlyTheRunnersOwnDaemon(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if !domain.DindSupported(f.host.Version, f.host.SecurityOptions) {
		skipUnlessRequired(t, "KINDEV_REQUIRE_CGROUP_LIMITS", "dind unsupported on this host (fails closed)")
	}
	pull(t, f.e, itRunnerImage)
	pull(t, f.e, itSidecarImage)
	pull(t, f.e, itBusybox)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
	defer cancel()
	id := "p" + randID(t, 4)
	f.reg.add(id)
	f.dropSliceLater(t, id)
	// A neighbour on the host: a running container and a volume that are not Kindevai's.
	img, _ := domain.ParseImageRef(itBusybox)
	nb, err := f.c.CreateContainer(ctx, "kit-neighbour-"+id, CreateContainer{Image: img.Pinned(), Cmd: []string{"sleep", "600"},
		Labels: map[string]string{"app": "neighbour"}, HostConfig: HostConfig{RestartPolicy: RestartPolicy{Name: "no"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.c.RemoveContainer(context.Background(), nb) })
	if err := f.c.StartContainer(ctx, nb); err != nil {
		t.Fatal(err)
	}
	nv := "kit-neighbour-" + id
	if _, err := f.c.CreateVolume(ctx, nv, map[string]string{"app": "neighbour"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.c.RemoveVolume(context.Background(), nv) })
	if n, err := f.e.ForeignContainers(ctx); err != nil || n < 1 {
		t.Fatalf("foreign containers = %d %v", n, err)
	}

	p := f.runnerSpec(t, id, domain.ModeDind, domain.Resources{CPUMillis: 1000, MemoryBytes: 1 << 30})
	if err := f.e.Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := f.e.Start(ctx, p); err != nil {
		t.Fatal(err)
	}
	sh := func(script string) (int, string) {
		t.Helper()
		code, out, err := f.e.Exec(ctx, id, domain.RoleRunner, ExecSpec{Cmd: []string{"sh", "-c", script}}, 8<<10)
		if err != nil {
			t.Fatal(err)
		}
		return code, string(out)
	}
	waitFor(t, ctx, "dind daemon", func() bool { c, _ := sh("docker version"); return c == 0 })
	waitFor(t, ctx, "busybox inside dind", func() bool { c, _ := sh("docker pull -q " + itBusybox); return c == 0 })
	m := marker()
	if c, out := sh("docker run -d " + itBusybox + " sleep " + m); c != 0 {
		t.Fatalf("nested container: %q", out)
	}
	waitFor(t, ctx, "nested container", func() bool { return cgroupOf("sleep "+m) != "" })

	if err := f.e.Stop(ctx, id, 5); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ctx, "nested container gone", func() bool { return cgroupOf("sleep "+m) == "" })
	// Started again (a restart of the runner), the inner daemon brings none of the job's containers back.
	if err := f.e.Start(ctx, p); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := f.e.Logs(context.Background(), id, domain.RoleDind, 40, 16<<10)
			st, _ := f.e.Inspect(context.Background(), id)
			t.Logf("sidecar %+v logs:\n%s", st, logs)
		}
	})
	waitFor(t, ctx, "dind daemon again", func() bool { c, _ := sh("docker version"); return c == 0 })
	if c, out := sh("docker ps -q"); c != 0 || strings.TrimSpace(out) != "" {
		t.Fatalf("nested containers running after a restart: %q", out)
	}

	total, avail, err := f.e.DindDisk(ctx, id)
	if err != nil || total <= 0 || avail < 0 || avail > total {
		t.Fatalf("dind disk = %d %d %v", total, avail, err)
	}
	if err := f.e.PruneDind(ctx, id); err != nil {
		t.Fatal(err)
	}
	if c, out := sh("docker images -q"); c != 0 || strings.TrimSpace(out) != "" {
		t.Fatalf("images left in the runner's daemon after the prune: %q", out)
	}
	if _, err := f.c.InspectImage(ctx, img.Pinned()); err != nil {
		t.Fatalf("the host daemon's image was touched: %v", err)
	}
	if c, err := f.c.InspectContainer(ctx, nb); err != nil || !c.State.Running {
		t.Fatalf("neighbour container touched: %+v %v", c.State, err)
	}
	if err := f.e.Remove(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	inv, err := f.e.Inventory(ctx)
	if err != nil || len(inv) != 0 {
		t.Fatalf("left after remove (dind data volume included): %+v %v", inv, err)
	}
	if v, err := f.c.InspectVolume(ctx, nv); err != nil || v.Labels["app"] != "neighbour" {
		t.Fatalf("neighbour volume touched: %+v %v", v, err)
	}
}

// KIN-225: files a job container left as root in a host-socket runner's directory (which a non-root agent cannot
// delete) are removed by the helper container; the helper leaves nothing behind and files outside stay.
func TestCleanHostDirRemovesRootOwnedFiles(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	pull(t, f.e, itBusybox)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	id := "c" + randID(t, 4)
	f.reg.add(id)
	base := t.TempDir()
	dir := filepath.Join(base, id)
	if err := os.MkdirAll(filepath.Join(dir, "work"), 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "work"), 0o777); err != nil { // umask
		t.Fatal(err)
	}
	keep := filepath.Join(base, "keep")
	if err := os.WriteFile(keep, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A "job container" as root leaves a root-owned, read-only tree.
	jid, err := f.c.CreateContainer(ctx, "kit-job-"+f.node+"-"+id, CreateContainer{Image: itBusybox, User: "0:0",
		Cmd:    []string{"sh", "-c", "mkdir -p /w/work/_temp/x && echo r > /w/work/_temp/x/f && chmod -R 0500 /w/work/_temp"},
		Labels: map[string]string{"kit-test": f.node}, HostConfig: HostConfig{Mounts: []MountSpec{{Type: "bind", Source: dir, Target: "/w"}}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.c.RemoveContainer(context.WithoutCancel(ctx), jid) })
	if err := f.c.StartContainer(ctx, jid); err != nil {
		t.Fatal(err)
	}
	if code, err := f.c.WaitContainer(ctx, jid); err != nil || code != 0 {
		t.Fatalf("job container: %d %v", code, err)
	}
	if err := f.e.CleanHostDir(ctx, id, itBusybox, dir); err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("left in %s: %v %v", dir, entries, err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatalf("the agent cannot remove the emptied directory: %v", err)
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatalf("a file outside the runner's directory went: %v", err)
	}
	cs, err := f.c.ListContainers(ctx, map[string]string{domain.LabelOwner: f.node, domain.LabelRunner: id})
	if err != nil || len(cs) != 0 {
		t.Fatalf("helper left behind: %+v %v", cs, err)
	}
}

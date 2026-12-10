//go:build integration && linux

package docker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/workloads/adapters/cgroup"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// Images verified 10.12.2026 (KB KIN-A-31 §3.2): the official runner (manifest list amd64+arm64, no ENTRYPOINT,
// user runner 1001 in group docker 123) and the dind sidecar; busybox runs inside dind.
const (
	itRunnerImage  = "ghcr.io/actions/actions-runner:2.339.0@sha256:10b27a808cadac719f97ba54e0aad3f97de2809fae33a9d7c0e7173147952359"
	itSidecarImage = "docker:29.8.1-dind@sha256:3f3c01aaaebf7cce837356b688b7c059a4749f10bd7660dec7c58fc454a283f0"
	itBusybox      = "busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"
)

// requireDocker skips without a reachable daemon unless KINDEV_REQUIRE_DOCKER=1 (CI) makes that a failure.
func requireDocker(t *testing.T) *Client {
	t.Helper()
	sock := "/var/run/docker.sock"
	if h, ok := strings.CutPrefix(os.Getenv("DOCKER_HOST"), "unix://"); ok {
		sock = h
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c, err := Dial(ctx, sock)
	if err != nil {
		if os.Getenv("KINDEV_REQUIRE_DOCKER") == "1" {
			t.Fatalf("docker: %v", err)
		}
		t.Skipf("docker unavailable: %v", err)
	}
	t.Cleanup(c.Close)
	return c
}

var pulls sync.Map // ref -> *pullOnce

type pullOnce struct {
	once sync.Once
	err  error
}

func pull(t *testing.T, e *Engine, ref string) {
	t.Helper()
	p, _ := pulls.LoadOrStore(ref, &pullOnce{})
	po := p.(*pullOnce)
	po.once.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		po.err = e.Pull(ctx, ref)
	})
	if po.err != nil {
		t.Fatalf("pull %s: %v", ref, po.err)
	}
}

func randID(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

type registry struct {
	mu  sync.Mutex
	ids map[string]bool
}

func (r *registry) add(id string) { r.mu.Lock(); r.ids[id] = true; r.mu.Unlock() }
func (r *registry) has(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ids[id]
}

type fixture struct {
	c    *Client
	e    *Engine
	reg  *registry
	node string
	host domain.HostCgroup
	mgr  cgroup.Manager
	// privileged: the test may change slices (root, or sudo -n); otherwise only Docker's implicit slice exists.
	privileged bool
}

// newFixture: a fresh node id per test, so cleanup (everything labelled with it) can never reach other objects.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	c := requireDocker(t)
	f := &fixture{c: c, reg: &registry{ids: map[string]bool{}}, node: "kit-" + randID(t, 6)}
	e, err := NewEngine(c, f.node, f.reg.has)
	if err != nil {
		t.Fatal(err)
	}
	f.e = e
	if f.host, err = e.Host(t.Context()); err != nil {
		t.Fatal(err)
	}
	systemctl, fs, ok := privilegedHost(t)
	f.privileged = ok
	if f.mgr, err = cgroup.New(f.host, systemctl); err != nil {
		skipUnlessRequired(t, "KINDEV_REQUIRE_CGROUP_LIMITS", "cgroup setup: %v", err)
	}
	if cf, isFS := f.mgr.(*cgroup.Cgroupfs); isFS {
		cf.FS = fs
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		sel := map[string]string{domain.LabelOwner: f.node}
		cs, _ := c.ListContainers(ctx, sel)
		for _, x := range cs {
			_ = c.RemoveContainer(ctx, x.ID)
		}
		ns, _ := c.ListNetworks(ctx, sel)
		for _, n := range ns {
			_ = c.RemoveNetwork(ctx, n.ID)
		}
		vs, _ := c.ListVolumes(ctx, sel)
		for _, v := range vs {
			_ = c.RemoveVolume(ctx, v.Name)
		}
	})
	return f
}

// privilegedHost returns how the test may manage slices: as root directly, else through `sudo -n` (CI). Without
// either, slice limits cannot be set and the limit tests skip, unless KINDEV_REQUIRE_CGROUP_LIMITS=1 (CI).
func privilegedHost(t *testing.T) (cgroup.Systemctl, cgroup.FS, bool) {
	t.Helper()
	if os.Geteuid() == 0 {
		return cgroup.ExecSystemctl("systemctl"), cgroup.OSFS{}, true
	}
	if exec.CommandContext(t.Context(), "sudo", "-n", "true").Run() == nil {
		return cgroup.ExecSystemctl("sudo", "-n", "systemctl"), sudoFS{}, true
	}
	deny := func(context.Context, ...string) error { return errors.New("not privileged") }
	return deny, sudoFS{}, false
}

// dropSliceLater removes the runner's containers, then its slice, when the test ends (before the fixture's node-wide
// cleanup, which runs last).
func (f *fixture) dropSliceLater(t *testing.T, id string) {
	t.Helper()
	if !f.privileged {
		return
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		_ = f.e.Remove(ctx, id, true)
		if err := f.mgr.Remove(ctx, id); err != nil {
			t.Errorf("removing slice %s: %v", id, err)
		}
	})
}

// oomKilled reports a non-zero oom_kill in a memory.events file.
func oomKilled(events string) bool {
	for _, l := range strings.Split(events, "\n") {
		if n, ok := strings.CutPrefix(l, "oom_kill "); ok && n != "0" {
			return true
		}
	}
	return false
}

// skipUnlessRequired skips, or fails when env (set in CI) demands that the test runs.
func skipUnlessRequired(t *testing.T, env, format string, args ...any) {
	t.Helper()
	if os.Getenv(env) == "1" {
		t.Fatalf(format, args...)
	}
	t.Skipf(format, args...)
}

func requirePrivileged(t *testing.T, f *fixture) {
	t.Helper()
	if f.privileged {
		return
	}
	if os.Getenv("KINDEV_REQUIRE_CGROUP_LIMITS") == "1" {
		t.Fatal("slice limits need root or passwordless sudo here")
	}
	t.Skip("slice limits need root or passwordless sudo (CI sets KINDEV_REQUIRE_CGROUP_LIMITS=1)")
}

// sudoFS writes cgroupfs through sudo -n (CI runners with Docker's cgroupfs driver).
type sudoFS struct{}

func (sudoFS) run(args ...string) error {
	out, err := exec.Command("sudo", append([]string{"-n"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%v: %w: %s", args, err, out)
	}
	return nil
}
func (s sudoFS) MkdirAll(p string) error { return s.run("mkdir", "-p", p) }
func (s sudoFS) WriteFile(p, data string) error {
	return s.run("sh", "-c", `printf '%s' "$1" > "$2"`, "sh", data, p)
}
func (s sudoFS) Rmdir(p string) error {
	if _, err := os.Stat(p); os.IsNotExist(err) {
		return nil
	}
	return s.run("rmdir", p)
}

func (f *fixture) runnerSpec(t *testing.T, id, mode string, res domain.Resources) domain.Plan {
	t.Helper()
	img, err := domain.ParseImageRef(itRunnerImage)
	if err != nil {
		t.Fatal(err)
	}
	s := domain.Spec{ID: id, Image: img, Mode: mode, Resources: res, Cmd: []string{"sleep", "infinity"}}
	if mode == domain.ModeDind {
		s.SidecarImage, _ = domain.ParseImageRef(itSidecarImage)
	}
	p, err := domain.NewPlan(domain.Host{Node: f.node, CgroupParent: f.parent(id),
		DindSupported: domain.DindSupported(f.host.Version, f.host.SecurityOptions)}, s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// AC: create/start/stop/remove our own container through the real daemon.
func TestOwnRunnerContainerLifecycle(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	pull(t, f.e, itRunnerImage)
	ctx := t.Context()
	id := "r" + randID(t, 4)
	f.reg.add(id)
	f.dropSliceLater(t, id)
	p := f.runnerSpec(t, id, domain.ModeIsolated, domain.Resources{CPUMillis: 500, MemoryBytes: 512 << 20})
	if err := f.e.Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := f.e.Create(ctx, p); err != nil {
		t.Fatalf("second create is idempotent: %v", err)
	}
	if err := f.e.Start(ctx, p); err != nil {
		t.Fatal(err)
	}
	st, err := f.e.Inspect(ctx, id)
	if err != nil || len(st) != 1 || !st[0].Running || st[0].Role != domain.RoleRunner {
		t.Fatalf("inspect after start = %+v %v", st, err)
	}
	raw, err := f.c.InspectContainer(ctx, st[0].ContainerID)
	if err != nil {
		t.Fatal(err)
	}
	if raw.HostConfig.RestartPolicy.Name != "no" || raw.HostConfig.CgroupParent != f.parent(id) ||
		raw.HostConfig.NanoCPUs != 500_000_000 || raw.HostConfig.Memory != 512<<20 || raw.HostConfig.Privileged ||
		raw.Config.Labels[domain.LabelOwner] != f.node || raw.Config.Labels[domain.LabelRunner] != id {
		t.Fatalf("container config = %+v labels %v", raw.HostConfig, raw.Config.Labels)
	}
	// The runner user owns its work dir; a secret travels only through exec env.
	code, out, err := f.e.Exec(ctx, id, domain.RoleRunner, ExecSpec{Cmd: []string{"sh", "-c",
		`touch "$0/ok" && id -un && printf %s "$TOKEN"`, domain.WorkDir}, Env: []string{"TOKEN=t0k"}}, 1<<10)
	if err != nil || code != 0 || string(out) != "runner\nt0k" {
		t.Fatalf("exec = %d %q %v", code, out, err)
	}
	if _, err := f.e.Stats(ctx, id, domain.RoleRunner); err != nil {
		t.Fatalf("stats: %v", err)
	}
	if _, err := f.e.Logs(ctx, id, domain.RoleRunner, 10, 1<<10); err != nil {
		t.Fatalf("logs: %v", err)
	}
	if err := f.e.Stop(ctx, id, 1); err != nil {
		t.Fatal(err)
	}
	if st, err = f.e.Inspect(ctx, id); err != nil || len(st) != 1 || st[0].Running {
		t.Fatalf("inspect after stop = %+v %v", st, err)
	}
	if err := f.e.Remove(ctx, id, true); err != nil {
		t.Fatal(err)
	}
	inv, err := f.e.Inventory(ctx)
	if err != nil || len(inv) != 0 {
		t.Fatalf("inventory after remove = %+v %v", inv, err)
	}
}

// AC: a container (or volume) with a similar or identical name, the same image, or forged labels of another node
// or an unknown runner is not touched by any operation.
func TestForeignObjectsAreNeverTouched(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	pull(t, f.e, itRunnerImage)
	ctx := t.Context()
	id, clash, volClash, unknown := "r"+randID(t, 4), "c"+randID(t, 4), "v"+randID(t, 4), "u"+randID(t, 4)
	for _, x := range []string{id, clash, volClash} {
		f.reg.add(x)
		f.dropSliceLater(t, x)
	}
	img, _ := domain.ParseImageRef(itRunnerImage)
	var foreign []string
	mk := func(name string, labels map[string]string) {
		cid, err := f.c.CreateContainer(ctx, name, CreateContainer{Image: img.Pinned(), Cmd: []string{"sleep", "infinity"},
			Labels: labels, HostConfig: HostConfig{RestartPolicy: RestartPolicy{Name: "no"}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.c.RemoveContainer(context.Background(), cid) })
		if err := f.c.StartContainer(ctx, cid); err != nil {
			t.Fatal(err)
		}
		foreign = append(foreign, cid)
	}
	mk(domain.ContainerName(id, domain.RoleRunner)+"-x", map[string]string{"app": "neighbour"})
	mk("kit-other-"+randID(t, 4), domain.Labels("other-"+f.node, id, domain.RoleRunner))
	mk("kit-unknown-"+randID(t, 4), domain.Labels(f.node, unknown, domain.RoleRunner))
	mk(domain.ContainerName(clash, domain.RoleRunner), map[string]string{"app": "neighbour"})
	fv := domain.VolumeName(volClash, domain.VolumeWork)
	if _, err := f.c.CreateVolume(ctx, fv, map[string]string{"app": "neighbour"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.c.RemoveVolume(context.Background(), fv) })

	res := domain.Resources{CPUMillis: 500, MemoryBytes: 512 << 20}
	p := f.runnerSpec(t, id, domain.ModeIsolated, res)
	steps := []func() error{
		func() error { return f.e.Create(ctx, p) },
		func() error { return f.e.Start(ctx, p) },
		func() error { return f.e.Stop(ctx, id, 1) },
		func() error { return f.e.Kill(ctx, id) },
		func() error { return f.e.Remove(ctx, id, true) },
	}
	for i, s := range steps {
		if err := s(); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
	if err := f.e.Create(ctx, f.runnerSpec(t, clash, domain.ModeIsolated, res)); !errors.Is(err, ErrForeign) {
		t.Fatalf("create over a foreign container name = %v", err)
	}
	if err := f.e.Remove(ctx, clash, true); err != nil {
		t.Fatalf("cleaning up the clash runner's own objects: %v", err)
	}
	if err := f.e.Create(ctx, f.runnerSpec(t, volClash, domain.ModeIsolated, res)); !errors.Is(err, ErrForeign) {
		t.Fatalf("create over a foreign volume name = %v", err)
	}
	if err := f.e.Remove(ctx, volClash, true); err != nil {
		t.Fatal(err)
	}
	for _, op := range []func() error{
		func() error { return f.e.Stop(ctx, unknown, 1) },
		func() error { return f.e.Kill(ctx, unknown) },
		func() error { return f.e.Remove(ctx, unknown, true) },
	} {
		if err := op(); !errors.Is(err, ErrNotOwned) {
			t.Fatalf("op on an unknown runner = %v", err)
		}
	}
	inv, err := f.e.Inventory(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range inv {
		if o.Known {
			t.Fatalf("left behind: %+v", o)
		}
		if o.RunnerID != unknown {
			t.Fatalf("inventory lists a foreign object: %+v", o)
		}
	}
	for _, cid := range foreign {
		c, err := f.c.InspectContainer(ctx, cid)
		if err != nil || !c.State.Running {
			t.Fatalf("foreign container %s touched: %+v %v", cid, c.State, err)
		}
	}
	if v, err := f.c.InspectVolume(ctx, fv); err != nil || v.Labels["app"] != "neighbour" {
		t.Fatalf("foreign volume touched: %+v %v", v, err)
	}
}

// AC: limits on the runner's slice (cpu.max, memory.max, memory.swap.max) and everything the job starts inside
// dind — containers and BuildKit RUN steps — below that slice; stopping the runner leaves nothing running there.
func TestDindRunnerIsConfinedToItsSlice(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if !domain.DindSupported(f.host.Version, f.host.SecurityOptions) {
		skipUnlessRequired(t, "KINDEV_REQUIRE_CGROUP_LIMITS", "dind unsupported on this host (fails closed)")
	}
	pull(t, f.e, itRunnerImage)
	pull(t, f.e, itSidecarImage)
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Minute)
	defer cancel()
	id := "d" + randID(t, 4)
	f.reg.add(id)
	res := domain.Resources{CPUMillis: 1500, MemoryBytes: 512 << 20, SwapBytes: 0, CPUWeight: 50}
	if f.privileged {
		if err := f.mgr.Apply(ctx, id, res); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer ccancel()
		_ = f.e.Remove(cctx, id, true)
		if f.privileged {
			if err := f.mgr.Remove(cctx, id); err != nil {
				t.Errorf("removing slice: %v", err)
			}
		}
	})
	p := f.runnerSpec(t, id, domain.ModeDind, res)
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

	dir := filepath.Join("/sys/fs/cgroup", f.cgroupPath(id))
	t.Run("slice limits", func(t *testing.T) {
		requirePrivileged(t, f)
		for file, want := range map[string]string{"cpu.max": "150000 100000", "memory.max": "536870912",
			"memory.swap.max": "0", "cpu.weight": "50"} {
			if got := readTrim(t, filepath.Join(dir, file)); got != want {
				t.Errorf("%s = %q, want %q", file, got, want)
			}
		}
		// A new limit applies to the live slice.
		res2 := res
		res2.MemoryBytes = 768 << 20
		if err := f.mgr.Apply(ctx, id, res2); err != nil {
			t.Fatal(err)
		}
		if got := readTrim(t, filepath.Join(dir, "memory.max")); got != "805306368" {
			t.Errorf("memory.max after update = %q", got)
		}
		if err := f.mgr.Apply(ctx, id, res); err != nil {
			t.Fatal(err)
		}
	})

	// Shared work and externals at identical paths: what the runner writes, a job container sees.
	if c, out := sh(`echo hi > /home/runner/_work/probe && docker run --rm -v /home/runner/_work:/w -v /home/runner/externals:/e ` +
		itBusybox + ` sh -c 'cat /w/probe && ls /e | grep -c node'`); c != 0 || out != "hi\n2\n" {
		t.Fatalf("shared paths: %d %q", c, out)
	}
	marker := strconv.Itoa(400000 + int(time.Now().UnixNano()%100000))
	if c, out := sh("docker run -d --name nested " + itBusybox + " sleep " + marker + "1"); c != 0 {
		t.Fatalf("nested container: %q", out)
	}
	if c, out := sh(`mkdir -p /home/runner/_work/b && printf 'FROM ` + itBusybox + `\nRUN sleep ` + marker + `2\n' > /home/runner/_work/b/Dockerfile && ` +
		`(docker build /home/runner/_work/b > /home/runner/_work/b/log 2>&1 &)`); c != 0 {
		t.Fatalf("build: %q", out)
	}
	// Every job process is a descendant of the sidecar's cgroup, and (privileged) of the runner's slice.
	sidecar := f.containerCgroup(t, id, domain.RoleDind) + "/"
	slice := f.cgroupPath(id) + "/"
	if f.privileged && !strings.HasPrefix(sidecar, slice) {
		t.Fatalf("sidecar in %q, outside %q", sidecar, slice)
	}
	for _, m := range []string{"sleep " + marker + "1", "sleep " + marker + "2"} {
		var cg string
		waitFor(t, ctx, m, func() bool { cg = cgroupOf(m); return cg != "" })
		if !strings.HasPrefix(cg, sidecar) || (f.privileged && !strings.HasPrefix(cg, slice)) {
			t.Fatalf("%q runs in %q, outside %q / %q", m, cg, sidecar, slice)
		}
	}

	evDir := filepath.Join("/sys/fs/cgroup", sidecar) // memory.events count the whole subtree
	if f.privileged {
		evDir = dir
	}
	t.Run("memory limit enforced", func(t *testing.T) {
		c, out := sh("docker run --rm " + itBusybox + " sh -c 'head -c 1200m /dev/zero | tail'")
		if c == 0 {
			t.Fatalf("a 1.2 GB allocation succeeded under a 512 MiB limit: %q", out)
		}
		if ev := readTrim(t, filepath.Join(evDir, "memory.events")); !oomKilled(ev) {
			t.Fatalf("no OOM kill recorded in the runner's slice: %q", ev)
		}
	})

	if err := f.e.Stop(ctx, id, 5); err != nil {
		t.Fatal(err)
	}
	emptied := filepath.Join("/sys/fs/cgroup", sidecar)
	if f.privileged {
		emptied = dir
	}
	waitFor(t, ctx, "runner cgroup empty", func() bool { return cgroupOf("sleep "+marker) == "" && procsUnder(emptied) == 0 })
}

// parent is the runner's slice when the test may manage (and so remove) it. Unprivileged, a slice Docker creates
// implicitly would stay active until reboot, so the containers go to the daemon's usual parent instead.
func (f *fixture) parent(id string) string {
	switch {
	case f.privileged:
		return f.mgr.Parent(id)
	case f.host.Driver == domain.CgroupDriverCgroupfs:
		return "/docker"
	}
	return "system.slice"
}

// cgroupPath is the runner slice's cgroup (relative to the cgroup v2 mount).
func (f *fixture) cgroupPath(id string) string {
	if f.host.Driver == domain.CgroupDriverCgroupfs {
		return domain.CgroupfsParent(id)
	}
	return domain.SliceCgroupPath(id)
}

// containerCgroup is a container's own cgroup, from its init process (dind moves itself into <cgroup>/init).
func (f *fixture) containerCgroup(t *testing.T, id, role string) string {
	t.Helper()
	st, err := f.e.Inspect(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range st {
		if s.Role != role {
			continue
		}
		raw, err := f.c.InspectContainer(t.Context(), s.ContainerID)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", raw.State.Pid))
		if err != nil {
			t.Fatal(err)
		}
		p, _ := strings.CutPrefix(strings.TrimSpace(string(b)), "0::")
		return strings.TrimSuffix(p, "/init")
	}
	t.Fatalf("no %s container", role)
	return ""
}

func readTrim(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(b))
}

// cgroupOf returns the cgroup v2 path of the first host process whose command line contains marker.
func cgroupOf(marker string) string {
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		cmd, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil || !strings.Contains(strings.ReplaceAll(string(cmd), "\x00", " "), marker) {
			continue
		}
		cg, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cgroup"))
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(cg), "\n") {
			if p, ok := strings.CutPrefix(l, "0::"); ok {
				return p
			}
		}
	}
	return ""
}

// procsUnder counts processes in dir's cgroup subtree.
func procsUnder(dir string) int {
	n := 0
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == "cgroup.procs" {
			b, _ := os.ReadFile(p)
			n += len(strings.Fields(string(b)))
		}
		return nil
	})
	return n
}

func waitFor(t *testing.T, ctx context.Context, what string, ok func() bool) {
	t.Helper()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(3 * time.Minute)
	for !ok() {
		select {
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %v", what, ctx.Err())
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		case <-tick.C:
		}
	}
}

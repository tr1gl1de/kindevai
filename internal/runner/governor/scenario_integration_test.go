//go:build integration && linux

package governor_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/governor/adapters/journal"
	"github.com/tr1gl1de/kindevai/internal/runner/governor/app"
	"github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/adapters/procfs"
	hmapp "github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/app"
	dockerad "github.com/tr1gl1de/kindevai/internal/runner/workloads/adapters/docker"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/adapters/statefile"
	wapp "github.com/tr1gl1de/kindevai/internal/runner/workloads/app"
	wdomain "github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// The node-side end-to-end scenario of KIN-A-30 §18 (KIN-221) on the real Docker daemon and the real /proc: the
// workload manager, the Resource Governor and the host metrics collector wired as `ai-runner run --ci-workloads`
// wires them, with a fake Control Plane (tokens, labels; switched off on purpose) and GitHub faked inside the real
// runner image (the registration writes a .runner file, the listener is `sleep infinity`).
//
// deploy two runners → stop one by hand → Control Plane down → controlled memory load → automatic suspend → agent
// restart during the suspension → load gone → automatic recovery (the manual stop is kept) → power loss and boot
// (stabilisation, then start) → Control Plane back → remove → redeploy without duplicates. A third-party container
// and an AI-agent session process run on the node the whole time and are never touched.

const scenarioRunnerImage = "ghcr.io/actions/actions-runner:2.339.0@sha256:10b27a808cadac719f97ba54e0aad3f97de2809fae33a9d7c0e7173147952359"

// scenarioCP is the Control Plane as the agent sees it: tokens and label changes, or unavailable.
type scenarioCP struct {
	mu     sync.Mutex
	down   bool
	tokens []string
	n      int
}

func (c *scenarioCP) Token(_ context.Context, _, kind string) (protocol.WorkloadsToken, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down {
		return protocol.WorkloadsToken{}, wapp.ErrUnavailable
	}
	c.n++
	c.tokens = append(c.tokens, kind)
	return protocol.WorkloadsToken{RequestID: "r", Token: fmt.Sprintf("AAAA%d", c.n), ExpiresAt: 1}, nil
}

func (c *scenarioCP) Labels(context.Context, string, string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down {
		return wapp.ErrUnavailable
	}
	return nil
}

func (c *scenarioCP) Logs(context.Context, protocol.WorkloadsLogs) error { return nil }

func (c *scenarioCP) setDown(down bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.down = down
}

func (c *scenarioCP) tokenKinds() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.tokens)
}

// scenarioRegister stands in for config.sh: it needs the token in its environment and writes the registration.
func scenarioRegister(r wdomain.Registration) ([]string, error) {
	if _, err := wdomain.RegisterCmd(r); err != nil {
		return nil, err
	}
	script := `set -e
[ -n "$` + wdomain.TokenEnvName + `" ] || { echo "no token" >&2; exit 3; }
cd ` + wdomain.RunnerHome + `
printf '{"agentId": %d, "agentName": "%s"}' "$(( (RANDOM << 15) + RANDOM + 1 ))" "$1" > .runner
echo secret > .credentials; echo secret > .credentials_rsaparams
install -m 0600 .runner .credentials .credentials_rsaparams ` + wdomain.ConfigDir + `/`
	return []string{"bash", "-c", script, "fake-config", r.Name}, nil
}

var scenarioUnregister = []string{"bash", "-c", `set -e
[ -n "$` + wdomain.TokenEnvName + `" ] || exit 3
rm -f ` + wdomain.ConfigDir + `/.runner ` + wdomain.ConfigDir + `/.credentials ` + wdomain.ConfigDir + `/.credentials_rsaparams`,
	"fake-unregister"}

// noSlices lets Docker create the runner slices implicitly (no root needed); limits are KIN-212's tests.
type noSlices struct{}

func (noSlices) Parent(id string) string                                { return wdomain.SliceUnit(id) }
func (noSlices) Apply(context.Context, string, wdomain.Resources) error { return nil }
func (noSlices) Budget(context.Context, int64, int64) error             { return nil }
func (noSlices) Remove(context.Context, string) error                   { return nil }

type node struct {
	client *dockerad.Client
	id     string
	state  string
	cp     *scenarioCP
	boot   string
}

// agent starts the agent's workload manager on the node's state file (a new one per agent start).
func (n *node) agent(t *testing.T) *wapp.Manager {
	t.Helper()
	boot := n.boot
	m := &wapp.Manager{Node: n.id, Slices: noSlices{}, Store: statefile.File{Path: n.state}, CP: n.cp,
		RunProgram: []string{"sleep", "infinity"}, Register: scenarioRegister, Unregister: scenarioUnregister,
		DrainPoll: 300 * time.Millisecond, BootID: func() string { return boot }, BootSettle: 4 * time.Second}
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	engine, err := dockerad.NewEngine(n.client, n.id, m.Known)
	if err != nil {
		t.Fatal(err)
	}
	m.Engine = dockerad.Port{Engine: engine}
	return m
}

func (n *node) containers(t *testing.T, runner string) []dockerad.ContainerSummary {
	t.Helper()
	cs, err := n.client.ListContainers(t.Context(), map[string]string{wdomain.LabelOwner: n.id, wdomain.LabelRunner: runner})
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func (n *node) volumes(t *testing.T, runner string) int {
	t.Helper()
	vs, err := n.client.ListVolumes(t.Context(), map[string]string{wdomain.LabelOwner: n.id, wdomain.LabelRunner: runner})
	if err != nil {
		t.Fatal(err)
	}
	return len(vs)
}

func status(t *testing.T, m *wapp.Manager, id string) protocol.WorkloadRunnerStatus {
	t.Helper()
	s, _ := m.Status(t.Context())
	if err := s.Validate(); err != nil {
		t.Fatalf("status: %v", err)
	}
	for _, r := range s.Runners {
		if r.ID == id {
			return r
		}
	}
	return protocol.WorkloadRunnerStatus{}
}

// thirdParty is what else runs on the node and must survive everything: a container of another application
// (restart policy unless-stopped) and an AI-agent session process of the agent.
type thirdParty struct {
	name    string
	started string
	proc    *exec.Cmd
}

func startThirdParty(t *testing.T, ctx context.Context, tag string) *thirdParty {
	t.Helper()
	tp := &thirdParty{name: "kdv-e2e-thirdparty-" + tag}
	t.Cleanup(func() { _, _ = docker(context.Background(), "rm", "-f", tp.name) })
	if out, err := docker(ctx, "run", "-d", "--name", tp.name, "--restart", "unless-stopped",
		"--label", "com.example.app=billing", "--label", "kindevai.test=e2e", "--memory", "32m",
		stressImage, "sleep", "3600"); err != nil {
		t.Fatalf("third-party container: %v: %s", err, out)
	}
	out, err := docker(ctx, "inspect", "-f", "{{.State.StartedAt}}", tp.name)
	if err != nil {
		t.Fatalf("inspect: %v: %s", err, out)
	}
	tp.started = out
	tp.proc = exec.Command("sleep", "3600") // an AI CLI session the agent runs outside the CI workloads
	tp.proc.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := tp.proc.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-tp.proc.Process.Pid, syscall.SIGKILL)
		_ = tp.proc.Wait()
	})
	return tp
}

// untouched fails unless the third-party container runs since the start, never restarted, and the AI session lives.
func (tp *thirdParty) untouched(t *testing.T, when string) {
	t.Helper()
	out, err := docker(t.Context(), "inspect", "-f", "{{.State.Running}} {{.State.StartedAt}} {{.RestartCount}}", tp.name)
	if err != nil || out != "true "+tp.started+" 0" {
		t.Fatalf("%s: the third-party container was touched: %q (started %s): %v", when, out, tp.started, err)
	}
	if err := tp.proc.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("%s: the AI-agent session process is gone: %v", when, err)
	}
}

// Not parallel: it puts the whole host under memory pressure, as TestGovernorSuspendsUnderRealLoad… does; the
// two must not overlap (a parallel test of this package only starts after this one ended).
func TestNodeEndToEndScenarioKeepsThirdPartyWorkloads(t *testing.T) { //nolint:paralleltest // host-wide memory load
	ctx := t.Context()
	if out, err := docker(ctx, "info", "--format", "{{.ServerVersion}}"); err != nil {
		if os.Getenv("KINDEV_REQUIRE_DOCKER") == "1" {
			t.Fatalf("docker: %v: %s", err, out)
		}
		t.Skipf("docker unavailable: %v", err)
	}
	for _, img := range []string{stressImage, scenarioRunnerImage} {
		if out, err := docker(ctx, "pull", "-q", img); err != nil {
			t.Fatalf("pull %s: %v: %s", img, err, out)
		}
	}
	sock := "/var/run/docker.sock"
	if h, ok := strings.CutPrefix(os.Getenv("DOCKER_HOST"), "unix://"); ok {
		sock = h
	}
	client, err := dockerad.Dial(ctx, sock)
	if err != nil {
		t.Fatalf("docker: %v", err)
	}
	var b [5]byte
	_, _ = rand.Read(b[:])
	tag := hex.EncodeToString(b[:])
	n := &node{client: client, id: "kit-" + tag, state: filepath.Join(t.TempDir(), "workloads", "state.json"),
		cp: &scenarioCP{}, boot: "boot-1"}
	t.Cleanup(func() { // everything labelled with this node id
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		engine, _ := dockerad.NewEngine(client, n.id, func(string) bool { return true })
		objs, _ := engine.Inventory(ctx)
		for _, o := range objs {
			_ = engine.Remove(ctx, o.RunnerID, true)
		}
		client.Close()
	})
	tp := startThirdParty(t, ctx, tag)

	metrics := &hmapp.Collector{Source: procfs.New(), Interval: 500 * time.Millisecond}
	mctx, stop := context.WithCancel(ctx)
	var wg sync.WaitGroup
	t.Cleanup(func() { stop(); wg.Wait() })
	wg.Go(func() { _ = metrics.Run(mctx) })
	var base int64
	var last time.Time
	for k := 0; k < 4; k++ {
		waitFor(t, "a sample", 10*time.Second, func() bool {
			s, ok := metrics.Latest()
			return ok && s.Memory != nil && s.At.After(last)
		})
		s, _ := metrics.Latest()
		last = s.At
		if base == 0 || s.Memory.Available < base {
			base = s.Memory.Available
		}
	}
	if base < 4<<30 {
		t.Skipf("not enough free memory for a controlled load (%d MiB available)", base>>20)
	}
	fill := min(int64(3)<<30, base/3)
	policy := protocol.ResourcePolicy{Enabled: true, CheckIntervalSec: 1, CooldownSec: 1, AutoSuspend: true,
		AutoResume: true, Suspend: protocol.SuspendThresholds{MinAvailableMemoryBytes: base - fill/2, SustainedSec: 2},
		Recovery: protocol.RecoveryThresholds{SustainedSec: 2, StartupIntervalSec: 1}}
	spec := func(id string) protocol.WorkloadRunner {
		return protocol.WorkloadRunner{ID: id, Name: "kdv-e2e-" + id, Repository: protocol.WorkloadRepository{ID: 7,
			FullName: "acme/private-app"}, Labels: []string{"self-hosted", "kindevai"}, Image: scenarioRunnerImage,
			DockerMode: protocol.DockerModeIsolated, Desired: protocol.DesiredEnabled, Priority: 50,
			Resources: protocol.WorkloadResources{CPUMillis: 1000, MemoryBytes: 1 << 30}}
	}
	manual, auto := "man"+tag, "gov"+tag
	apply := func(m *wapp.Manager, gen int64, rs ...protocol.WorkloadRunner) {
		t.Helper()
		a := protocol.WorkloadsApply{Generation: gen, Policy: policy, Runners: rs}
		if err := a.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := m.Apply(ctx, a); err != nil {
			t.Fatal(err)
		}
		m.Reconcile(ctx)
		m.Wait()
	}
	running := func(id string) bool {
		cs := n.containers(t, id)
		return len(cs) == 1 && cs[0].State == "running"
	}

	// E5/E15: deploy two runners of a private repository; the same apply again creates nothing new.
	m := n.agent(t)
	apply(m, 1, spec(manual), spec(auto))
	for _, id := range []string{manual, auto} {
		if r := status(t, m, id); r.Actual != protocol.ActualIdle || r.GitHubRunnerID == 0 || !running(id) {
			t.Fatalf("after deploy %s: %+v", id, r)
		}
	}
	apply(m, 1, spec(manual), spec(auto))
	if len(n.containers(t, manual)) != 1 || len(n.containers(t, auto)) != 1 {
		t.Fatal("a repeated apply duplicated a runner")
	}
	tp.untouched(t, "after deploy")

	// E7: the Owner stops one runner by hand.
	if err := m.Action(ctx, protocol.WorkloadsAction{ActionID: "stop-" + tag, RunnerID: manual, Op: protocol.OpStop}); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if r := status(t, m, manual); r.Actual != protocol.ActualDisabled || r.Reason != protocol.ReasonManual || running(manual) {
		t.Fatalf("after the manual stop: %+v", r)
	}

	// E13: the Control Plane goes away for the rest of the load part; the governor needs nothing from it.
	n.cp.setDown(true)
	jpath := filepath.Join(filepath.Dir(n.state), "governor-decisions.jsonl")
	gov := &app.Governor{Node: n.id, Metrics: metrics, Workloads: m, Journal: &journal.File{Path: jpath}}
	step := func(what string, timeout time.Duration, ok func() bool) {
		t.Helper()
		waitFor(t, what, timeout, func() bool {
			gov.Tick(ctx)
			m.Reconcile(ctx)
			m.Wait()
			return ok()
		})
	}
	calm := time.Now().Add(3 * time.Second)
	step("a calm period", 10*time.Second, func() bool { return time.Now().After(calm) })
	if r := status(t, m, auto); r.Actual != protocol.ActualIdle {
		t.Fatalf("acted without load: %+v", r)
	}

	// E8/E9: controlled memory load; the enabled runner is suspended with the reason, the manual one stays off.
	load := "kdv-e2e-load-" + tag
	t.Cleanup(func() { _, _ = docker(context.Background(), "rm", "-f", load) })
	mib := fill >> 20
	if out, err := docker(ctx, "run", "-d", "--rm", "--name", load, "--label", "kindevai.test=e2e",
		fmt.Sprintf("--shm-size=%dm", mib+16), stressImage, "sh", "-c",
		fmt.Sprintf("dd if=/dev/zero of=/dev/shm/fill bs=1M count=%d && sleep 600", mib)); err != nil {
		t.Fatalf("load: %v: %s", err, out)
	}
	step("the automatic suspend", 90*time.Second, func() bool {
		r := status(t, m, auto)
		return r.Actual == protocol.ActualSuspended && r.Reason == protocol.ReasonMemoryPressure && !running(auto)
	})
	if r := status(t, m, manual); r.Actual != protocol.ActualDisabled || r.Reason != protocol.ReasonManual {
		t.Fatalf("the governor touched the manual stop: %+v", r)
	}
	tp.untouched(t, "under load")

	// I11/E13: the agent restarts during the suspension, the Control Plane still away: state and holds come
	// from the state file, nothing is started under load.
	m = n.agent(t)
	gov = &app.Governor{Node: n.id, Metrics: metrics, Workloads: m, Journal: &journal.File{Path: jpath}}
	if m.Generation() != 1 || !m.Known(auto) || !m.Known(manual) {
		t.Fatal("the agent restart lost the desired state")
	}
	still := time.Now().Add(3 * time.Second)
	step("the load to persist", 10*time.Second, func() bool { return time.Now().After(still) })
	if r := status(t, m, auto); r.Actual != protocol.ActualSuspended || running(auto) {
		t.Fatalf("started under load after the agent restart: %+v", r)
	}

	// E10/E11: the load ends; the governor resumes the runner it suspended and only that one (A17).
	if out, err := docker(ctx, "rm", "-f", load); err != nil {
		t.Fatalf("removing the load: %v: %s", err, out)
	}
	step("the automatic recovery", 90*time.Second, func() bool {
		return status(t, m, auto).Actual == protocol.ActualIdle && running(auto)
	})
	if r := status(t, m, manual); r.Actual != protocol.ActualDisabled || r.Reason != protocol.ReasonManual || running(manual) {
		t.Fatalf("the manual stop was undone by the recovery: %+v", r)
	}
	raw, err := os.ReadFile(jpath)
	if err != nil {
		t.Fatal(err)
	}
	if j := string(raw); !strings.Contains(j, `"action":"suspend"`) || !strings.Contains(j, `"action":"resume"`) ||
		strings.Contains(j, manual) {
		t.Fatalf("decision journal = %s", j)
	}
	if k := n.cp.tokenKinds(); len(k) != 2 {
		t.Fatalf("tokens asked while the Control Plane was away: %v", k)
	}
	tp.untouched(t, "after the recovery")

	// E12 (simulated): power loss — the runner containers die with the host — and a boot. The agent waits for the
	// stabilisation period, then starts the runner; the manual stop survives; the third-party container (restart
	// policy unless-stopped, not killed here: a real reboot is in the manual checklist) keeps running.
	if out, err := docker(ctx, "kill", n.containers(t, auto)[0].ID); err != nil {
		t.Fatalf("kill: %v: %s", err, out)
	}
	n.boot = "boot-2"
	m = n.agent(t)
	gov = &app.Governor{Node: n.id, Metrics: metrics, Workloads: m, Journal: &journal.File{Path: jpath}}
	booted := time.Now()
	gov.Tick(ctx)
	m.Reconcile(ctx)
	m.Wait()
	if running(auto) && time.Since(booted) < 4*time.Second {
		t.Fatal("a runner started before the boot stabilisation period ended")
	}
	step("the start after the boot", 60*time.Second, func() bool { return running(auto) })
	if time.Since(booted) < 4*time.Second {
		t.Fatalf("started %s after the boot, before the stabilisation period", time.Since(booted))
	}
	if r := status(t, m, manual); r.Actual != protocol.ActualDisabled || r.Reason != protocol.ReasonManual || running(manual) {
		t.Fatalf("the manual stop did not survive the boot: %+v", r)
	}

	// E14: the Control Plane is back; the governed runner is removed: containers, volumes, registration go.
	n.cp.setDown(false)
	gone := spec(auto)
	gone.Desired = protocol.DesiredRemoved
	apply(m, 2, spec(manual), gone)
	if len(n.containers(t, auto)) != 0 || n.volumes(t, auto) != 0 || m.Known(auto) {
		t.Fatalf("left after the removal: %d containers, %d volumes", len(n.containers(t, auto)), n.volumes(t, auto))
	}
	if k := n.cp.tokenKinds(); !slices.Equal(k, []string{protocol.TokenRegistration, protocol.TokenRegistration, protocol.TokenRemove}) {
		t.Fatalf("tokens = %v", k)
	}
	tp.untouched(t, "after the removal")

	// E15: redeploy under the same id; repeated applies and reconcile passes make no duplicates.
	apply(m, 3, spec(manual), spec(auto))
	apply(m, 3, spec(manual), spec(auto))
	m.Reconcile(ctx)
	m.Wait()
	if cs := n.containers(t, auto); len(cs) != 1 || cs[0].State != "running" {
		t.Fatalf("redeploy: %+v", cs)
	}
	if r := status(t, m, auto); r.Actual != protocol.ActualIdle || r.GitHubRunnerID == 0 {
		t.Fatalf("after the redeploy: %+v", r)
	}
	if len(n.containers(t, manual)) != 1 || running(manual) {
		t.Fatal("the redeploy touched the manually stopped runner")
	}
	tp.untouched(t, "at the end")
}

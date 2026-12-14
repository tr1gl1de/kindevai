//go:build integration && linux

// Package workloads_test runs the workload manager (KIN-213) against a real Docker daemon and a fake Control Plane:
// deploy, redeploy without duplicates, stop keeping the registration, remove deleting container and registration,
// an agent restart restoring its state from the file without the Control Plane, and the drain.
//
// GitHub is faked inside the real runner image: the registration commands write a .runner file (the token must
// arrive in config.sh's environment), and the listener is `sleep infinity`; a job is a process named Runner.Worker.
package workloads_test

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
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/adapters/cgroup"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/adapters/docker"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/adapters/statefile"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

const itRunnerImage = "ghcr.io/actions/actions-runner:2.339.0@sha256:10b27a808cadac719f97ba54e0aad3f97de2809fae33a9d7c0e7173147952359"

// fakeRegister stands in for config.sh: it needs the token in the environment and writes the registration files.
func fakeRegister(r domain.Registration) ([]string, error) {
	if _, err := domain.RegisterCmd(r); err != nil { // the real command's checks
		return nil, err
	}
	script := `set -e
[ -n "$` + domain.TokenEnvName + `" ] || { echo "no token" >&2; exit 3; }
cd ` + domain.RunnerHome + `
for f in .runner .credentials .credentials_rsaparams; do rm -f "$f"; done
printf '{"agentId": %d, "agentName": "%s"}' "$(( (RANDOM << 15) + RANDOM + 1 ))" "$1" > .runner
echo secret > .credentials; echo secret > .credentials_rsaparams
install -m 0600 .runner .credentials .credentials_rsaparams ` + domain.ConfigDir + `/`
	return []string{"bash", "-c", script, "fake-config", r.Name}, nil
}

var fakeUnregister = []string{"bash", "-c", `set -e
[ -n "$` + domain.TokenEnvName + `" ] || exit 3
rm -f ` + domain.ConfigDir + `/.runner ` + domain.ConfigDir + `/.credentials ` + domain.ConfigDir + `/.credentials_rsaparams`,
	"fake-unregister"}

// fakeCP is the Control Plane: tokens and label changes, or unavailable.
type fakeCP struct {
	mu     sync.Mutex
	down   bool
	tokens []string
	labels []string
	n      int
}

func (c *fakeCP) Token(_ context.Context, _, kind string) (protocol.WorkloadsToken, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down {
		return protocol.WorkloadsToken{}, app.ErrUnavailable
	}
	c.n++
	c.tokens = append(c.tokens, kind)
	return protocol.WorkloadsToken{RequestID: "r", Token: fmt.Sprintf("AAAA%d", c.n), ExpiresAt: 1}, nil
}

func (c *fakeCP) Labels(_ context.Context, _, op string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down {
		return app.ErrUnavailable
	}
	c.labels = append(c.labels, op)
	return nil
}

func (c *fakeCP) Logs(context.Context, protocol.WorkloadsLogs) error { return nil }

func (c *fakeCP) tokenKinds() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.tokens)
}

// noSlices lets Docker create the runner's slice implicitly (no root needed); limits are KIN-212's tests.
type noSlices struct{}

func (noSlices) Parent(id string) string                               { return domain.SliceUnit(id) }
func (noSlices) Apply(context.Context, string, domain.Resources) error { return nil }
func (noSlices) Budget(context.Context, int64, int64) error            { return nil }
func (noSlices) Remove(context.Context, string) error                  { return nil }

type env struct {
	client *docker.Client
	node   string
	state  string
	cp     *fakeCP
	slices app.Slices
}

func randID(t *testing.T) string {
	t.Helper()
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func newEnv(t *testing.T) *env {
	t.Helper()
	sock := "/var/run/docker.sock"
	if h, ok := strings.CutPrefix(os.Getenv("DOCKER_HOST"), "unix://"); ok {
		sock = h
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c, err := docker.Dial(ctx, sock)
	if err != nil {
		if os.Getenv("KINDEV_REQUIRE_DOCKER") == "1" {
			t.Fatalf("docker: %v", err)
		}
		t.Skipf("docker unavailable: %v", err)
	}
	e := &env{client: c, node: "kit-" + randID(t), state: filepath.Join(t.TempDir(), "workloads", "state.json"),
		cp: &fakeCP{}, slices: noSlices{}}
	if os.Geteuid() == 0 || exec.CommandContext(t.Context(), "sudo", "-n", "true").Run() == nil {
		prefix := []string{"sudo", "-n", "systemctl"}
		if os.Geteuid() == 0 {
			prefix = prefix[2:]
		}
		if info, err := c.Info(ctx); err == nil && info.CgroupDriver == domain.CgroupDriverSystemd {
			if m, err := cgroup.New(domain.HostCgroup{Driver: info.CgroupDriver, Version: info.CgroupVersion},
				cgroup.ExecSystemctl(prefix...)); err == nil {
				e.slices = m // real slices, removed by the manager
			}
		}
	}
	t.Cleanup(func() { // everything labelled with this test's node id
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		engine, _ := docker.NewEngine(c, e.node, func(string) bool { return true })
		objs, _ := engine.Inventory(ctx)
		for _, o := range objs {
			_ = engine.Remove(ctx, o.RunnerID, true)
			_ = e.slices.Remove(ctx, o.RunnerID)
		}
		c.Close()
	})
	return e
}

// manager opens a manager on the env's state file (a new one per agent start).
func (e *env) manager(t *testing.T) *app.Manager {
	t.Helper()
	m := &app.Manager{Node: e.node, Slices: e.slices, Store: statefile.File{Path: e.state}, CP: e.cp,
		RunProgram: []string{"sleep", "infinity"}, Register: fakeRegister, Unregister: fakeUnregister,
		DrainPoll: 300 * time.Millisecond}
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	engine, err := docker.NewEngine(e.client, e.node, m.Known)
	if err != nil {
		t.Fatal(err)
	}
	m.Engine = docker.Port{Engine: engine}
	return m
}

func spec(id string) protocol.WorkloadRunner {
	return protocol.WorkloadRunner{ID: id, Name: "kdv-it-" + id, Repository: protocol.WorkloadRepository{ID: 7, FullName: "acme/app"},
		Labels: []string{"linux", "kindevai"}, Image: itRunnerImage, DockerMode: protocol.DockerModeIsolated,
		Desired: protocol.DesiredEnabled, Resources: protocol.WorkloadResources{CPUMillis: 1000, MemoryBytes: 1 << 30}}
}

func reconcile(t *testing.T, m *app.Manager) {
	t.Helper()
	m.Reconcile(t.Context())
	m.Wait()
}

func runner(t *testing.T, m *app.Manager, id string) protocol.WorkloadRunnerStatus {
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

func apply(t *testing.T, m *app.Manager, gen int64, rs ...protocol.WorkloadRunner) {
	t.Helper()
	if err := m.Apply(t.Context(), protocol.WorkloadsApply{Generation: gen, Runners: rs}); err != nil {
		t.Fatal(err)
	}
	reconcile(t, m)
}

// action performs op and returns its result; the decisions stay for the next status.
func action(t *testing.T, m *app.Manager, actionID, id, op string) protocol.WorkloadActionResult {
	t.Helper()
	if err := m.Action(t.Context(), protocol.WorkloadsAction{ActionID: actionID, RunnerID: id, Op: op}); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	s, _ := m.Status(t.Context())
	for _, a := range s.Actions {
		if a.ActionID == actionID {
			return a
		}
	}
	t.Fatalf("no result for %s", actionID)
	return protocol.WorkloadActionResult{}
}

// containers lists the node's containers of the runner (all states).
func (e *env) containers(t *testing.T, id string) []docker.ContainerSummary {
	t.Helper()
	cs, err := e.client.ListContainers(t.Context(), map[string]string{domain.LabelOwner: e.node, domain.LabelRunner: id})
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func (e *env) volumes(t *testing.T, id string) []docker.Volume {
	t.Helper()
	vs, err := e.client.ListVolumes(t.Context(), map[string]string{domain.LabelOwner: e.node, domain.LabelRunner: id})
	if err != nil {
		t.Fatal(err)
	}
	return vs
}

func TestDeployRedeployStopStartRemove(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.manager(t)
	id := "it" + randID(t)
	apply(t, m, 1, spec(id))
	r := runner(t, m, id)
	if r.Actual != protocol.ActualIdle || r.GitHubRunnerID == 0 {
		t.Fatalf("after deploy: %+v", r)
	}
	cs := e.containers(t, id)
	if len(cs) != 1 {
		t.Fatalf("containers = %+v", cs)
	}
	got, err := e.client.InspectContainer(t.Context(), cs[0].ID)
	if err != nil || got.HostConfig.RestartPolicy.Name != "no" || !got.State.Running {
		t.Fatalf("restart policy %+v running %v: %v", got.HostConfig.RestartPolicy, got.State.Running, err)
	}
	// Redeploy: the same apply again and more reconcile passes create nothing new.
	apply(t, m, 1, spec(id))
	reconcile(t, m)
	if cs2 := e.containers(t, id); len(cs2) != 1 || cs2[0].ID != cs[0].ID {
		t.Fatalf("redeploy duplicated: %+v", cs2)
	}
	if k := e.cp.tokenKinds(); !slices.Equal(k, []string{protocol.TokenRegistration}) {
		t.Fatalf("tokens = %v", k)
	}
	// Stop keeps container, volumes and registration; start brings the same registration back without a token.
	if a := action(t, m, "stop1", id, protocol.OpStop); a.Result != protocol.ActionDone {
		t.Fatalf("stop = %+v", a)
	}
	if r := runner(t, m, id); r.Actual != protocol.ActualDisabled {
		t.Fatalf("after stop: %+v", r)
	}
	if cs := e.containers(t, id); len(cs) != 1 || cs[0].State == "running" {
		t.Fatalf("after stop: %+v", cs)
	}
	if a := action(t, m, "start1", id, protocol.OpStart); a.Result != protocol.ActionDone {
		t.Fatalf("start = %+v", a)
	}
	if r2 := runner(t, m, id); r2.Actual != protocol.ActualIdle || r2.GitHubRunnerID != r.GitHubRunnerID {
		t.Fatalf("after start: %+v (was %d)", r2, r.GitHubRunnerID)
	}
	if k := e.cp.tokenKinds(); len(k) != 1 {
		t.Fatalf("start asked for a token: %v", k)
	}
	// Remove: container, volumes and the registration go.
	gone := spec(id)
	gone.Desired = protocol.DesiredRemoved
	apply(t, m, 2, gone)
	if cs := e.containers(t, id); len(cs) != 0 {
		t.Fatalf("containers left: %+v", cs)
	}
	if vs := e.volumes(t, id); len(vs) != 0 {
		t.Fatalf("volumes left: %+v", vs)
	}
	if k := e.cp.tokenKinds(); !slices.Equal(k, []string{protocol.TokenRegistration, protocol.TokenRemove}) {
		t.Fatalf("tokens = %v", k)
	}
	if m.Known(id) {
		t.Fatal("the removed runner is still known")
	}
}

func TestAgentRestartRestoresStateWithoutControlPlane(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.manager(t)
	id := "it" + randID(t)
	apply(t, m, 4, spec(id))
	gh := runner(t, m, id).GitHubRunnerID
	e.cp.mu.Lock()
	e.cp.down = true
	e.cp.mu.Unlock()
	m2 := e.manager(t) // the agent restarts; the Control Plane is away
	if m2.Generation() != 4 || !m2.Known(id) {
		t.Fatal("state not restored")
	}
	// Its container disappeared meanwhile: rebuilt from the kept spec; the registration comes from its volume.
	for _, c := range e.containers(t, id) {
		if err := e.client.RemoveContainer(t.Context(), c.ID); err != nil {
			t.Fatal(err)
		}
	}
	reconcile(t, m2)
	if r := runner(t, m2, id); r.Actual != protocol.ActualIdle || r.GitHubRunnerID != gh {
		t.Fatalf("after restart: %+v (was %d)", r, gh)
	}
	if cs := e.containers(t, id); len(cs) != 1 || cs[0].State != "running" {
		t.Fatalf("containers = %+v", cs)
	}
}

// startJob runs a process named Runner.Worker in the runner container for d.
func startJob(t *testing.T, e *env, m *app.Manager, id string, d time.Duration) <-chan struct{} {
	t.Helper()
	engine, err := docker.NewEngine(e.client, e.node, m.Known)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = engine.Exec(context.Background(), id, domain.RoleRunner, docker.ExecSpec{
			Cmd:  []string{"bash", "-c", fmt.Sprintf("exec -a %s sleep %d", domain.WorkerProcess, int(d.Seconds()))},
			User: domain.RunnerUser}, 1024)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		procs, _ := engine.Processes(t.Context(), id, domain.RoleRunner)
		if domain.JobRunning(procs) {
			return done
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the job did not start")
	return done
}

func TestDrainWaitsForTheJobAndForcesAfterTheTimeout(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := e.manager(t)
	id := "it" + randID(t)
	s := spec(id)
	s.DrainTimeoutSec = 60
	apply(t, m, 1, s)
	job := startJob(t, e, m, id, 4*time.Second)
	reconcile(t, m)
	if r := runner(t, m, id); r.Actual != protocol.ActualBusy {
		t.Fatalf("busy not seen: %+v", r)
	}
	if a := action(t, m, "stop1", id, protocol.OpStop); a.Result != protocol.ActionDone {
		t.Fatalf("stop = %+v", a)
	}
	select {
	case <-job:
	default:
		t.Fatal("the runner stopped before its job ended")
	}
	if st, _ := m.Status(t.Context()); len(st.Decisions) != 0 {
		t.Fatalf("a graceful drain forced: %+v", st.Decisions)
	}
	e.cp.mu.Lock()
	labels := slices.Clone(e.cp.labels)
	e.cp.mu.Unlock()
	if !slices.Contains(labels, protocol.LabelsRemove) {
		t.Fatalf("labels = %v", labels)
	}
	// A job longer than the drain timeout is killed, with an event.
	s.DrainTimeoutSec = 2
	apply(t, m, 2, s) // a new spec clears the manual hold: the runner starts again
	if r := runner(t, m, id); r.Actual != protocol.ActualIdle {
		t.Fatalf("not restarted: %+v", r)
	}
	startJob(t, e, m, id, time.Minute)
	if a := action(t, m, "stop2", id, protocol.OpStop); a.Result != protocol.ActionDone {
		t.Fatalf("stop = %+v", a)
	}
	st, _ := m.Status(t.Context())
	if len(st.Decisions) != 1 || st.Decisions[0].Reason != protocol.ReasonJobForceTerminated {
		t.Fatalf("decisions = %+v", st.Decisions)
	}
	if r := runner(t, m, id); r.Actual != protocol.ActualDisabled || r.Reason != protocol.ReasonJobForceTerminated {
		t.Fatalf("after forced stop: %+v", r)
	}
}

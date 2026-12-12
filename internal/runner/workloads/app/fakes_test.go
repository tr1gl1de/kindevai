package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

const (
	testImage   = "ghcr.io/actions/actions-runner:2.339.0@sha256:10b27a808cadac719f97ba54e0aad3f97de2809fae33a9d7c0e7173147952359"
	testImage2  = "ghcr.io/actions/actions-runner:2.340.0@sha256:20b27a808cadac719f97ba54e0aad3f97de2809fae33a9d7c0e7173147952359"
	testSidecar = "docker:29.8.1-dind@sha256:3f3c01aaaebf7cce837356b688b7c059a4749f10bd7660dec7c58fc454a283f0"
)

// fakeBox is one runner's containers in fakeEngine.
type fakeBox struct {
	image      string
	running    bool
	worker     bool   // a Runner.Worker process
	runnerFile string // the config volume's .runner ("": not registered)
	hold       bool
	volumes    bool
}

// fakeEngine is Docker in memory; it understands the agent's registration commands.
type fakeEngine struct {
	mu       sync.Mutex
	boxes    map[string]*fakeBox
	calls    []string
	tokens   []string // the token env of every exec that had one
	nextID   int64
	pullFail error
	known    func(string) bool
	topFails int
	execHang chan struct{} // non-nil: config.sh blocks until closed or ctx ends
	// KIN-217: the filesystem under the dind volume (0 total: 100 GiB with half free).
	diskTotal, diskAvail int64
	// KIN-225: the helper container that empties a host-socket runner's directory as root (calls: "clean <id>
	// <image> <dir>"); cleanFn does what root would.
	cleanFn func(dir string) error
}

func newEngine() *fakeEngine { return &fakeEngine{boxes: map[string]*fakeBox{}, nextID: 100} }

func (f *fakeEngine) record(c string) {
	f.calls = append(f.calls, c)
}

func (f *fakeEngine) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeEngine) box(id string) *fakeBox {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.boxes[id]
	if b == nil {
		return nil
	}
	c := *b
	return &c
}

func (f *fakeEngine) setWorker(id string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.boxes[id].worker = on
}

func (f *fakeEngine) owned(id string) error {
	if f.known != nil && !f.known(id) {
		return errors.New("not owned")
	}
	return nil
}

func (f *fakeEngine) Pull(_ context.Context, ref string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("pull " + ref)
	return f.pullFail
}

func (f *fakeEngine) Create(_ context.Context, p domain.Plan) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.owned(p.ID); err != nil {
		return err
	}
	f.record("create " + p.ID)
	b := f.boxes[p.ID]
	if b == nil {
		b = &fakeBox{}
		f.boxes[p.ID] = b
	}
	b.image, b.volumes = p.Containers[0].Image, true
	return nil
}

func (f *fakeEngine) Start(_ context.Context, p domain.Plan) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("start " + p.ID)
	f.boxes[p.ID].running = true
	return nil
}

func (f *fakeEngine) Stop(_ context.Context, id string, _ int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("stop " + id)
	if b := f.boxes[id]; b != nil {
		b.running, b.worker = false, false
	}
	return nil
}

func (f *fakeEngine) Kill(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("kill " + id)
	if b := f.boxes[id]; b != nil {
		b.running, b.worker = false, false
	}
	return nil
}

func (f *fakeEngine) Remove(_ context.Context, id string, volumes bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record(fmt.Sprintf("remove %s volumes=%v", id, volumes))
	b := f.boxes[id]
	if b == nil {
		return nil
	}
	if volumes {
		delete(f.boxes, id)
		return nil
	}
	b.image, b.running = "", false // containers gone; the config volume keeps the registration
	return nil
}

func (f *fakeEngine) RemoveVolume(_ context.Context, id, kind string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("rmvol " + id + " " + kind)
	return nil
}

func (f *fakeEngine) Containers(_ context.Context, id string) ([]Container, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.boxes[id]
	if b == nil || b.image == "" {
		return nil, nil
	}
	return []Container{{Role: domain.RoleRunner, Running: b.running}}, nil
}

func (f *fakeEngine) Processes(_ context.Context, id string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.topFails > 0 {
		f.topFails--
		return nil, errors.New("docker: 500 top failed")
	}
	b := f.boxes[id]
	if b == nil || !b.running {
		return nil, errors.New("not running")
	}
	p := []string{"bash ./run.sh"}
	if b.runnerFile != "" && !b.hold {
		p = append(p, "/home/runner/bin/Runner.Listener run")
	}
	if b.worker {
		p = append(p, "/home/runner/bin/Runner.Worker spawnclient 1 2")
	}
	return p, nil
}

func (f *fakeEngine) Exec(ctx context.Context, id string, cmd, env []string, user string) (int, []byte, error) {
	f.mu.Lock()
	hang := f.execHang
	f.mu.Unlock()
	if hang != nil && strings.Contains(strings.Join(cmd, " "), "config.sh --unattended") {
		select {
		case <-hang:
		case <-ctx.Done():
			return -1, nil, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.boxes[id]
	if b == nil || !b.running {
		return -1, nil, errors.New("container not running")
	}
	for _, e := range env {
		if v, ok := strings.CutPrefix(e, domain.TokenEnvName+"="); ok {
			f.tokens = append(f.tokens, v)
		}
	}
	joined := strings.Join(cmd, " ")
	switch {
	case slices.Equal(cmd, domain.ReadRunnerFileCmd()):
		if b.runnerFile == "" {
			return 1, []byte("cat: no such file"), nil
		}
		return 0, []byte(b.runnerFile), nil
	case slices.Equal(cmd, domain.HoldCmd()):
		b.hold = true
	case slices.Equal(cmd, domain.ReleaseCmd()):
		b.hold = false
	case strings.Contains(joined, "config.sh --unattended"):
		if len(env) != 1 || user != domain.RunnerUser {
			return 1, nil, nil
		}
		f.record("register " + id)
		f.nextID++
		b.runnerFile = fmt.Sprintf(`{"agentId": %d}`, f.nextID)
	case strings.Contains(joined, "config.sh remove"):
		f.record("unregister " + id)
		b.runnerFile = ""
	default:
		return 127, nil, nil
	}
	return 0, nil, nil
}

func (f *fakeEngine) DindDisk(_ context.Context, id string) (int64, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("df " + id)
	if f.diskTotal == 0 {
		return 100 << 30, 50 << 30, nil
	}
	return f.diskTotal, f.diskAvail, nil
}

func (f *fakeEngine) CleanHostDir(_ context.Context, id, image, dir string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.owned(id); err != nil {
		return err
	}
	f.record("clean " + id + " " + image + " " + dir)
	if f.cleanFn != nil {
		return f.cleanFn(dir)
	}
	return nil
}

func (f *fakeEngine) PruneDind(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.record("prune " + id)
	return nil
}

func (f *fakeEngine) Logs(_ context.Context, id string, tail, maxBytes int) ([]byte, error) {
	return []byte("line 1\nline 2\n"), nil
}

type fakeSlices struct {
	mu    sync.Mutex
	calls []string
}

func (s *fakeSlices) Parent(id string) string { return domain.SliceUnit(id) }
func (s *fakeSlices) Apply(_ context.Context, id string, _ domain.Resources) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "apply "+id)
	return nil
}
func (s *fakeSlices) Budget(_ context.Context, c, m int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, fmt.Sprintf("budget %d %d", c, m))
	return nil
}
func (s *fakeSlices) Remove(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, "remove "+id)
	return nil
}

// memStore keeps the encoded state, as a file would.
type memStore struct {
	mu   sync.Mutex
	data []byte
	fail error
}

func (s *memStore) Load() (State, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil {
		return State{}, false, nil
	}
	var st State
	err := json.Unmarshal(s.data, &st)
	return st, true, err
}

func (s *memStore) Save(st State) error {
	s.mu.Lock()
	fail := s.fail
	s.mu.Unlock()
	if fail != nil {
		return fail
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data = b
	return nil
}

func (s *memStore) raw() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.data)
}

// fakeCP answers token and labels requests.
type fakeCP struct {
	mu        sync.Mutex
	down      bool
	tokens    []string // kinds requested
	labels    []string // ops
	labelsErr error
	tokenErr  error // KIN-217: the Control Plane refuses tokens
	logs      []protocol.WorkloadsLogs
	n         int
}

func (c *fakeCP) Token(_ context.Context, runnerID, kind string) (protocol.WorkloadsToken, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down {
		return protocol.WorkloadsToken{}, ErrUnavailable
	}
	if c.tokenErr != nil {
		return protocol.WorkloadsToken{}, c.tokenErr
	}
	c.n++
	c.tokens = append(c.tokens, kind)
	return protocol.WorkloadsToken{RequestID: "r", Token: fmt.Sprintf("secret-token-%d", c.n), ExpiresAt: 1}, nil
}

func (c *fakeCP) Labels(_ context.Context, runnerID, op string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.down {
		return ErrUnavailable
	}
	c.labels = append(c.labels, op)
	return c.labelsErr
}

func (c *fakeCP) Logs(_ context.Context, l protocol.WorkloadsLogs) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.logs = append(c.logs, l)
	return nil
}

func (c *fakeCP) snapshot() (tokens, labels []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.tokens), slices.Clone(c.labels)
}

// clock is a fake clock; sleep advances it and runs hook.
type clock struct {
	mu   sync.Mutex
	t    time.Time
	hook func(sleeps int)
	n    int
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Sleep(ctx context.Context, d time.Duration) error {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.n++
	n, hook := c.n, c.hook
	c.mu.Unlock()
	if hook != nil {
		hook(n)
	}
	return ctx.Err()
}

type harness struct {
	m      *Manager
	engine *fakeEngine
	slices *fakeSlices
	store  *memStore
	cp     *fakeCP
	clock  *clock
	boot   string // the host's boot id the next manager sees ("" unknown)
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{engine: newEngine(), slices: &fakeSlices{}, store: &memStore{}, cp: &fakeCP{},
		clock: &clock{t: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)}}
	h.m = h.manager(t)
	return h
}

// manager opens a new manager on the harness's store and engine (an agent restart).
func (h *harness) manager(t *testing.T) *Manager {
	t.Helper()
	m := &Manager{Node: "node1", Engine: h.engine, Slices: h.slices, Store: h.store, CP: h.cp,
		Host: Host{DindSupported: true}, Now: h.clock.Now, Sleep: h.clock.Sleep, DrainPoll: 5 * time.Second}
	if boot := h.boot; boot != "" {
		m.BootID = func() string { return boot }
	}
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	h.engine.mu.Lock()
	h.engine.known = m.Known
	h.engine.mu.Unlock()
	t.Cleanup(func() { m.stopOps(); m.Wait() })
	return m
}

func runnerSpec(id string) protocol.WorkloadRunner {
	return protocol.WorkloadRunner{ID: id, Name: "kdv-node1-" + id, Repository: protocol.WorkloadRepository{ID: 7, FullName: "acme/app"},
		Labels: []string{"linux", "kindevai"}, Image: testImage, SidecarImage: testSidecar, Desired: protocol.DesiredEnabled,
		Resources: protocol.WorkloadResources{CPUMillis: 2000, MemoryBytes: 2 << 30}, Priority: 50}
}

func apply(gen int64, runners ...protocol.WorkloadRunner) protocol.WorkloadsApply {
	return protocol.WorkloadsApply{Generation: gen, Policy: protocol.ResourcePolicy{}, Runners: runners}
}

func command(t *testing.T, kind string, body any) protocol.Command {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return protocol.Command{Epoch: "e", Seq: 1, ID: kind + "/x", Kind: kind, Body: b}
}

// reconcile runs one pass and waits for it.
func (h *harness) reconcile(t *testing.T) {
	t.Helper()
	h.m.Reconcile(t.Context())
	h.m.Wait()
}

func (h *harness) status(t *testing.T) protocol.WorkloadsStatus {
	t.Helper()
	s, sent := h.m.Status(t.Context())
	if err := s.Validate(); err != nil {
		t.Fatalf("status invalid: %v: %+v", err, s)
	}
	h.m.Delivered(sent)
	return s
}

func (h *harness) runner(t *testing.T, id string) protocol.WorkloadRunnerStatus {
	t.Helper()
	s, _ := h.m.Status(t.Context())
	for _, r := range s.Runners {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("runner %s not in status %+v", id, s)
	return protocol.WorkloadRunnerStatus{}
}

func (h *harness) action(t *testing.T, id, runner, op string) {
	t.Helper()
	if err := h.m.Command(t.Context(), command(t, protocol.CommandWorkloadsAction,
		protocol.WorkloadsAction{ActionID: id, RunnerID: runner, Op: op})); err != nil {
		t.Fatal(err)
	}
	h.m.Wait()
}

func (h *harness) deploy(t *testing.T, gen int64, runners ...protocol.WorkloadRunner) {
	t.Helper()
	if err := h.m.Command(t.Context(), command(t, protocol.CommandWorkloadsApply, apply(gen, runners...))); err != nil {
		t.Fatal(err)
	}
	h.reconcile(t)
}

// flakyTop makes Processes fail n times (a Docker hiccup).
func (f *fakeEngine) failTop(n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.topFails = n
}

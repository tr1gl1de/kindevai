package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

var owner = auth.Principal{UserID: "u1", Login: "owner", Owner: true}

type memRepo struct {
	mu        sync.Mutex
	nodes     map[string]domain.Node
	runners   map[string]domain.Runner
	repos     map[int64]domain.Repository
	decisions map[string]Decision
}

func newMemRepo() *memRepo {
	return &memRepo{nodes: map[string]domain.Node{}, runners: map[string]domain.Runner{},
		repos: map[int64]domain.Repository{}, decisions: map[string]Decision{}}
}

func (m *memRepo) Node(_ context.Context, id string) (domain.Node, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n, ok := m.nodes[id]; ok {
		return n, nil
	}
	return domain.Node{ID: id}, nil
}

func (m *memRepo) SaveNode(_ context.Context, n domain.Node) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nodes[n.ID] = n
	return nil
}

func (m *memRepo) Runners(_ context.Context, nodeID string) ([]domain.Runner, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []domain.Runner{}
	for _, r := range m.runners {
		if nodeID == "" || r.NodeID == nodeID {
			r.Spec.Labels = slices.Clone(r.Spec.Labels)
			out = append(out, m.withPrivacy(r))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memRepo) Runner(_ context.Context, id string) (domain.Runner, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.runners[id]
	if !ok {
		return r, domain.ErrNotFound
	}
	return m.withPrivacy(r), nil
}

// withPrivacy mirrors the SQLite adapter: a runner's repository privacy is the latest listing's (ghrunner_repos),
// unknown = public. The caller holds m.mu.
func (m *memRepo) withPrivacy(r domain.Runner) domain.Runner {
	r.Repo.Private = m.repos[r.Repo.ID].Private
	return r
}

func (m *memRepo) CreateRunner(ctx context.Context, r domain.Runner) error {
	return m.SaveRunner(ctx, r)
}

func (m *memRepo) SaveRunner(_ context.Context, r domain.Runner) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runners[r.ID] = r
	return nil
}

func (m *memRepo) DeleteRunner(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.runners, id)
	return nil
}

func (m *memRepo) Repositories(context.Context) ([]domain.Repository, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []domain.Repository{}
	for _, r := range m.repos {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *memRepo) Repository(_ context.Context, id int64) (domain.Repository, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.repos[id]
	if !ok {
		return r, domain.ErrNotFound
	}
	return r, nil
}

func (m *memRepo) SaveRepository(_ context.Context, r domain.Repository) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.repos[r.ID] = r
	return nil
}

func (m *memRepo) RecordDecision(_ context.Context, d Decision) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := d.NodeID + "/" + d.ID
	if _, ok := m.decisions[k]; ok {
		return false, nil
	}
	m.decisions[k] = d
	return true, nil
}

func (m *memRepo) Decisions(_ context.Context, nodeID string, _ int) ([]Decision, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Decision
	for _, d := range m.decisions {
		if d.NodeID == nodeID {
			out = append(out, d)
		}
	}
	return out, nil
}

func (m *memRepo) PurgeDecisions(_ context.Context, before time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, d := range m.decisions {
		if d.ReceivedAt.Before(before) {
			delete(m.decisions, k)
		}
	}
	return nil
}

type fakeNodes map[string]NodeInfo

func (f fakeNodes) Node(_ context.Context, id string) (NodeInfo, error) {
	n, ok := f[id]
	if !ok {
		return n, domain.ErrNotFound
	}
	return n, nil
}

type sentCommand struct {
	Node, ID, Kind string
	Body           []byte
}

type fakeCommands struct {
	mu   sync.Mutex
	sent []sentCommand
	fail error // KIN-217: Send fails
}

func (f *fakeCommands) Send(_ context.Context, node, id, kind string, body any) error {
	if f.fail != nil {
		return f.fail
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, sentCommand{node, id, kind, b})
	return nil
}

// applies returns the workloads.apply bodies sent to node, in order.
func (f *fakeCommands) applies(t *testing.T, node string) []protocol.WorkloadsApply {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []protocol.WorkloadsApply
	for _, c := range f.sent {
		if c.Node == node && c.Kind == protocol.CommandWorkloadsApply {
			var a protocol.WorkloadsApply
			if err := json.Unmarshal(c.Body, &a); err != nil {
				t.Fatal(err)
			}
			if c.ID != protocol.ApplyCommandID(a.Generation) {
				t.Fatalf("apply id %s for generation %d", c.ID, a.Generation)
			}
			out = append(out, a)
		}
	}
	return out
}

func (f *fakeCommands) actions(node string) []protocol.WorkloadsAction {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []protocol.WorkloadsAction
	for _, c := range f.sent {
		if c.Node == node && c.Kind == protocol.CommandWorkloadsAction {
			var a protocol.WorkloadsAction
			_ = json.Unmarshal(c.Body, &a)
			out = append(out, a)
		}
	}
	return out
}

type fakeOutbox struct {
	mu   sync.Mutex
	msgs []messaging.Message
	keys map[string]bool
}

func (f *fakeOutbox) Enqueue(_ context.Context, m messaging.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.keys == nil {
		f.keys = map[string]bool{}
	}
	if m.Key != "" && f.keys[m.Adapter+"/"+m.Key] {
		return nil
	}
	f.keys[m.Adapter+"/"+m.Key] = true
	f.msgs = append(f.msgs, m)
	return nil
}

func (f *fakeOutbox) topic(topic string) []messaging.Message {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []messaging.Message
	for _, m := range f.msgs {
		if m.Topic == topic {
			out = append(out, m)
		}
	}
	return out
}

type directTx struct{}

func (directTx) InTx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

type fakeAudit struct {
	mu      sync.Mutex
	entries []auditapp.Entry
}

func (f *fakeAudit) Record(_ context.Context, e auditapp.Entry) error {
	if err := e.Check(); err != nil { // as strict as the real log
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries = append(f.entries, e)
	return nil
}

func (f *fakeAudit) kinds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, e := range f.entries {
		out = append(out, e.Kind)
	}
	return out
}

func (f *fakeAudit) count(kind string) int {
	n := 0
	for _, k := range f.kinds() {
		if k == kind {
			n++
		}
	}
	return n
}

type fakeGitHub struct {
	mu    sync.Mutex
	repos []domain.Repository
	// suspended are the installations Repositories reports as suspended (KIN-619).
	suspended domain.Suspensions
	listErr   error // of Repositories alone
	runners   map[int64][]GitHubRunner
	runnerErr map[int64]error // of one repository's Runners
	token     string
	err       error
	app       int64
	appErr    error
	labels    map[int64][]string
	calls     []string
}

func (f *fakeGitHub) call(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name)
	return f.err
}

func (f *fakeGitHub) App(context.Context) (int64, error) { return f.app, f.appErr }

func (f *fakeGitHub) Repositories(context.Context) ([]domain.Repository, domain.Suspensions, error) {
	if err := f.call("repositories"); err != nil {
		return nil, nil, err
	}
	// A listing that fails still tells the suspensions it found before.
	if f.listErr != nil {
		return nil, f.suspended, f.listErr
	}
	return slices.Clone(f.repos), f.suspended, nil
}

func (f *fakeGitHub) Runners(_ context.Context, repo domain.Repository) ([]GitHubRunner, error) {
	if err := f.call("runners " + repo.FullName); err != nil {
		return nil, err
	}
	if err := f.runnerErr[repo.ID]; err != nil {
		return nil, err
	}
	return f.runners[repo.ID], nil
}

func (f *fakeGitHub) Token(_ context.Context, repo domain.Repository, kind string) (string, time.Time, error) {
	if err := f.call("token " + kind + " " + repo.FullName); err != nil {
		return "", time.Time{}, err
	}
	return f.token, t0.Add(time.Hour), nil
}

func (f *fakeGitHub) SetLabels(_ context.Context, _ domain.Repository, id int64, labels []string) error {
	if err := f.call(fmt.Sprintf("set labels %d", id)); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.labels[id] = labels
	return nil
}

func (f *fakeGitHub) RemoveLabels(_ context.Context, _ domain.Repository, id int64) error {
	if err := f.call(fmt.Sprintf("remove labels %d", id)); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.labels[id] = nil
	return nil
}

func (f *fakeGitHub) DeleteRunner(_ context.Context, _ domain.Repository, id int64) error {
	return f.call(fmt.Sprintf("delete runner %d", id))
}

type liveMsg struct {
	Type    string
	Payload any
}

type fixture struct {
	svc   *Service
	repo  *memRepo
	nodes fakeNodes
	cmds  *fakeCommands
	out   *fakeOutbox
	audit *fakeAudit
	gh    *fakeGitHub
	now   time.Time
	live  map[string][]liveMsg
	mu    sync.Mutex
}

func workloadsNode(id string, threads int, mem int64) NodeInfo {
	return NodeInfo{ID: id, Hostname: id, Approved: true, Online: true, Workloads: true,
		Modes: []string{protocol.DockerModeDind, protocol.DockerModeIsolated}, Threads: threads, MemoryBytes: mem}
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{repo: newMemRepo(), cmds: &fakeCommands{}, out: &fakeOutbox{}, audit: &fakeAudit{},
		gh:  &fakeGitHub{runners: map[int64][]GitHubRunner{}, labels: map[int64][]string{}, token: "AABBCCDDEEFFGGHHIIJJKKLLMMNN"},
		now: t0, live: map[string][]liveMsg{},
		nodes: fakeNodes{
			"nodea": workloadsNode("nodea", 8, 16<<30),
			"nodeb": workloadsNode("nodeb", 8, 16<<30),
		}}
	n := 0
	f.svc = &Service{Repo: f.repo, Nodes: f.nodes, Commands: f.cmds, Outbox: f.out, Tx: directTx{}, Audit: f.audit,
		GitHub: f.gh, Now: func() time.Time { return f.now },
		NewID: func() string { n++; return fmt.Sprintf("ID%d", n) }}
	// Runners are deployed on private repositories (the UI offers only those); 3 is public (KIN-223).
	for _, r := range []domain.Repository{{ID: 1, InstallationID: 9, FullName: "acme/app", Private: true},
		{ID: 2, InstallationID: 9, FullName: "acme/lib", Private: true}, {ID: 3, InstallationID: 9, FullName: "acme/oss"}} {
		r.SyncedAt = t0
		_ = f.repo.SaveRepository(t.Context(), r)
	}
	for _, id := range []string{"nodea", "nodeb"} {
		f.svc.Attach(id, "s-"+id, func(_ context.Context, typ string, payload any) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.live[id] = append(f.live[id], liveMsg{typ, payload})
			return nil
		})
	}
	return f
}

func (f *fixture) liveMsgs(node string) []liveMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.live[node])
}

func (f *fixture) deploy(t *testing.T, repo int64, count int, nodes ...string) []domain.Runner {
	t.Helper()
	rs, err := f.svc.Deploy(t.Context(), owner, DeployInput{NodeIDs: nodes, Count: count, RepositoryID: repo,
		Spec: SpecInput{CPUMillis: 1000, MemoryBytes: 1 << 30}})
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

// delivery is an outbox message as the worker gets it.
func delivery(m messaging.Message) messaging.Delivery {
	return messaging.Delivery{Adapter: m.Adapter, Topic: m.Topic, Key: m.Key, Payload: m.Payload, Attempt: 1}
}

func contains(haystack []string, needle string) bool {
	return slices.ContainsFunc(haystack, func(s string) bool { return strings.Contains(s, needle) })
}

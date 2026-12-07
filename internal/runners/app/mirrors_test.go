package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

type memMirrors struct {
	mu        sync.Mutex
	consumers map[string]*domain.SpaceConsumers
	prunes    map[string]domain.MirrorPrune
	order     []string
}

func (m *memMirrors) SpaceConsumers(_ context.Context, machineID string) (*domain.SpaceConsumers, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.consumers[machineID], nil
}

func (m *memMirrors) RemoveMirrors(_ context.Context, machineID string, repos []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c := m.consumers[machineID]; c != nil {
		c.Mirrors = slices.DeleteFunc(c.Mirrors, func(x domain.Mirror) bool { return slices.Contains(repos, x.Repository) })
	}
	return nil
}

func (m *memMirrors) CreateMirrorPrune(_ context.Context, p domain.MirrorPrune) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prunes[p.ID] = p
	m.order = append(m.order, p.ID)
	return nil
}

func (m *memMirrors) SaveMirrorPrune(_ context.Context, p domain.MirrorPrune) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prunes[p.ID] = p
	return nil
}

func (m *memMirrors) MirrorPrune(_ context.Context, id string) (domain.MirrorPrune, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.prunes[id]
	if !ok {
		return p, domain.ErrNotFound
	}
	return p, nil
}

func (m *memMirrors) LatestMirrorPrune(_ context.Context, runnerID string) (*domain.MirrorPrune, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.order) - 1; i >= 0; i-- {
		if p := m.prunes[m.order[i]]; p.RunnerID == runnerID {
			return &p, nil
		}
	}
	return nil, nil
}

type keepFunc func(ctx context.Context, r domain.Runner) ([]string, error)

func (f keepFunc) Repositories(ctx context.Context, r domain.Runner) ([]string, error) {
	return f(ctx, r)
}

type mirrorsFixture struct {
	m      *Mirrors
	repo   *memMirrors
	cmds   *memCommands
	audit  *memAudit
	now    *time.Time
	online map[string]bool
}

var mirrorsOwner = auth.Principal{UserID: "u1", Login: "owner", Owner: true}

func newMirrorsFixture(t *testing.T) *mirrorsFixture {
	t.Helper()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	runners := newMemRepo()
	runners.runners["r1"] = domain.Runner{ID: "r1", Status: domain.StatusApproved, ProjectIDs: []string{"p1"}}
	runners.runners["r2"] = domain.Runner{ID: "r2", Status: domain.StatusDisabled, ProjectIDs: []string{"p1"}}
	c, _ := domain.NewSpaceConsumers([]domain.SpaceConsumer{{Category: domain.ConsumerRepos, Bytes: 400}}, now)
	c, _ = c.WithMirrors([]domain.Mirror{{Repository: "acme/api", Bytes: 100}, {Repository: "acme/old", Bytes: 300}})
	f := &mirrorsFixture{repo: &memMirrors{consumers: map[string]*domain.SpaceConsumers{"r1": &c}, prunes: map[string]domain.MirrorPrune{}},
		cmds: &memCommands{}, audit: &memAudit{}, now: &now, online: map[string]bool{"r1": true, "r2": true}}
	n := 0
	f.m = &Mirrors{Repo: f.repo, Runners: runners, Tx: fakeTx{}, Audit: f.audit, Commands: f.cmds,
		Keep: keepFunc(func(_ context.Context, r domain.Runner) ([]string, error) {
			if !slices.Equal(r.ProjectIDs, []string{"p1"}) {
				t.Errorf("keep asked for %+v", r)
			}
			return []string{"acme/api", "acme/running"}, nil
		}),
		Online: func(_ context.Context, id string) (bool, error) { return f.online[id], nil },
		Now:    func() time.Time { return *f.now }, NewID: func() string { n++; return "id" + string(rune('0'+n)) }}
	return f
}

func TestMirrorsViewListsTheLatestMeasurementOwnerOnly(t *testing.T) {
	t.Parallel()
	f := newMirrorsFixture(t)
	v, err := f.m.View(t.Context(), mirrorsOwner, "r1")
	if err != nil || v.MeasuredAt == nil || len(v.Mirrors) != 2 || v.Mirrors[0].Repository != "acme/old" || v.Prune != nil {
		t.Fatalf("%+v %v", v, err)
	}
	if v, err := f.m.View(t.Context(), mirrorsOwner, "r2"); err != nil || v.MeasuredAt != nil || v.Mirrors == nil {
		t.Fatalf("never measured: %+v %v", v, err)
	}
	if _, err := f.m.View(t.Context(), auth.Principal{UserID: "m"}, "r1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	if _, err := f.m.View(t.Context(), mirrorsOwner, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown runner: %v", err)
	}
}

// KIN-168: the prune sends the runner only the repositories to keep (names), once at a time, audited.
func TestPruneSendsTheKeepSetAndIsAudited(t *testing.T) {
	t.Parallel()
	f := newMirrorsFixture(t)
	p, err := f.m.Prune(t.Context(), mirrorsOwner, "r1")
	if err != nil || p.Status != domain.PrunePending || p.RunnerID != "r1" || p.RequestedBy != "u1" {
		t.Fatalf("%+v %v", p, err)
	}
	if len(f.cmds.cmds) != 1 {
		t.Fatalf("commands %+v", f.cmds.cmds)
	}
	c := f.cmds.cmds[0]
	body, ok := c.body.(protocol.MirrorsPrune)
	if c.runner != "r1" || c.kind != protocol.CommandMirrorsPrune || !ok || body.PruneID != p.ID ||
		!slices.Equal(body.Keep, []string{"acme/api", "acme/running"}) {
		t.Fatalf("command %+v", c)
	}
	if e := f.audit.last(); e.Kind != KindMirrorsPruneRequested || e.Subject != "runner:r1" || e.Actor.ID != "u1" {
		t.Fatalf("audit %+v", e)
	}
	if _, err := f.m.Prune(t.Context(), mirrorsOwner, "r1"); !errors.Is(err, domain.ErrPruneRunning) {
		t.Fatalf("second prune while pending: %v", err)
	}
	*f.now = f.now.Add(domain.PruneTimeout)
	if _, err := f.m.Prune(t.Context(), mirrorsOwner, "r1"); err != nil {
		t.Fatalf("after the timeout the Owner may repeat it: %v", err)
	}
}

func TestPruneNeedsAnOwnerAndAnOnlineApprovedRunner(t *testing.T) {
	t.Parallel()
	f := newMirrorsFixture(t)
	if err := f.m.CheckPrune(t.Context(), auth.Principal{UserID: "m"}, "r1"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	if err := f.m.CheckPrune(t.Context(), mirrorsOwner, "r2"); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("disabled: %v", err)
	}
	f.online["r1"] = false
	if _, err := f.m.Prune(t.Context(), mirrorsOwner, "r1"); !errors.Is(err, domain.ErrRunnerOffline) {
		t.Fatalf("offline: %v", err)
	}
	if len(f.cmds.cmds) != 0 {
		t.Fatal("a refused prune sent a command")
	}
}

func TestPruneRefusesAKeepSetTooLargeForTheWire(t *testing.T) {
	t.Parallel()
	f := newMirrorsFixture(t)
	f.m.Keep = keepFunc(func(context.Context, domain.Runner) ([]string, error) {
		return make([]string, protocol.MaxPruneKeep+1), nil
	})
	var ve *domain.ValidationError
	if _, err := f.m.Prune(t.Context(), mirrorsOwner, "r1"); !errors.As(err, &ve) || len(f.cmds.cmds) != 0 {
		t.Fatalf("%v", err)
	}
}

func TestPruneResultIsRecordedForItsOwnRunnerOnly(t *testing.T) {
	t.Parallel()
	f := newMirrorsFixture(t)
	p, _ := f.m.Prune(t.Context(), mirrorsOwner, "r1")
	res := protocol.MirrorsPruneResult{PruneID: p.ID, Removed: []protocol.MirrorUsage{{Repository: "acme/old", Bytes: 300}},
		Skipped: 1, FreedBytes: 1 << 40} // the freed size is the removed mirrors', not the runner's claim
	if err := f.m.Record(t.Context(), "r2", res); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("another runner's result: %v", err)
	}
	*f.now = f.now.Add(time.Minute)
	if err := f.m.Record(t.Context(), "r1", res); err != nil {
		t.Fatal(err)
	}
	v, _ := f.m.View(t.Context(), mirrorsOwner, "r1")
	if v.Prune == nil || v.Prune.Status != domain.PruneDone || v.Prune.FreedBytes != 300 || len(v.Mirrors) != 1 ||
		v.Mirrors[0].Repository != "acme/api" {
		t.Fatalf("view %+v", v)
	}
	if e := f.audit.last(); e.Kind != KindMirrorsPruned || e.Actor.ID != "r1" || e.Details["freedBytes"] != "300" ||
		e.Details["removed"] != "acme/old" {
		t.Fatalf("audit %+v", e)
	}
	if err := f.m.Record(t.Context(), "r1", res); !errors.Is(err, domain.ErrPruneCompleted) {
		t.Fatalf("a replayed result: %v", err)
	}
}

// Review: a result the Control Plane cannot accept ends the prune as failed instead of leaving it pending.
func TestInvalidPruneResultFailsThePrune(t *testing.T) {
	t.Parallel()
	f := newMirrorsFixture(t)
	p, _ := f.m.Prune(t.Context(), mirrorsOwner, "r1")
	if err := f.m.Record(t.Context(), "r1", protocol.MirrorsPruneResult{PruneID: p.ID,
		Removed: []protocol.MirrorUsage{{Repository: "/etc/passwd", Bytes: 1}}}); err != nil {
		t.Fatal(err)
	}
	v, _ := f.m.View(t.Context(), mirrorsOwner, "r1")
	if v.Prune.Status != domain.PruneFailed || v.Prune.Code != domain.PruneCodeFailed || len(v.Mirrors) != 2 {
		t.Fatalf("view %+v / %+v", v.Prune, v.Mirrors)
	}
}

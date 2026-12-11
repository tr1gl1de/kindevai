package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

type memCaps struct {
	mu   sync.Mutex
	caps map[string]*domain.Capabilities
}

func (m *memCaps) RunnerCapabilities(_ context.Context, id string) (*domain.Capabilities, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.caps[id], nil
}

// gatedCommands refuses kinds a runner did not advertise, like the real Channel (KIN-231).
type gatedCommands struct {
	memCommands
	caps *memCaps
}

func (g *gatedCommands) Send(ctx context.Context, runnerID, id, kind string, body any) error {
	c, _ := g.caps.RunnerCapabilities(ctx, runnerID)
	var kinds []string
	if c != nil {
		kinds = c.Commands
	}
	if !protocol.SupportsCommand(kinds, kind) {
		return &protocol.UnsupportedCommandError{RunnerID: runnerID, Kind: kind}
	}
	return g.memCommands.Send(ctx, runnerID, id, kind, body)
}

// memUpdateLog is the requests the Control Plane issued (KIN-259).
type memUpdateLog struct {
	mu   sync.Mutex
	reqs map[string]domain.AgentUpdateRequest
}

func (m *memUpdateLog) RecordAgentUpdate(_ context.Context, r domain.AgentUpdateRequest) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reqs == nil {
		m.reqs = map[string]domain.AgentUpdateRequest{}
	}
	m.reqs[r.RequestID] = r
	return nil
}

func (m *memUpdateLog) AgentUpdateRequest(_ context.Context, runnerID, requestID string) (*domain.AgentUpdateRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.reqs[requestID]
	if !ok || r.RunnerID != runnerID {
		return nil, nil
	}
	return &r, nil
}

func (m *memUpdateLog) PendingAgentUpdates(_ context.Context, since time.Time) (map[string]domain.AgentUpdateRequest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]domain.AgentUpdateRequest{}
	for _, r := range m.reqs {
		if r.FinishedAt == nil && !r.RequestedAt.Before(since) {
			if prev, ok := out[r.RunnerID]; !ok || r.RequestedAt.After(prev.RequestedAt) {
				out[r.RunnerID] = r
			}
		}
	}
	return out, nil
}

func (m *memUpdateLog) PendingAgentUpdate(ctx context.Context, runnerID string, since time.Time) (*domain.AgentUpdateRequest, error) {
	all, _ := m.PendingAgentUpdates(ctx, since)
	if r, ok := all[runnerID]; ok {
		return &r, nil
	}
	return nil, nil
}

func (m *memUpdateLog) FinishAgentUpdate(_ context.Context, runnerID, requestID, status string, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.reqs[requestID]
	if ok && r.RunnerID == runnerID {
		r.Status = status
		if r.FinishedAt == nil {
			r.FinishedAt = &at
		}
		m.reqs[requestID] = r
	}
	return nil
}

type agentUpdateFixture struct {
	a     *AgentUpdates
	caps  *memCaps
	cmds  *gatedCommands
	audit *memAudit
	log   *memUpdateLog
	now   time.Time
}

func newAgentUpdateFixture(version string) *agentUpdateFixture {
	runners := newMemRepo()
	for id, st := range map[string]domain.Status{"r1": domain.StatusApproved, "r2": domain.StatusApproved,
		"r3": domain.StatusApproved, "r4": domain.StatusDisabled, "r5": domain.StatusApproved} {
		runners.runners[id] = domain.Runner{ID: id, Status: st, Metadata: domain.Metadata{Hostname: "host-" + id}}
	}
	upd := []string{protocol.CommandAssign, protocol.CommandAgentUpdate}
	caps := &memCaps{caps: map[string]*domain.Capabilities{
		"r1": {AgentVersion: "1.4.0", Commands: upd},                              // outdated, updatable
		"r2": {AgentVersion: "1.4.0", Commands: []string{protocol.CommandAssign}}, // outdated, no --self-update
		"r3": {AgentVersion: "1.5.0", Commands: upd},                              // current
		"r4": {AgentVersion: "1.4.0", Commands: upd},                              // disabled
		// r5 never connected
	}}
	f := &agentUpdateFixture{caps: caps, cmds: &gatedCommands{caps: caps}, audit: &memAudit{}, log: &memUpdateLog{},
		now: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)}
	n := 0
	f.a = &AgentUpdates{Runners: runners, Caps: caps, Commands: f.cmds, Tx: fakeTx{}, Audit: f.audit, Log: f.log, Version: version,
		NewID: func() string { n++; return "req" + string(rune('0'+n)) },
		Now:   func() time.Time { return f.now }}
	return f
}

var updOwner = auth.Principal{UserID: "u1", Login: "owner", Owner: true}

// KIN-232 AC: agent.update carries only the Control Plane's own release; it is audited with from/to.
func TestAgentUpdateSendsTheControlPlaneVersion(t *testing.T) {
	t.Parallel()
	f := newAgentUpdateFixture("1.5.0")
	req, err := f.a.Request(t.Context(), updOwner, "r1")
	if err != nil || req.RequestID != "req1" || req.From != "1.4.0" || req.To != "1.5.0" {
		t.Fatalf("Request = %+v, %v", req, err)
	}
	if len(f.cmds.cmds) != 1 {
		t.Fatalf("commands %+v", f.cmds.cmds)
	}
	c := f.cmds.cmds[0]
	if body, ok := c.body.(protocol.AgentUpdate); !ok || body != (protocol.AgentUpdate{RequestID: "req1", Version: "1.5.0"}) ||
		c.kind != protocol.CommandAgentUpdate || c.id != "agent-update/req1" || c.runner != "r1" {
		t.Fatalf("command %+v", c)
	}
	e := f.audit.last()
	if e.Kind != KindAgentUpdateRequested || e.Subject != "runner:r1" || e.Actor.ID != "u1" ||
		e.Details["from"] != "1.4.0" || e.Details["to"] != "1.5.0" || e.Details["request"] != "req1" {
		t.Fatalf("audit %+v", e)
	}
	// "v1.5.0" (a tag-style version) is sent without the "v".
	g := newAgentUpdateFixture("v1.5.0")
	if _, err := g.a.Request(t.Context(), updOwner, "r1"); err != nil {
		t.Fatal(err)
	}
	if body := g.cmds.cmds[0].body.(protocol.AgentUpdate); body.Version != "1.5.0" {
		t.Fatalf("version %q", body.Version)
	}
}

func TestAgentUpdateRefusals(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		version, runner string
		actor           auth.Principal
		want            error
	}{
		"member":            {"1.5.0", "r1", auth.Principal{UserID: "m"}, domain.ErrForbidden},
		"dev control plane": {"dev", "r1", updOwner, domain.ErrNoReleaseVersion},
		"no --self-update":  {"1.5.0", "r2", updOwner, protocol.ErrAgentUpdateRequired},
		"current":           {"1.5.0", "r3", updOwner, domain.ErrAgentCurrent},
		"disabled":          {"1.5.0", "r4", updOwner, domain.ErrInvalidTransition},
		"never connected":   {"1.5.0", "r5", updOwner, domain.ErrAgentCurrent},
		"unknown":           {"1.5.0", "nope", updOwner, domain.ErrNotFound},
	} {
		f := newAgentUpdateFixture(tc.version)
		if _, err := f.a.Request(t.Context(), tc.actor, tc.runner); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
		if len(f.cmds.cmds) != 0 || len(f.audit.entries) != 0 {
			t.Errorf("%s: sent or audited", name)
		}
	}
	f := newAgentUpdateFixture("1.5.0")
	if err := f.a.Check(t.Context(), updOwner, []string{"r1", "r2"}); err != nil {
		t.Fatalf("check: %v", err)
	}
	if err := f.a.Check(t.Context(), updOwner, nil); err == nil {
		t.Fatal("empty bulk passed")
	}
	if err := newAgentUpdateFixture("dev").a.Check(t.Context(), updOwner, []string{"r1"}); !errors.Is(err, domain.ErrNoReleaseVersion) {
		t.Fatalf("dev check: %v", err)
	}
}

// KIN-232 AC: the bulk action updates the outdated runners that can update themselves and reports the others.
func TestAgentUpdateBulk(t *testing.T) {
	t.Parallel()
	f := newAgentUpdateFixture("1.5.0")
	out, err := f.a.RequestMany(t.Context(), updOwner, []string{"r1", "r2", "r3", "r1"})
	if err != nil || len(out) != 3 {
		t.Fatalf("RequestMany = %+v, %v", out, err)
	}
	if out[0].Err != nil || out[0].RequestID == "" || !errors.Is(out[1].Err, protocol.ErrAgentUpdateRequired) ||
		!errors.Is(out[2].Err, domain.ErrAgentCurrent) {
		t.Fatalf("outcomes %+v", out)
	}
	if len(f.cmds.cmds) != 1 {
		t.Fatalf("commands %+v", f.cmds.cmds)
	}
}

// KIN-232 AC: a reported outcome is audited once per request and status, by the runner.
func TestAgentUpdateResultAudited(t *testing.T) {
	t.Parallel()
	f := newAgentUpdateFixture("1.5.0")
	if _, err := f.a.Request(t.Context(), updOwner, "r1"); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	res := &domain.AgentUpdateResult{RequestID: "req1", Version: "1.5.0", From: "1.4.0", Status: protocol.UpdateRolledBack,
		Error: "the new agent did not connect", At: at}
	if err := f.a.Observe(t.Context(), "r1", "1.4.0", res); err != nil {
		t.Fatal(err)
	}
	e := f.audit.last()
	if e.Kind != KindAgentUpdateResult || e.Actor.ID != "r1" || e.Subject != "runner:r1" || e.Details["status"] != "rolled_back" ||
		e.Details["to"] != "1.5.0" || e.Details["from"] != "1.4.0" || e.Details["error"] != "the new agent did not connect" ||
		e.Details["integrity"] != "" {
		t.Fatalf("audit %+v", e)
	}
	if r := f.log.reqs["req1"]; r.Status != protocol.UpdateRolledBack || r.FinishedAt == nil {
		t.Fatalf("request not finished: %+v", r)
	}
	f.caps.caps["r1"].Update = res // stored with the capabilities
	if err := f.a.Observe(t.Context(), "r1", "1.4.0", res); err != nil || len(f.audit.entries) != 2 {
		t.Fatalf("re-reported outcome audited again: %d", len(f.audit.entries))
	}
	if err := f.a.Observe(t.Context(), "r1", "1.4.0", nil); err != nil || len(f.audit.entries) != 2 {
		t.Fatal("nil result audited")
	}
}

// KIN-259: every issued request is recorded, so a reported outcome can be checked against it.
func TestAgentUpdateRequestRecorded(t *testing.T) {
	t.Parallel()
	f := newAgentUpdateFixture("1.5.0")
	if _, err := f.a.Request(t.Context(), updOwner, "r1"); err != nil {
		t.Fatal(err)
	}
	r, ok := f.log.reqs["req1"]
	if !ok || r.RunnerID != "r1" || r.From != "1.4.0" || r.To != "1.5.0" || r.RequestedAt.IsZero() || r.FinishedAt != nil {
		t.Fatalf("recorded %+v", r)
	}
	g := newAgentUpdateFixture("1.5.0")
	if _, err := g.a.Request(t.Context(), updOwner, "r2"); err == nil || len(g.log.reqs) != 0 {
		t.Fatalf("a refused request was recorded: %v %+v", err, g.log.reqs)
	}
}

// KIN-259: the runner's user can forge the result it reports. Outcomes the Control Plane never asked for, or that do not
// match the request or the agent version reported with them, are audited with an integrity flag and never finish a
// request.
func TestAgentUpdateResultIntegrity(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		runner, agent string
		res           domain.AgentUpdateResult
		want          string
	}{
		"never issued":       {"r1", "1.5.0", domain.AgentUpdateResult{RequestID: "forged", Version: "1.5.0", Status: "updated", At: at}, "unsolicited"},
		"another runner's":   {"r3", "1.5.0", domain.AgentUpdateResult{RequestID: "req1", Version: "1.5.0", Status: "updated", At: at}, "unsolicited"},
		"another version":    {"r1", "1.6.0", domain.AgentUpdateResult{RequestID: "req1", Version: "1.6.0", Status: "updated", At: at}, "target_mismatch"},
		"updated, old agent": {"r1", "1.4.0", domain.AgentUpdateResult{RequestID: "req1", Version: "1.5.0", Status: "updated", At: at}, "agent_version_mismatch"},
		"updated, new agent": {"r1", "1.5.0", domain.AgentUpdateResult{RequestID: "req1", Version: "1.5.0", Status: "updated", At: at}, ""},
		"failed, old agent":  {"r1", "1.4.0", domain.AgentUpdateResult{RequestID: "req1", Version: "1.5.0", Status: "failed", At: at}, ""},
	} {
		f := newAgentUpdateFixture("1.5.0")
		if _, err := f.a.Request(t.Context(), updOwner, "r1"); err != nil {
			t.Fatal(err)
		}
		res := tc.res
		if err := f.a.Observe(t.Context(), tc.runner, tc.agent, &res); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		e := f.audit.last()
		if e.Kind != KindAgentUpdateResult || e.Details["integrity"] != tc.want {
			t.Errorf("%s: audit %+v", name, e)
		}
		if finished := f.log.reqs["req1"].FinishedAt != nil; finished != (tc.want == "") {
			t.Errorf("%s: finished = %v", name, finished)
		}
	}
}

// KIN-257 AC: while a request has no outcome (within the update window), a second one for that runner is refused by
// the Control Plane, before the step-up and in the transaction; an outcome or the end of the window frees the runner.
func TestAgentUpdateRefusedWhileOneRuns(t *testing.T) {
	t.Parallel()
	f := newAgentUpdateFixture("1.5.0")
	if _, err := f.a.Request(t.Context(), updOwner, "r1"); err != nil {
		t.Fatal(err)
	}
	if err := f.a.Check(t.Context(), updOwner, []string{"r1"}); !errors.Is(err, domain.ErrAgentUpdateRunning) {
		t.Fatalf("check while running: %v", err)
	}
	if _, err := f.a.Request(t.Context(), updOwner, "r1"); !errors.Is(err, domain.ErrAgentUpdateRunning) {
		t.Fatalf("second request: %v", err)
	}
	if len(f.cmds.cmds) != 1 {
		t.Fatalf("commands %+v", f.cmds.cmds)
	}
	out, err := f.a.RequestMany(t.Context(), updOwner, []string{"r1"})
	if err != nil || len(out) != 1 || !errors.Is(out[0].Err, domain.ErrAgentUpdateRunning) {
		t.Fatalf("bulk: %+v, %v", out, err)
	}
	if p, _ := f.a.Pending(t.Context()); p["r1"].RequestID != "req1" || p["r1"].To != "1.5.0" {
		t.Fatalf("pending %+v", p)
	}
	// The outcome arrives: the runner is free again.
	res := &domain.AgentUpdateResult{RequestID: "req1", Version: "1.5.0", From: "1.4.0", Status: protocol.UpdateFailed, At: f.now}
	if err := f.a.Observe(t.Context(), "r1", "1.4.0", res); err != nil {
		t.Fatal(err)
	}
	if p, _ := f.a.Pending(t.Context()); len(p) != 0 {
		t.Fatalf("pending after the outcome %+v", p)
	}
	if _, err := f.a.Request(t.Context(), updOwner, "r1"); err != nil {
		t.Fatalf("after the outcome: %v", err)
	}
	// No outcome within the window: free again.
	f.now = f.now.Add(domain.AgentUpdateWindow + time.Minute)
	if _, err := f.a.Request(t.Context(), updOwner, "r1"); err != nil {
		t.Fatalf("after the window: %v", err)
	}
}

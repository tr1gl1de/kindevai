package gateway

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

type sink struct {
	mu      sync.Mutex
	beats   []string
	caps    []domain.Capabilities
	vols    [][]domain.Volume
	cons    [][]domain.SpaceConsumer
	mirrors [][]domain.Mirror
	usage   [][]domain.UsageSnapshot
}

func (s *sink) CLIUsage(_ context.Context, _, _ string, snaps []domain.UsageSnapshot) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage = append(s.usage, snaps)
	return nil
}

func (s *sink) SpaceConsumers(_ context.Context, _, _ string, items []domain.SpaceConsumer, mirrors ...domain.Mirror) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cons = append(s.cons, items)
	s.mirrors = append(s.mirrors, mirrors)
	return nil
}

func (s *sink) Heartbeat(_ context.Context, id, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.beats = append(s.beats, id)
	return nil
}

func (s *sink) Capabilities(_ context.Context, _, _ string, c domain.Capabilities) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.caps = append(s.caps, c)
	return nil
}

func (s *sink) Storage(_ context.Context, _, _ string, vs []domain.Volume) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.vols = append(s.vols, vs)
	return nil
}

func (s *sink) count() (int, int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.beats), len(s.caps), len(s.vols)
}

func TestTelemetryMessagesReachTheSinkStampedWithServerTime(t *testing.T) {
	t.Parallel()
	s := &sink{}
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	e := newEnv(t, opts{messages: TelemetryMessages(s, func() time.Time { return now }, nil)})
	e.approve(t)
	c, _ := e.connect(t)
	// KIN-141/142: a heartbeat carrying CLI usage reaches the sink, observedAt on the Control Plane's clock.
	send(t, c, protocol.TypeHeartbeat, map[string]any{"sentAt": "1999-01-01T00:00:00Z", "futureField": 1,
		"usage": []protocol.UsageSnapshot{{CLI: "codex", Source: "rollout", Status: "allowed", AgeSeconds: 60,
			ObservedAt: "1999-01-01T00:00:00Z", Windows: []protocol.UsageWindow{{Kind: "five_hour", UsedPercent: 12,
				ResetsAt: "2026-11-24T14:00:00Z"}}}}})
	send(t, c, protocol.TypeCapabilities, protocol.Capabilities{OS: "linux", Arch: "amd64", WSL: true, MaxParallelSteps: 3, Terminal: true,
		Workloads:    &protocol.WorkloadsCapability{Docker: true, CgroupV2: true, StrictSandbox: true, Modes: []string{"dind"}},
		AgentVersion: "1.4.0", Commands: []string{protocol.CommandCancel, protocol.CommandAssign}, // KIN-231
		Update: &protocol.AgentUpdateResult{RequestID: "q1", Version: "1.4.0", From: "1.3.0", Status: protocol.UpdateUpdated,
			At: "2026-11-24T11:59:00Z"}, // KIN-232
		// A newer runner's origin and a tool outside the closed list are read, never refused.
		ToolOrigins: map[string]string{"git": protocol.ToolOriginFound, "claude": "snap"}, Installable: []string{"node", "rustc", "git", "go"},
		SeededRepos: []string{"acme/web", "acme/api"}, Tools: []protocol.Tool{{Name: "claude", Version: "1.0.3 (Claude Code)"}, {Name: "git", Version: "git version 2.43.0"}}})
	send(t, c, protocol.TypeStorage, protocol.Storage{Volumes: []protocol.Volume{{ID: "/", Role: protocol.VolumeWorkspaces,
		Path: "/home/u/.local/share/kindevai-runner", TotalBytes: 100, AvailableBytes: 40, FreeBytes: 45}}})
	waitFor(t, "telemetry", func() bool { b, cp, v := s.count(); return b == 1 && cp == 1 && v == 1 })
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.beats[0] != e.runner {
		t.Fatalf("heartbeat for %q", s.beats[0])
	}
	if got := s.caps[0]; !got.WSL || len(got.Tools) != 2 || !got.ReportedAt.Equal(now) || got.MaxParallelSteps != 3 ||
		!slices.Equal(got.SeededRepos, []string{"acme/api", "acme/web"}) ||
		got.AgentVersion != "1.4.0" || !slices.Equal(got.Commands, []string{protocol.CommandAssign, protocol.CommandCancel}) ||
		!got.Terminal || got.Workloads == nil || !slices.Equal(got.Workloads.Modes, []string{"dind"}) || !got.Workloads.StrictSandbox {
		t.Fatalf("capabilities = %+v", got)
	}
	if got := s.caps[0]; got.Tools[0].Origin != protocol.ToolOriginFound || got.Tools[1].Origin != protocol.ToolOriginFound ||
		!slices.Equal(got.Installable, []string{"go", "node"}) {
		t.Fatalf("tool origins %+v, installable %v", got.Tools, got.Installable)
	}
	if u := s.caps[0].Update; u == nil || u.RequestID != "q1" || u.Status != protocol.UpdateUpdated || u.From != "1.3.0" ||
		!u.At.Equal(now.Add(-time.Minute)) {
		t.Fatalf("update = %+v", u)
	}
	if got := s.vols[0][0]; got.AvailableBytes != 40 || !got.ReportedAt.Equal(now) || got.Role != domain.RoleWorkspaces {
		t.Fatalf("volume = %+v", got)
	}
	if len(s.cons) != 0 {
		t.Fatalf("a storage report without a measurement stored consumers: %+v", s.cons)
	}
	if len(s.usage) != 1 || len(s.usage[0]) != 1 {
		t.Fatalf("usage = %+v", s.usage)
	}
	if u := s.usage[0][0]; u.CLI != "codex" || !u.ObservedAt.Equal(now.Add(-time.Minute)) || u.Windows[0].ResetsAt == nil ||
		!u.Windows[0].ResetsAt.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("usage snapshot = %+v", u)
	}
}

// KIN-142: usage this Control Plane does not accept is dropped; the heartbeat and the connection stay.
func TestInvalidCLIUsageIsDroppedKeepingTheHeartbeat(t *testing.T) {
	t.Parallel()
	s := &sink{}
	e := newEnv(t, opts{messages: TelemetryMessages(s, time.Now, nil)})
	e.approve(t)
	c, _ := e.connect(t)
	send(t, c, protocol.TypeHeartbeat, protocol.Heartbeat{Usage: []protocol.UsageSnapshot{{CLI: "gemini", Source: "stream", Status: "allowed"}}})
	send(t, c, protocol.TypeStorage, protocol.Storage{Volumes: []protocol.Volume{{ID: "/", Role: protocol.VolumeWorkspaces,
		Path: "/r", TotalBytes: 100, AvailableBytes: 40, FreeBytes: 45}}})
	waitFor(t, "heartbeat and a later report", func() bool { b, _, v := s.count(); return b == 1 && v == 1 })
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.usage) != 0 {
		t.Fatalf("invalid usage stored: %+v", s.usage)
	}
}

func TestStorageReportCarriesAnOptionalSpaceConsumerMeasurement(t *testing.T) {
	t.Parallel()
	s := &sink{}
	e := newEnv(t, opts{messages: TelemetryMessages(s, time.Now, nil)})
	e.approve(t)
	c, _ := e.connect(t)
	send(t, c, protocol.TypeStorage, protocol.Storage{Volumes: []protocol.Volume{{ID: "/", Role: protocol.VolumeWorkspaces,
		Path: "/r", TotalBytes: 100, AvailableBytes: 40, FreeBytes: 45}}, Consumers: &protocol.SpaceConsumers{
		Items: []protocol.SpaceConsumer{{Category: "spool", Bytes: 4096, Entries: 3}, {Category: "workspaces", Bytes: 9, Partial: true}}}})
	waitFor(t, "consumers", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.cons) == 1 })
	s.mu.Lock()
	defer s.mu.Unlock()
	if got := s.cons[0]; len(got) != 2 || got[0] != (domain.SpaceConsumer{Category: "spool", Bytes: 4096, Entries: 3}) || !got[1].Partial {
		t.Fatalf("consumers = %+v", got)
	}
}

// Review finding: a measurement this Control Plane does not understand must not cost the volume report or the link.
func TestInvalidSpaceConsumersAreDroppedKeepingVolumesAndTheConnection(t *testing.T) {
	t.Parallel()
	s := &sink{}
	e := newEnv(t, opts{messages: TelemetryMessages(s, time.Now, nil)})
	e.approve(t)
	c, _ := e.connect(t)
	vols := []protocol.Volume{{ID: "/", Role: protocol.VolumeWorkspaces, Path: "/r", TotalBytes: 100, AvailableBytes: 40, FreeBytes: 45}}
	send(t, c, protocol.TypeStorage, protocol.Storage{Volumes: vols, Consumers: &protocol.SpaceConsumers{
		Items: []protocol.SpaceConsumer{{Category: "xcode_derived_data", Bytes: 1}}}})
	send(t, c, protocol.TypeStorage, protocol.Storage{Volumes: vols, Consumers: &protocol.SpaceConsumers{
		Items: make([]protocol.SpaceConsumer, 9)}})
	send(t, c, protocol.TypeHeartbeat, protocol.Heartbeat{})
	waitFor(t, "volumes and a heartbeat after the invalid measurements", func() bool { b, _, v := s.count(); return b == 1 && v == 2 })
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.cons) != 0 {
		t.Fatalf("invalid consumers stored: %+v", s.cons)
	}
}

// KIN-168: the per-mirror breakdown rides with the measurement; an invalid one (e.g. a path instead of a name) is
// dropped without costing the categories.
func TestStorageReportCarriesMirrorsAndDropsInvalidOnes(t *testing.T) {
	t.Parallel()
	s := &sink{}
	e := newEnv(t, opts{messages: TelemetryMessages(s, time.Now, nil)})
	e.approve(t)
	c, _ := e.connect(t)
	vols := []protocol.Volume{{ID: "/", Role: protocol.VolumeWorkspaces, Path: "/r", TotalBytes: 100, AvailableBytes: 40, FreeBytes: 45}}
	items := []protocol.SpaceConsumer{{Category: "repos", Bytes: 10}}
	send(t, c, protocol.TypeStorage, protocol.Storage{Volumes: vols, Consumers: &protocol.SpaceConsumers{Items: items,
		Mirrors: []protocol.MirrorUsage{{Repository: "acme/api", Bytes: 7, Partial: true}}}})
	send(t, c, protocol.TypeStorage, protocol.Storage{Volumes: vols, Consumers: &protocol.SpaceConsumers{Items: items,
		Mirrors: []protocol.MirrorUsage{{Repository: "/home/u/repos/acme/api.git", Bytes: 7}}}})
	waitFor(t, "two measurements", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.cons) == 2 })
	s.mu.Lock()
	defer s.mu.Unlock()
	if got := s.mirrors[0]; len(got) != 1 || got[0] != (domain.Mirror{Repository: "acme/api", Bytes: 7, Partial: true}) {
		t.Fatalf("mirrors = %+v", got)
	}
	if len(s.mirrors[1]) != 0 || len(s.cons[1]) != 1 {
		t.Fatalf("invalid mirrors kept: %+v / %+v", s.mirrors[1], s.cons[1])
	}
}

func TestInvalidTelemetryClosesTheConnection(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		typ     string
		payload any
	}{
		"capabilities with a bad tool": {protocol.TypeCapabilities, protocol.Capabilities{OS: "linux", Arch: "amd64",
			Tools: []protocol.Tool{{Name: "x; rm", Version: ""}}}},
		"storage with available above total": {protocol.TypeStorage, protocol.Storage{Volumes: []protocol.Volume{{ID: "/",
			Role: protocol.VolumeWorkspaces, TotalBytes: 1, AvailableBytes: 2}}}},
		"storage claiming the control plane's role": {protocol.TypeStorage, protocol.Storage{Volumes: []protocol.Volume{{ID: "/",
			Role: protocol.VolumeData, TotalBytes: 2, AvailableBytes: 1}}}},
		"too many volumes": {protocol.TypeStorage, protocol.Storage{Volumes: make([]protocol.Volume, 9)}},
		"not an object":    {protocol.TypeHeartbeat, "beat"},
		"negative parallel-step limit": {protocol.TypeCapabilities, protocol.Capabilities{OS: "linux", Arch: "amd64",
			MaxParallelSteps: -1}},
		"parallel-step limit above the bound": {protocol.TypeCapabilities, protocol.Capabilities{OS: "linux", Arch: "amd64",
			MaxParallelSteps: protocol.MaxParallelSteps + 1}},
		"seeded repository given as a path": {protocol.TypeCapabilities, protocol.Capabilities{OS: "linux", Arch: "amd64",
			SeededRepos: []string{"/home/dev/api"}}},
		"malformed advertised command": {protocol.TypeCapabilities, protocol.Capabilities{OS: "linux", Arch: "amd64",
			Commands: []string{"rm -rf /"}}},
		"agent version with a control character": {protocol.TypeCapabilities, protocol.Capabilities{OS: "linux", Arch: "amd64",
			AgentVersion: "1.0\x00rc"}},
		"long version": {protocol.TypeCapabilities, protocol.Capabilities{OS: "linux", Arch: "amd64",
			Tools: []protocol.Tool{{Name: "git", Version: strings.Repeat("9", 200)}}}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &sink{}
			e := newEnv(t, opts{messages: TelemetryMessages(s, time.Now, nil)})
			e.approve(t)
			c, _ := e.connect(t)
			send(t, c, tc.typ, tc.payload)
			if code := closeCode(t, c); code != protocol.CloseProtocolError {
				t.Fatalf("close %d", code)
			}
		})
	}
}

// KIN-232: an update outcome this Control Plane does not accept is dropped; the capabilities still count.
func TestInvalidUpdateResultIsDropped(t *testing.T) {
	t.Parallel()
	s := &sink{}
	e := newEnv(t, opts{messages: TelemetryMessages(s, time.Now, nil)})
	e.approve(t)
	c, _ := e.connect(t)
	send(t, c, protocol.TypeCapabilities, protocol.Capabilities{OS: "linux", Arch: "amd64",
		Update: &protocol.AgentUpdateResult{RequestID: "q1", Version: "1.4.0", Status: "pwned\x1b", At: "now"}})
	waitFor(t, "capabilities", func() bool { _, cp, _ := s.count(); return cp == 1 })
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.caps[0].Update != nil {
		t.Fatalf("invalid update stored: %+v", s.caps[0].Update)
	}
}

package app

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// Only APPROVED runners granted the project, connected and online by their heartbeats are candidates; a PENDING
// runner never gets work, an UNREACHABLE one neither.
func TestCandidates(t *testing.T) {
	t.Parallel()
	f := newTelFixture(t)
	ctx := t.Context()
	a := f.approved(t, keyA)
	pending := f.enrolled(t, keyB)
	for _, id := range []string{a.ID, pending.ID} {
		if err := f.tel.Heartbeat(ctx, id, "s1"); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := domain.NewCapabilities("linux", "amd64", false, false, []domain.Tool{{Name: "git", Version: "2"}}, f.clock.Now())
	if err := f.tel.Capabilities(ctx, a.ID, "s1", c); err != nil {
		t.Fatal(err)
	}
	connected := map[string]bool{a.ID: true, pending.ID: true}
	online := func(id string) bool { return connected[id] }

	got, err := f.tel.Candidates(ctx, "p1", online)
	if err != nil || len(got) != 1 || got[0].ID != a.ID || !slices.Equal(got[0].Tools, []string{"git"}) ||
		!got[0].DiskHeavyAllowed {
		t.Fatalf("candidates %+v, %v", got, err)
	}
	if got, _ := f.tel.Candidates(ctx, "p2", online); len(got) != 0 {
		t.Fatalf("project not granted: %+v", got)
	}
	f.clock.add(time.Second)
	if err := f.tel.Storage(ctx, a.ID, "s1", []domain.Volume{volume(t, domain.RoleWorkspaces, 100*gib, gib, f.clock.Now())}); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.tel.Candidates(ctx, "p1", online); len(got) != 1 || got[0].DiskHeavyAllowed {
		t.Fatalf("critical disk: %+v", got)
	}
	connected[a.ID] = false
	if got, _ := f.tel.Candidates(ctx, "p1", online); len(got) != 0 {
		t.Fatalf("disconnected: %+v", got)
	}
	connected[a.ID] = true
	f.clock.add(time.Minute)
	if err := f.tel.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.tel.Candidates(ctx, "p1", online); len(got) != 0 {
		t.Fatalf("unreachable: %+v", got)
	}
}

// KIN-76: a candidate carries its declared parallel-step limit and the level of its fullest volume below critical.
func TestCandidateLimitAndDiskLevel(t *testing.T) {
	t.Parallel()
	f := newTelFixture(t)
	ctx := t.Context()
	a := f.approved(t, keyA)
	if err := f.tel.Heartbeat(ctx, a.ID, "s1"); err != nil {
		t.Fatal(err)
	}
	c, _ := domain.NewCapabilities("linux", "amd64", false, false, nil, f.clock.Now())
	c, _ = c.WithMaxParallelSteps(2)
	if err := f.tel.Capabilities(ctx, a.ID, "s1", c); err != nil {
		t.Fatal(err)
	}
	online := func(string) bool { return true }
	if got, _ := f.tel.Candidates(ctx, "p1", online); len(got) != 1 || got[0].MaxParallelSteps != 2 || got[0].Disk != domain.LevelOK {
		t.Fatalf("candidates %+v", got)
	}
	f.clock.add(time.Second)
	host, err := domain.NewVolume("/mnt/c", domain.RoleWindowsHost, "/mnt/c", 100*gib, 15*gib, 15*gib, f.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.tel.Storage(ctx, a.ID, "s1", []domain.Volume{volume(t, domain.RoleWorkspaces, 100*gib, 50*gib, f.clock.Now()),
		host}); err != nil {
		t.Fatal(err)
	}
	if got, _ := f.tel.Candidates(ctx, "p1", online); len(got) != 1 || got[0].Disk != domain.LevelHigh || !got[0].DiskHeavyAllowed {
		t.Fatalf("high disk: %+v", got)
	}
}

// KIN-116: the scheduler gets the effective limit: the Owner's value capped by the runner's flag; cleared → the
// flag. Only the Owner sets it, audited.
func TestCandidatesUseTheOwnersParallelStepLimit(t *testing.T) {
	t.Parallel()
	f := newTelFixture(t)
	ctx := t.Context()
	a := f.approved(t, keyA)
	if err := f.tel.Heartbeat(ctx, a.ID, "s1"); err != nil {
		t.Fatal(err)
	}
	c, _ := domain.NewCapabilities("linux", "amd64", false, false, nil, f.clock.Now())
	c, _ = c.WithMaxParallelSteps(4)
	if err := f.tel.Capabilities(ctx, a.ID, "s1", c); err != nil {
		t.Fatal(err)
	}
	online := func(string) bool { return true }
	limit := func() int {
		t.Helper()
		got, err := f.tel.Candidates(ctx, "p1", online)
		if err != nil || len(got) != 1 {
			t.Fatalf("candidates %+v %v", got, err)
		}
		return got[0].MaxParallelSteps
	}
	if _, err := f.svc.SetMaxParallelSteps(ctx, member, a.ID, 1); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	for _, c := range []struct{ ui, want int }{{1, 1}, {6, 4}, {0, 4}} {
		v, err := f.svc.SetMaxParallelSteps(ctx, owner, a.ID, c.ui)
		if err != nil || v.Runner.MaxParallelSteps != c.ui {
			t.Fatalf("set %d: %+v %v", c.ui, v.Runner.MaxParallelSteps, err)
		}
		if got := limit(); got != c.want {
			t.Fatalf("ui %d flag 4: effective %d, want %d", c.ui, got, c.want)
		}
	}
	if e := f.audit.last(); e.Kind != KindMaxParallelChanged || e.Details["maxParallelSteps"] != "runner flag" {
		t.Fatalf("audit %+v", e)
	}
}

// KIN-285: a runner that reports its capabilities again on the same connection (an AI CLI was installed or removed) is
// chosen by them at once: no reconnect, no restart.
func TestCandidatesFollowANewCapabilityReport(t *testing.T) {
	t.Parallel()
	f := newTelFixture(t)
	ctx := t.Context()
	r := f.approved(t, keyA)
	report := func(tools ...domain.Tool) []string {
		t.Helper()
		f.clock.add(40 * time.Second) // the runner's least time between two reports
		c, err := domain.NewCapabilities("linux", "amd64", false, false, tools, f.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(f.tel.Heartbeat(ctx, r.ID, "s1"), f.tel.Capabilities(ctx, r.ID, "s1", c)); err != nil {
			t.Fatal(err)
		}
		got, err := f.tel.Candidates(ctx, "p1", func(string) bool { return true })
		if err != nil || len(got) != 1 {
			t.Fatalf("candidates %+v, %v", got, err)
		}
		return got[0].Tools
	}
	git, claude := domain.Tool{Name: "git"}, domain.Tool{Name: "claude", Version: "2.1.0"}
	for _, tools := range [][]domain.Tool{{git}, {git, claude}, {git}} {
		if got := report(tools...); slices.Contains(got, "claude") != (len(tools) == 2) {
			t.Fatalf("reported %+v, candidate has %v", tools, got)
		}
	}
}

// KIN-419: a runner is a candidate for chat turns only once it advertised execution.assign.chat (KIN-418).
func TestCandidatesTellWhoRunsChatTurns(t *testing.T) {
	t.Parallel()
	f := newTelFixture(t)
	ctx := t.Context()
	r := f.approved(t, keyA)
	for i, cmds := range [][]string{nil, protocol.LegacyCommands(), append(protocol.LegacyCommands(), protocol.CapabilityChat)} {
		f.clock.add(40 * time.Second)
		c, err := domain.NewCapabilities("linux", "amd64", false, false, []domain.Tool{{Name: "git"}}, f.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		c.Commands = cmds
		if err := errors.Join(f.tel.Heartbeat(ctx, r.ID, "s1"), f.tel.Capabilities(ctx, r.ID, "s1", c)); err != nil {
			t.Fatal(err)
		}
		got, err := f.tel.Candidates(ctx, "p1", func(string) bool { return true })
		if err != nil || len(got) != 1 || got[0].Chats != (i == 2) {
			t.Fatalf("commands %v: candidates %+v, %v", cmds, got, err)
		}
	}
}

// KIN-537: a runner with no limit from either side gets the default of 6 slots, and a flag above the ceiling is cut to it.
func TestCandidatesGetTheDefaultSlotsAndNeverMoreThanTheCeiling(t *testing.T) {
	t.Parallel()
	f := newTelFixture(t)
	ctx := t.Context()
	a := f.approved(t, keyA)
	if err := f.tel.Heartbeat(ctx, a.ID, "s1"); err != nil {
		t.Fatal(err)
	}
	online := func(string) bool { return true }
	for _, flag := range []int{0, 64} {
		c, _ := domain.NewCapabilities("linux", "amd64", false, false, nil, f.clock.Now())
		c, _ = c.WithMaxParallelSteps(flag)
		if err := f.tel.Capabilities(ctx, a.ID, "s1", c); err != nil {
			t.Fatal(err)
		}
		got, err := f.tel.Candidates(ctx, "p1", online)
		if err != nil || len(got) != 1 || got[0].MaxParallelSteps != domain.DefaultParallelSteps {
			t.Fatalf("flag %d: %+v %v, want %d", flag, got, err, domain.DefaultParallelSteps)
		}
	}
}

// A candidate carries what its runner can install only when the runner's agent acts on an assignment's SDK fields, and
// when it last reported its capabilities.
func TestCandidatesCarryInstallableTools(t *testing.T) {
	t.Parallel()
	f := newTelFixture(t)
	ctx := t.Context()
	a, b := f.approved(t, keyA), f.approved(t, keyB)
	online := func(string) bool { return true }
	at := f.clock.Now()
	for _, r := range []struct {
		id       string
		commands []string
	}{{a.ID, []string{protocol.CommandAssign, protocol.CapabilitySDKInstall}}, {b.ID, []string{protocol.CommandAssign}}} {
		if err := f.tel.Heartbeat(ctx, r.id, "s1"); err != nil {
			t.Fatal(err)
		}
		c, _ := domain.NewCapabilities("linux", "amd64", false, false, []domain.Tool{{Name: "git", Version: "2"}}, at)
		c, _ = c.WithAgent("1.9.0", r.commands)
		c, err := c.WithSDK(map[string]string{"git": domain.ToolOriginPath}, []string{"go", "node", "npm"})
		if err != nil {
			t.Fatal(err)
		}
		if err := f.tel.Capabilities(ctx, r.id, "s1", c); err != nil {
			t.Fatal(err)
		}
	}
	got, err := f.tel.Candidates(ctx, "p1", online)
	if err != nil || len(got) != 2 {
		t.Fatalf("candidates %+v, %v", got, err)
	}
	for _, c := range got {
		want := []string(nil)
		if c.ID == a.ID {
			want = []string{"go", "node", "npm"}
		}
		if !slices.Equal(c.Installable, want) || !slices.Equal(c.Tools, []string{"git"}) || !c.CapabilitiesAt.Equal(at) {
			t.Errorf("runner %s: installable %v tools %v at %v", c.ID, c.Installable, c.Tools, c.CapabilitiesAt)
		}
	}
}

// After an SDK install the runner reports its capabilities again on the same connection: the changed report is stored
// without waiting out the gap of a repeated one, so the steps waiting for the tool are placed.
func TestChangedCapabilitiesAreStoredWithinTheRepeatGap(t *testing.T) {
	t.Parallel()
	f := newTelFixture(t)
	ctx := t.Context()
	r := f.approved(t, keyA)
	report := func(tools []domain.Tool, installable []string) {
		t.Helper()
		c, _ := domain.NewCapabilities("linux", "amd64", false, false, tools, f.clock.Now())
		c, err := c.WithSDK(nil, installable)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.tel.Capabilities(ctx, r.ID, "s1", c); err != nil {
			t.Fatal(err)
		}
	}
	stored := func() *domain.Capabilities {
		p, err := f.tel.Presence(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return p[r.ID].Capabilities
	}
	git := domain.Tool{Name: "git"}
	report([]domain.Tool{git}, []string{"go"})
	f.clock.add(minHeartbeatGap)
	report([]domain.Tool{git, {Name: "go", Version: "go1.24.0", Origin: domain.ToolOriginInstalled}}, nil)
	if c := stored(); c == nil || len(c.Tools) != 2 || len(c.Installable) != 0 {
		t.Fatalf("the report after the install was dropped: %+v", c)
	}
	// It is no write amplifier: a second change right after it waits, and so does a repeated report.
	f.clock.add(time.Second)
	report([]domain.Tool{git}, []string{"go"})
	if c := stored(); len(c.Tools) != 2 {
		t.Fatalf("a change within the heartbeat gap was stored: %+v", c)
	}
	f.clock.add(minHeartbeatGap)
	at := f.clock.Now()
	report([]domain.Tool{git, {Name: "go", Version: "go1.24.0", Origin: domain.ToolOriginInstalled}}, nil)
	if c := stored(); c.ReportedAt.Equal(at) {
		t.Fatal("a repeated report was stored within the report gap")
	}
}

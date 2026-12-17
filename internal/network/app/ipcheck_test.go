package app_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/network/app"
	"github.com/tr1gl1de/kindevai/internal/network/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

func (e *env) set(t *testing.T, runner, mode, v4 string, stepUp bool) app.CheckView {
	t.Helper()
	v, err := e.svc.SetRunnerCheck(t.Context(), ownerP, runner, app.CheckRequest{Mode: mode, IPv4: v4}, stepUp)
	if err != nil {
		t.Fatalf("%s → %s: %v", runner, mode, err)
	}
	return v
}

func (e *env) config(t *testing.T, runner string) protocol.ConfigUpdate {
	t.Helper()
	sent := e.cmds.of(runner, protocol.CommandConfigUpdate)
	if len(sent) == 0 {
		t.Fatalf("no configuration for %s", runner)
	}
	var cu protocol.ConfigUpdate
	if err := json.Unmarshal(sent[len(sent)-1].body, &cu); err != nil {
		t.Fatal(err)
	}
	return cu
}

func (e *env) gate(t *testing.T, runner string, supported bool) app.AIGate {
	t.Helper()
	g, err := e.svc.AIGates(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return g(runner, supported)
}

func (e *env) report(t *testing.T, runner, check, v4 string) {
	t.Helper()
	if err := e.svc.RecordEgress(t.Context(), runner, protocol.EgressStatus{Check: check,
		Routes: []protocol.EgressRoute{{CLIs: []string{"claude"}, IPv4: v4}}}); err != nil {
		t.Fatal(err)
	}
}

// AC 1, 5: confirming the address makes it the runner's own expected IPv4 and lets it work.
func TestConfirmingTheAddressCreatesTheRunnersProfile(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	// KIN-513: the IPv4 check is OFF unless the Owner turned it on: a new runner gets AI work at once.
	if g := e.gate(t, "r1", true); g.Blocked {
		t.Fatal("a new runner is held by an IPv4 check the Owner never turned on")
	}
	e.report(t, "r1", protocol.IPCheckUndecided, "203.0.113.7")
	v := e.set(t, "r1", "check", "203.0.113.7", false)
	if v.Mode != domain.CheckOn || v.ExpectedIPv4 != "203.0.113.7" || v.State != app.CheckPassed {
		t.Fatalf("view = %+v", v)
	}
	cu := e.config(t, "r1")
	if cu.Network.IPCheck != protocol.IPCheckOn || !slices.Equal(cu.Network.Default.RequireIPv4, []string{"203.0.113.7"}) {
		t.Fatalf("config = %+v", cu.Network)
	}
	// Another address goes to the same profile, not a second one.
	e.set(t, "r1", "check", "198.51.100.0/24", false)
	if ps, _ := e.repo.Profiles(t.Context()); len(ps) != 1 || ps[0].ExpectedIPv4 != "198.51.100.0/24" || ps[0].Name != "IPv4 box-1" {
		t.Fatalf("profiles = %+v", ps)
	}
	if !slices.Contains(e.audit.kinds(), app.KindRunnerCheckChanged) {
		t.Fatalf("not audited: %v", e.audit.kinds())
	}
	if _, err := e.svc.SetRunnerCheck(t.Context(), ownerP, "r2", app.CheckRequest{Mode: "check", IPv4: "203.0.113.7"}, true); !errors.Is(err, protocol.ErrAgentUpdateRequired) {
		t.Fatalf("an agent that cannot check: %v", err)
	}
}

func TestConfirmKeepsASharedOrLockedProfile(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	shared := e.create(t, app.ProfileRequest{Name: "Office", ExpectedIPv4: "203.0.113.1"})
	for _, r := range []string{"r1", "r2"} {
		if err := e.svc.Assign(t.Context(), ownerP, "runner", r, shared.Profile.ID); err != nil {
			t.Fatal(err)
		}
	}
	confirm := func(ip string) error {
		_, err := e.svc.SetRunnerCheck(t.Context(), ownerP, "r1", app.CheckRequest{Mode: "check", IPv4: ip}, false)
		return err
	}
	if err := confirm("203.0.113.2"); !errors.Is(err, domain.ErrProfileShared) {
		t.Fatalf("shared: %v", err)
	}
	if err := confirm("203.0.113.1"); err != nil { // the address it already has
		t.Fatal(err)
	}
	strict := e.create(t, app.ProfileRequest{Name: "Strict", ProxyURL: "http://proxy.example:3128", Enforcement: "strict", ExpectedIPv4: "192.0.2.9"})
	if err := e.svc.Assign(t.Context(), ownerP, "system", "", strict.Profile.ID); err != nil {
		t.Fatal(err)
	}
	if err := confirm("203.0.113.3"); !errors.Is(err, domain.ErrAddressLocked) {
		t.Fatalf("locked: %v", err)
	}
}

// AC 7: only the Owner, with step-up, sets or lifts the skip; a runner's report never changes the decision.
func TestSkipNeedsOwnerAndStepUp(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	req := app.CheckRequest{Mode: "skip"}
	if _, err := e.svc.SetRunnerCheck(t.Context(), auth.Principal{UserID: "u2"}, "r1", req, true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("not the Owner: %v", err)
	}
	if _, err := e.svc.SetRunnerCheck(t.Context(), ownerP, "r1", req, false); !errors.Is(err, domain.ErrStepUpRequired) {
		t.Fatalf("no step-up: %v", err)
	}
	e.set(t, "r1", "skip", "", true)
	if g := e.gate(t, "r1", false); g.Blocked || g.Failing {
		t.Fatalf("skipped runner: %+v", g)
	}
	if _, err := e.svc.SetRunnerCheck(t.Context(), ownerP, "r1", app.CheckRequest{Mode: "undecided"}, false); !errors.Is(err, domain.ErrStepUpRequired) {
		t.Fatalf("lifting without step-up: %v", err)
	}
	e.set(t, "r1", "check", "203.0.113.7", true)
	e.report(t, "r1", protocol.IPCheckSkip, "203.0.113.7") // the runner says it skips
	if g := e.gate(t, "r1", true); !g.Blocked {
		t.Fatal("a runner that does not apply the check gets AI work")
	}
	if c := e.config(t, "r1"); c.Network.IPCheck != protocol.IPCheckOn {
		t.Fatalf("re-delivered decision = %q", c.Network.IPCheck)
	}
}

// AC 6: a runner from before the check keeps working until the Owner chooses.
func TestLegacyRunnerWorksAsIfSkipped(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.repo.checks["r2"] = domain.RunnerCheck{RunnerID: "r2", Mode: domain.CheckLegacy, DecidedAt: t0}
	if g := e.gate(t, "r2", false); g.Blocked || g.Failing {
		t.Fatalf("legacy runner: %+v", g)
	}
	if err := e.svc.PushConfig(t.Context(), "r2"); err != nil {
		t.Fatal(err)
	}
	if c := e.config(t, "r2"); c.Network.IPCheck != protocol.IPCheckSkip {
		t.Fatalf("legacy on the wire = %q", c.Network.IPCheck)
	}
}

// AC 2, 4: the Control Plane judges the report itself, ranks the runner last and alerts once per change, without addresses.
func TestFailingCheckAlertsOnceAndRanksLast(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.set(t, "r1", "check", "203.0.113.7", false)
	if g := e.gate(t, "r1", true); !g.Blocked {
		t.Fatalf("before any report: %+v", g)
	}
	for _, ip := range []string{"203.0.113.7", "198.51.100.1", "198.51.100.1", "203.0.113.7", "203.0.113.7"} {
		e.report(t, "r1", protocol.IPCheckOn, ip)
		if g := e.gate(t, "r1", true); g.Blocked || g.Failing != (ip != "203.0.113.7") {
			t.Fatalf("%s: %+v", ip, g)
		}
	}
	if got, want := e.alert.topics(), []string{app.TopicEgressCheckPassed, app.TopicEgressCheckFailed, app.TopicEgressCheckPassed}; !slices.Equal(got, want) {
		t.Fatalf("alerts = %v, want %v", got, want)
	}
	for _, m := range e.alert.msgs {
		if strings.Contains(string(m.Payload), "198.51.100.1") {
			t.Fatalf("an address in an alert: %s", m.Payload)
		}
	}
	for _, a := range e.audit.entries {
		for k, v := range a.Details {
			if strings.Contains(v, "198.51.100.1") {
				t.Fatalf("an observed address in the audit: %s %s=%s", a.Kind, k, v)
			}
		}
	}
}

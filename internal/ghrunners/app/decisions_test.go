package app

import (
	"bytes"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-224: a (compromised) agent must not flood the decision log and the audit through runner.workloads.status.

func decisionStatus(ds ...protocol.GovernorDecision) protocol.WorkloadsStatus {
	return protocol.WorkloadsStatus{Generation: 1, Decisions: ds}
}

func TestDecisionFloodIsLimitedPerNodeWithOneWarning(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	var logs bytes.Buffer
	f.svc.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	n := 0
	flood := func(node string) {
		for range (MaxNodeDecisions / protocol.MaxStatusDecisions) + 3 {
			var ds []protocol.GovernorDecision
			for range protocol.MaxStatusDecisions {
				n++
				ds = append(ds, protocol.GovernorDecision{ID: fmt.Sprintf("d%d", n), At: f.now.UnixMilli(), RunnerID: r.ID,
					Action: protocol.DecisionSuspend, Reason: protocol.Reasons[n%len(protocol.Reasons)]})
			}
			if err := f.svc.Status(t.Context(), node, decisionStatus(ds...)); err != nil {
				t.Fatal(err)
			}
		}
	}
	flood("nodea")
	if ds, _ := f.repo.Decisions(t.Context(), "nodea", 1000); len(ds) != MaxNodeDecisions {
		t.Fatalf("%d decisions stored in one window, limit %d", len(ds), MaxNodeDecisions)
	}
	if got := f.audit.count(KindAutoSuspended); got > MaxNodeDecisions {
		t.Fatalf("%d audit entries in one window", got)
	}
	sent := ((MaxNodeDecisions / protocol.MaxStatusDecisions) + 3) * protocol.MaxStatusDecisions
	if got := f.svc.DroppedDecisions("nodea"); got != int64(sent-MaxNodeDecisions) {
		t.Fatalf("dropped counter %d, want %d", got, sent-MaxNodeDecisions)
	}
	if w := strings.Count(logs.String(), "level=WARN"); w != 1 {
		t.Fatalf("%d warnings for one window:\n%s", w, logs.String())
	}
	// Another node has its own budget.
	if f.svc.DroppedDecisions("nodeb") != 0 {
		t.Fatal("another node's counter moved")
	}
	// The next window accepts decisions again (and warns again once).
	f.now = f.now.Add(DecisionWindow)
	flood("nodea")
	if ds, _ := f.repo.Decisions(t.Context(), "nodea", 1000); len(ds) != 2*MaxNodeDecisions {
		t.Fatalf("%d decisions stored after two windows", len(ds))
	}
	if w := strings.Count(logs.String(), "level=WARN"); w != 2 {
		t.Fatalf("%d warnings for two windows", w)
	}
}

func TestDecisionAuditOnlyOnTransitions(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	rs := f.deploy(t, 1, 2, "nodea")
	n := 0
	send := func(runnerID, action, reason string) {
		t.Helper()
		n++
		d := protocol.GovernorDecision{ID: fmt.Sprintf("d%d", n), At: f.now.UnixMilli(), RunnerID: runnerID, Action: action,
			Reason: reason}
		if err := f.svc.Status(t.Context(), "nodea", decisionStatus(d)); err != nil {
			t.Fatal(err)
		}
	}
	// The same suspension (class + reason) of one runner is audited once, whatever the exact action.
	send(rs[0].ID, protocol.DecisionSuspend, protocol.ReasonCPUPressure)
	send(rs[0].ID, protocol.DecisionSuspend, protocol.ReasonCPUPressure)
	send(rs[0].ID, protocol.DecisionDrain, protocol.ReasonCPUPressure)
	if got := f.audit.count(KindAutoSuspended); got != 1 {
		t.Fatalf("%d audit entries for one suspension", got)
	}
	// Every decision is still stored.
	if ds, _ := f.repo.Decisions(t.Context(), "nodea", 100); len(ds) != 3 {
		t.Fatalf("%d decisions stored", len(ds))
	}
	// A new reason is a transition.
	send(rs[0].ID, protocol.DecisionSuspend, protocol.ReasonMemoryPressure)
	if got := f.audit.count(KindAutoSuspended); got != 2 {
		t.Fatalf("a new reason was not audited: %d", got)
	}
	// Another runner (and the node itself) has its own state.
	send(rs[1].ID, protocol.DecisionSuspend, protocol.ReasonMemoryPressure)
	send("", protocol.DecisionSuspend, protocol.ReasonMemoryPressure)
	if got := f.audit.count(KindAutoSuspended); got != 4 {
		t.Fatalf("other subjects were deduplicated: %d", got)
	}
	// suspend → resume → resume → suspend: each change is audited once.
	send(rs[0].ID, protocol.DecisionResume, protocol.ReasonRecovered)
	send(rs[0].ID, protocol.DecisionResume, protocol.ReasonRecovered)
	send(rs[0].ID, protocol.DecisionSuspend, protocol.ReasonMemoryPressure)
	if s, r := f.audit.count(KindAutoSuspended), f.audit.count(KindAutoResumed); s != 5 || r != 1 {
		t.Fatalf("transitions audited: suspended %d resumed %d", s, r)
	}
}

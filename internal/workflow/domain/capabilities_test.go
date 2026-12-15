package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func knownCaps(c string) bool { return slices.Contains([]string{"docker", "git", "go", "node"}, c) }

// KIN-405 AC1: an unknown capability in a new plan is dropped, and the plan records which and where.
func TestDropUnknownCapabilitiesRecordsANote(t *testing.T) {
	t.Parallel()
	p := samplePlan()
	p.Steps[0].Capabilities = []string{"node-foo", "go"}
	p.Steps[1].Capabilities = []string{"node", "rust"}
	got := p.DropUnknownCapabilities(knownCaps)
	if !slices.Equal(got.Steps[0].Capabilities, []string{"go"}) || !slices.Equal(got.Steps[1].Capabilities, []string{"node"}) {
		t.Fatalf("capabilities = %v, %v", got.Steps[0].Capabilities, got.Steps[1].Capabilities)
	}
	want := []DroppedCapability{{Capability: "node-foo", Step: "backend"}, {Capability: "rust", Step: "frontend"}}
	if !slices.Equal(got.DroppedCapabilities, want) {
		t.Fatalf("dropped = %+v, want %+v", got.DroppedCapabilities, want)
	}
	if err := ValidatePlan(got, repos); err != nil {
		t.Fatalf("the cleaned plan is invalid: %v", err)
	}
	// Idempotent: a plan submitted again (a retry) keeps its note and drops nothing more.
	again := got.DropUnknownCapabilities(knownCaps)
	h1, _ := got.Hash()
	h2, _ := again.Hash()
	if h1 != h2 {
		t.Fatalf("dropping twice changed the plan: %+v", again.DroppedCapabilities)
	}
	j, _ := got.CanonicalJSON()
	if !strings.Contains(string(j), `"droppedCapabilities":[{"capability":"node-foo","step":"backend"},{"capability":"rust","step":"frontend"}]`) {
		t.Fatalf("canonical JSON = %s", j)
	}
}

func TestPlanWithoutUnknownCapabilitiesKeepsItsHash(t *testing.T) {
	t.Parallel()
	p := samplePlan()
	h1, _ := p.Hash()
	h2, _ := p.DropUnknownCapabilities(knownCaps).Hash()
	if h1 != h2 {
		t.Fatal("a plan with known capabilities only must not change")
	}
}

// The note is the platform's: a planner cannot write it.
func TestPlannerOutputCannotCarryDroppedCapabilities(t *testing.T) {
	t.Parallel()
	answer := `{"summary":"s","risk":"L1","maxParallel":1,"droppedCapabilities":[{"capability":"x","step":"a"}],` +
		`"steps":[{"key":"a","title":"A","repository":"api","scope":[],"dependsOn":[],"capabilities":[]}]}`
	p, err := ExtractPlan(answer)
	if err != nil || p.DroppedCapabilities != nil {
		t.Fatalf("ExtractPlan = %+v, %v", p.DroppedCapabilities, err)
	}
	p, ok, err := ProposedPlan(answer)
	if err != nil || !ok || p.DroppedCapabilities != nil {
		t.Fatalf("ProposedPlan = %+v, %v, %v", p.DroppedCapabilities, ok, err)
	}
	p, ok, err = ProposedPlan("```json\n" + answer + "\n```")
	if err != nil || !ok || p.DroppedCapabilities != nil {
		t.Fatalf("ProposedPlan (fenced) = %+v, %v, %v", p.DroppedCapabilities, ok, err)
	}
}

func TestValidatePlanChecksDroppedCapabilities(t *testing.T) {
	t.Parallel()
	p := samplePlan()
	p.DroppedCapabilities = []DroppedCapability{{Capability: "Bad Cap", Step: "backend"}}
	var v *ValidationError
	if err := ValidatePlan(p, repos); !errors.As(err, &v) || v.Field != "droppedCapabilities" {
		t.Fatalf("err = %v", err)
	}
}

// KIN-405 AC2: placement ignores what the platform does not know (stored plans), but still needs the known tools.
func TestMissingToolsNamesWhatNoRunnerHas(t *testing.T) {
	t.Parallel()
	cands := []RunnerCandidate{{ID: "r1", Tools: []string{"claude", "git"}, DiskHeavyAllowed: true},
		{ID: "r2", Tools: []string{"codex", "git", "go"}}}
	if got := MissingTools(cands, []string{"git", "go", "node", "docker"}); !slices.Equal(got, []string{"docker", "node"}) {
		t.Fatalf("MissingTools = %v", got)
	}
	if got := MissingTools(cands, nil); got != nil {
		t.Fatalf("MissingTools(nil) = %v", got)
	}
}

// AC4: the wait reason names the missing tools, and the blockers read them back.
func TestPickRouteNamesTheMissingTools(t *testing.T) {
	t.Parallel()
	cands := []RunnerCandidate{{ID: "r1", Tools: []string{"claude", "git"}, DiskHeavyAllowed: true}}
	_, _, why, ok := PickRoute(cands, []string{"node", "go", "git"}, nil, []AgentChoice{{Agent: "claude"}}, nil, nil)
	if ok || why.Code != WaitRunner || why.Detail != "waiting for a runner: no runner of this project has go, node" {
		t.Fatalf("reason = %+v, ok %v", why, ok)
	}
	if got, runner := ToolsMissingFrom(why); !slices.Equal(got, []string{"go", "node"}) || runner != "" {
		t.Fatalf("ToolsMissingFrom = %v %q", got, runner)
	}
	pinned := Reason{Code: WaitRunner, Detail: RunnerLacks("r-1", []string{"node"})}
	if got, runner := ToolsMissingFrom(pinned); !slices.Equal(got, []string{"node"}) || runner != "r-1" {
		t.Fatalf("pinned: ToolsMissingFrom = %v %q", got, runner)
	}
	for _, r := range []Reason{{Code: WaitRunner, Detail: DetailRunnersAtLimit}, {Code: WaitCLILimit, Detail: NoRunnerWith([]string{"go"})},
		{Code: WaitRunner, Detail: "waiting for a runner: no runner of this project has Go!, x"},
		{Code: WaitRunner, Detail: "waiting for runner a b: it holds this step's work but lacks node"},
		{Code: WaitRunner, Detail: "waiting for runner r1: it holds the step's work branch (implementation, review and fixes run there)"}} {
		if got, _ := ToolsMissingFrom(r); got != nil {
			t.Errorf("ToolsMissingFrom(%+v) = %v", r, got)
		}
	}
}

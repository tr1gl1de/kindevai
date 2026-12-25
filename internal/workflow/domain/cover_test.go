package domain_test

import (
	"maps"
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-653: a run over several projects goes to the runner that may serve the most of them, never with a project the
// runner, the project's CLIs or its network profile do not allow.

func box(id string) domain.RunnerCandidate {
	return domain.RunnerCandidate{ID: id, Tools: []string{"claude", "codex"}, DiskHeavyAllowed: true}
}

var claude, codex = domain.AgentChoice{Agent: "claude"}, domain.AgentChoice{Agent: "codex"}

func proj(id string, chain []domain.AgentChoice, runners ...domain.RunnerCandidate) domain.CoverProject {
	return domain.CoverProject{ID: id, Chain: chain, Runners: runners}
}

func TestPickCover(t *testing.T) {
	t.Parallel()
	both := []domain.AgentChoice{claude, codex}
	full := box("a")
	full.MaxParallel = 1
	none := domain.RunnerCandidate{ID: "a", Tools: []string{"claude"}}
	for name, c := range map[string]struct {
		in        domain.CoverInput
		runner    string
		agent     string
		covered   []string
		rep       string
		full      bool
		uncovered map[string]domain.UncoveredReason
	}{
		"one runner for all": {
			in:     domain.CoverInput{Projects: []domain.CoverProject{proj("p1", both, box("a"), box("b")), proj("p2", both, box("b"))}},
			runner: "b", agent: "claude", covered: []string{"p1", "p2"}, rep: "p1",
		},
		"the most projects, the rest told why": {
			in: domain.CoverInput{Projects: []domain.CoverProject{
				proj("p1", both, box("a")), proj("p2", both, box("a")), proj("p3", both, box("b")), proj("p4", both)}},
			runner: "a", agent: "claude", covered: []string{"p1", "p2"}, rep: "p1",
			uncovered: map[string]domain.UncoveredReason{"p3": domain.UncoveredOtherRunner, "p4": domain.UncoveredNoRunner},
		},
		"equal coverage keeps the previous runner": {
			in:     domain.CoverInput{Projects: []domain.CoverProject{proj("p1", both, box("a"), box("b"))}, PrevRunner: "b", PrevAgent: "claude"},
			runner: "b", agent: "claude", covered: []string{"p1"}, rep: "p1",
		},
		"coverage beats the previous runner": {
			in: domain.CoverInput{Projects: []domain.CoverProject{proj("p1", both, box("a"), box("b")), proj("p2", both, box("a"))},
				PrevRunner: "b", PrevAgent: "claude"},
			runner: "a", agent: "claude", covered: []string{"p1", "p2"}, rep: "p1",
		},
		"a CLI every project permits": {
			in:     domain.CoverInput{Projects: []domain.CoverProject{proj("p1", both, box("a")), proj("p2", []domain.AgentChoice{codex}, box("a"))}},
			runner: "a", agent: "codex", covered: []string{"p1", "p2"}, rep: "p1",
		},
		"a signed-out CLI covers nothing": {
			in: domain.CoverInput{Projects: []domain.CoverProject{proj("p1", []domain.AgentChoice{claude}, box("a"))},
				Cooling: func(string, string) bool { return true }},
			uncovered: map[string]domain.UncoveredReason{"p1": domain.UncoveredNoAgent},
		},
		"a runner without disk room": {
			in:        domain.CoverInput{Projects: []domain.CoverProject{proj("p1", both, none)}},
			uncovered: map[string]domain.UncoveredReason{"p1": domain.UncoveredNoRunner},
		},
		"strict network profiles are not mixed, the strict project names the run": {
			in: domain.CoverInput{Projects: []domain.CoverProject{proj("p1", both, box("a")), proj("p2", both, box("a")), proj("p3", both, box("a"))},
				Group: func(_, p, _ string) string { return map[string]string{"p2": "x", "p3": "y"}[p] }},
			runner: "a", agent: "claude", covered: []string{"p1", "p2"}, rep: "p2",
			uncovered: map[string]domain.UncoveredReason{"p3": domain.UncoveredOtherRunner},
		},
		"a busy runner is waited for, not narrowed around": {
			in: domain.CoverInput{Projects: []domain.CoverProject{proj("p1", both, full, box("b")), proj("p2", both, full)},
				Held: map[string]int{"a": 1}},
			runner: "a", agent: "claude", covered: []string{"p1", "p2"}, rep: "p1", full: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, uncovered := domain.PickCover(c.in)
			if got.Runner.ID != c.runner || got.Choice.Agent != c.agent || !slices.Equal(got.Projects, c.covered) ||
				got.Representative != c.rep || got.Full != c.full {
				t.Errorf("cover %+v", got)
			}
			if len(c.uncovered) == 0 && !got.Full {
				c.uncovered = map[string]domain.UncoveredReason{}
			}
			if !got.Full && !maps.Equal(uncovered, c.uncovered) {
				t.Errorf("uncovered %v, want %v", uncovered, c.uncovered)
			}
		})
	}
}

package domain

import (
	"cmp"
	"slices"
)

// Where a run over several projects may go (KIN-653, the main chat). What the run is told of a project may reach only a
// runner granted that project, through a CLI the project permits, under a network profile no weaker than the project's.

// CoverProject is what such a placement knows of one project.
type CoverProject struct {
	ID string
	// Runners are the online runners granted the project that answer chat turns.
	Runners []RunnerCandidate
	// Chain are the CLIs the project permits, in order.
	Chain []AgentChoice
}

// CoverInput is everything a placement over several projects is decided from.
type CoverInput struct {
	Projects []CoverProject
	Held     map[string]int
	// Cooling says a runner's CLI cannot answer now (usage limit, signed out); NearLimit ranks it lower. Optional.
	Cooling, NearLimit func(runnerID, agent string) bool
	// Group names the strict network profile of a project's runs on a runner, "" for an open one: two strict profiles
	// never share a run. Optional.
	Group func(runnerID, projectID, agent string) string
	// PrevRunner and PrevAgent ran the previous turn: preferred among equals, its CLI session lives there.
	PrevRunner, PrevAgent string
}

// Cover is the chosen runner and CLI and the projects the run may be told of; no projects: nothing can take it.
type Cover struct {
	Runner   RunnerCandidate
	Choice   AgentChoice
	Projects []string // in the input's order
	// Representative is the project the assignment names: one with the run's strict profile when there is one.
	Representative string
	// Full: the runner is at its parallel limit; wait for it rather than leave projects out.
	Full bool
}

// UncoveredReason says why a project is left out of a run.
type UncoveredReason string

// Reasons a project is left out.
const (
	UncoveredNoRunner    UncoveredReason = "no_runner"     // no online runner may serve it
	UncoveredNoAgent     UncoveredReason = "no_agent"      // none of its runners has a permitted CLI that can answer now
	UncoveredOtherRunner UncoveredReason = "other_machine" // it is served, but not together with the chosen ones
)

type coverOption struct {
	Cover
	group string
	prev  int // 0: the previous runner and CLI, 1: the previous runner, 2: another
	rank  int // the CLI's place in the covered projects' chains
}

// PickCover chooses the runner and CLI that may be told of the most projects, then the one with a free slot, then the
// previous turn's, then the CLI the projects prefer and the runner PickRunner would take. The result does not depend on
// the order of the runners. It also says why each project left out is.
func PickCover(in CoverInput) (Cover, map[string]UncoveredReason) {
	if in.Cooling == nil {
		in.Cooling = func(string, string) bool { return false }
	}
	if in.NearLimit == nil {
		in.NearLimit = func(string, string) bool { return false }
	}
	if in.Group == nil {
		in.Group = func(string, string, string) string { return "" }
	}
	type pair struct{ runner, agent string }
	type member struct {
		project, group string
		runner         RunnerCandidate
		choice         AgentChoice
		rank           int
	}
	pairs := map[pair][]member{}
	answers := map[string]bool{} // projects some runner can answer for
	online := map[string]bool{}  // projects some runner with room on disk serves
	for _, p := range in.Projects {
		for _, c := range p.Runners {
			if !c.DiskHeavyAllowed {
				continue
			}
			online[p.ID] = true
			for i, choice := range p.Chain {
				if !c.EligibleForCLI(choice.Agent, nil) || in.Cooling(c.ID, choice.Agent) {
					continue
				}
				k := pair{c.ID, choice.Agent}
				if slices.ContainsFunc(pairs[k], func(m member) bool { return m.project == p.ID }) {
					continue
				}
				answers[p.ID] = true
				pairs[k] = append(pairs[k], member{p.ID, in.Group(c.ID, p.ID, choice.Agent), c, choice, i})
			}
		}
	}
	var best *coverOption
	for k, members := range pairs {
		groups := map[string]bool{}
		for _, m := range members {
			if m.group != "" {
				groups[m.group] = true
			}
		}
		if len(groups) == 0 {
			groups[""] = true
		}
		for group := range groups {
			o := coverOption{group: group, prev: 2}
			for _, m := range members {
				if m.group != "" && m.group != group {
					continue
				}
				if len(o.Projects) == 0 || m.group != "" && o.Representative == "" {
					o.Runner, o.Choice = m.runner, m.choice
				}
				if m.group != "" && (o.Representative == "" || m.project < o.Representative) {
					o.Representative, o.Choice = m.project, m.choice
				}
				o.Projects = append(o.Projects, m.project)
				o.rank += m.rank
			}
			if o.Representative == "" {
				rep := slices.Index(o.Projects, slices.Min(o.Projects))
				o.Representative = o.Projects[rep]
				for _, m := range members {
					if m.project == o.Representative {
						o.Choice = m.choice // the model that project binds
					}
				}
			}
			if k.runner == in.PrevRunner {
				o.prev = 1
				if k.agent == in.PrevAgent {
					o.prev = 0
				}
			}
			o.Full = o.Runner.Full(in.Held[k.runner])
			o.Runner.NearLimit = in.NearLimit(k.runner, k.agent)
			if best == nil || compareCover(o, *best, in.Held) < 0 {
				best = &o
			}
		}
	}
	var out Cover
	if best != nil {
		out = best.Cover
	}
	uncovered := map[string]UncoveredReason{}
	for _, p := range in.Projects {
		switch {
		case slices.Contains(out.Projects, p.ID):
		case answers[p.ID]:
			uncovered[p.ID] = UncoveredOtherRunner
		case online[p.ID]:
			uncovered[p.ID] = UncoveredNoAgent
		default:
			uncovered[p.ID] = UncoveredNoRunner
		}
	}
	return out, uncovered
}

func compareCover(a, b coverOption, held map[string]int) int {
	flag := func(v bool) int {
		if v {
			return 1
		}
		return 0
	}
	if c := cmp.Or(cmp.Compare(len(b.Projects), len(a.Projects)), cmp.Compare(flag(a.Full), flag(b.Full)),
		cmp.Compare(a.prev, b.prev), cmp.Compare(a.rank, b.rank)); c != 0 {
		return c
	}
	if a.Runner.ID != b.Runner.ID {
		if better(a.Runner, b.Runner, held) {
			return -1
		}
		return 1
	}
	return cmp.Or(cmp.Compare(a.Choice.Agent, b.Choice.Agent), cmp.Compare(a.group, b.group))
}

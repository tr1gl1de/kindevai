package domain

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
)

// Step capabilities (KIN-405, KB KIN-A-15): a plan step names the runner tools it needs. Only the platform's known
// tools can ever be reported by a runner (protocol.StepCapabilities); the application layer passes that list in, as
// the domain imports nothing but the standard library.

// DroppedCapability is a capability the platform removed from a planner's step: no runner reports it.
type DroppedCapability struct {
	Capability string `json:"capability"`
	Step       string `json:"step"` // the step's key
}

func normDropped(ds []DroppedCapability) []DroppedCapability {
	if len(ds) == 0 {
		return nil
	}
	out := make([]DroppedCapability, 0, len(ds))
	for _, d := range ds {
		out = append(out, DroppedCapability{Capability: strings.TrimSpace(d.Capability), Step: strings.TrimSpace(d.Step)})
	}
	slices.SortFunc(out, func(a, b DroppedCapability) int {
		return cmp.Or(strings.Compare(a.Step, b.Step), strings.Compare(a.Capability, b.Capability))
	})
	return slices.Compact(out)
}

// DropUnknownCapabilities returns the normalized plan without the capabilities known rejects, each recorded in
// DroppedCapabilities next to the ones dropped before (so a plan submitted again keeps its note and hash).
func (p Plan) DropUnknownCapabilities(known func(string) bool) Plan {
	n := p.Normalize()
	for i := range n.Steps {
		s := &n.Steps[i]
		s.Capabilities = slices.DeleteFunc(s.Capabilities, func(c string) bool {
			if known(c) {
				return false
			}
			n.DroppedCapabilities = append(n.DroppedCapabilities, DroppedCapability{Capability: c, Step: s.Key})
			return true
		})
	}
	n.DroppedCapabilities = normDropped(n.DroppedCapabilities)
	return n
}

// noRunnerWith starts the WAITING(runner) detail of a step that needs tools no runner of the project has.
const noRunnerWith = "waiting for a runner: no runner of this project has "

// NoRunnerWith is the WAITING(runner) detail naming the tools no runner of the project has.
func NoRunnerWith(tools []string) string { return noRunnerWith + strings.Join(tools, ", ") }

// pinnedLacks words the WAITING(runner) detail of a step pinned to a runner (its review and fix rounds) that lacks
// tools: only that runner can take it, so only it needs them.
const (
	pinnedPrefix = "waiting for runner "
	pinnedLacks  = ": it holds this step's work but lacks "
)

var runnerIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// RunnerLacks is the WAITING(runner) detail naming the tools the runner holding a pinned step lacks.
func RunnerLacks(runnerID string, tools []string) string {
	return pinnedPrefix + runnerID + pinnedLacks + strings.Join(tools, ", ")
}

// ToolsMissingFrom reads the tools back from a NoRunnerWith or RunnerLacks reason, with the runner for the latter
// ("": any runner of the project); nil for any other reason.
func ToolsMissingFrom(r Reason) (tools []string, runnerID string) {
	if r.Code != WaitRunner {
		return nil, ""
	}
	rest, ok := strings.CutPrefix(r.Detail, noRunnerWith)
	if !ok {
		pinned, found := strings.CutPrefix(r.Detail, pinnedPrefix)
		if runnerID, rest, ok = strings.Cut(pinned, pinnedLacks); !found || !ok || !runnerIDRe.MatchString(runnerID) {
			return nil, ""
		}
	}
	tools = strings.Split(rest, ", ")
	if len(tools) > maxListItems || slices.ContainsFunc(tools, func(t string) bool { return !capabilityRe.MatchString(t) }) {
		return nil, ""
	}
	return tools, runnerID
}

// MissingTools are the capabilities of caps that no candidate reports, sorted; nil when every one is reported by
// some runner.
func MissingTools(cands []RunnerCandidate, caps []string) []string {
	var out []string
	for _, c := range caps {
		if !slices.ContainsFunc(cands, func(r RunnerCandidate) bool { return slices.Contains(r.Tools, c) }) && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	slices.Sort(out)
	return out
}

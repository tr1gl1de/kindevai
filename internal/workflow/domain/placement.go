package domain

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// RunnerCandidate is a runner the scheduler may give a project's steps to: the runners context already checked it is
// APPROVED, granted the project and online (connected, not UNREACHABLE).
type RunnerCandidate struct {
	ID    string
	Tools []string // capability names the runner reported (e.g. "git", "claude")
	// Installable are the tools the runner does not have and installs by itself before the step's CLI starts (go,
	// node, npm): a step that needs one is placed there as if the runner had it, after the runners that do. The
	// scheduler empties it when the project's Owner turned the install off or the install failed there
	// (WithoutInstall). CapabilitiesAt is when the runner last reported its tools (zero: unknown).
	Installable    []string
	CapabilitiesAt time.Time
	installs       int // PickRunner: how many of the step's capabilities the runner would have to install
	// held: an SDK install the runner tried for the step failed and still holds (Step.WithoutFailedInstalls): the
	// runner takes no attempt of it.
	held bool
	// DiskHeavyAllowed is false while one of the runner's volumes is critical (KIN-20): no new step goes there,
	// because every step works in a git worktree on the runner's disk.
	DiskHeavyAllowed bool
	// Disk is the highest alert level of the runner's volumes below critical (KIN-76): a fuller disk ranks lower.
	Disk DiskLevel
	// MaxParallel is the runner's parallel-step limit (KIN-76: declared by the runner); 0 = no limit.
	MaxParallel int
	// RecentFailures counts the runner's attempts that FAILED or were lost (UNKNOWN) within FailureWindow (KIN-76).
	RecentFailures int
	// NearLimit: a fresh usage snapshot shows the CLI being routed at 90% or more of a limit window on this runner
	// (KIN-142); set by PickRoute per CLI. Such a runner ranks below the others for that CLI.
	NearLimit bool
	// NoAI: the runner gets no AI CLI step, because the Owner has not confirmed its public IPv4 nor skipped the check, or
	// its agent cannot apply it (KIN-289). Steps without a CLI still run there. EgressFailing: the check does not pass
	// now, so the runner ranks after the others (it would refuse to start the CLI).
	NoAI          bool
	EgressFailing bool
	// ReadsOthers: its agent can copy the project's other repositories for reading (KIN-329).
	ReadsOthers bool
	// Merges: its agent merges the integration branch for a conflict resolution (KIN-389); a resolution's merging
	// attempt waits for such a runner.
	Merges bool
	// Chats: its agent runs task chat turns read-only with a token cap (KIN-418, execution.assign.chat); a chat turn
	// is never sent to another runner (KIN-419).
	Chats bool
}

// DiskLevel ranks a runner's disk for placement (KB KIN-A-26 levels; critical excludes the runner instead).
type DiskLevel int

const (
	DiskOK DiskLevel = iota
	DiskWarning
	DiskHigh
)

// FailureWindow and FailingAttempts decide when a runner is failing (KIN-76, KB KIN-A-14): FailingAttempts or more
// failed or lost attempts within the last FailureWindow. A failing runner stays eligible but ranks after the others.
const (
	FailureWindow   = time.Hour
	FailingAttempts = 2
)

// DetailRunnersAtLimit is the WAITING(runner) detail when only runners at their parallel-step limit could take a step.
const DetailRunnersAtLimit = "waiting for a runner: every runner that can take this step is at its parallel-step limit"

// DetailEgressUndecided is the WAITING(runner) detail when the runners able to take an AI step wait for the Owner's
// decision about their public address.
const DetailEgressUndecided = "waiting for the Owner: confirm the public IPv4 of a runner of this project on its page, or choose to skip the check there (a confirmed runner starts once it reports its address)"

// EligibleForCLI is Eligible for a step of the AI CLI agent.
func (c RunnerCandidate) EligibleForCLI(agent string, caps []string) bool {
	return !c.NoAI && c.Eligible(append(slices.Clip(caps), agent))
}

// Eligible reports whether the runner may take a step needing caps: it has every capability, or can install the
// ones it lacks, and disk headroom.
func (c RunnerCandidate) Eligible(caps []string) bool {
	return c.DiskHeavyAllowed && !c.held && !slices.ContainsFunc(caps, func(x string) bool { return !c.Provides(x) })
}

// Provides reports a capability the runner has or can install.
func (c RunnerCandidate) Provides(capability string) bool {
	return slices.Contains(c.Tools, capability) || slices.Contains(c.Installable, capability)
}

// Installs are the capabilities of caps the runner lacks and would install, each once, sorted.
func (c RunnerCandidate) Installs(caps []string) []string {
	var out []string
	for _, x := range caps {
		if !slices.Contains(c.Tools, x) && slices.Contains(c.Installable, x) && !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	slices.Sort(out)
	return out
}

// WithoutInstall is the runner as placement sees it when it may install nothing: only the tools it has count.
func (c RunnerCandidate) WithoutInstall() RunnerCandidate {
	c.Installable = nil
	return c
}

// Full reports whether the runner holds as many steps as its limit allows (held: its held steps).
func (c RunnerCandidate) Full(held int) bool { return c.MaxParallel > 0 && held >= c.MaxParallel }

// Failing reports whether the runner failed recently enough to rank after the others.
func (c RunnerCandidate) Failing() bool { return c.RecentFailures >= FailingAttempts }

// AtLimit reports whether an eligible runner for caps exists but each one of them is at its limit.
func AtLimit(cands []RunnerCandidate, caps []string, held map[string]int) bool {
	full := false
	for _, c := range cands {
		if !c.Eligible(caps) {
			continue
		}
		if !c.Full(held[c.ID]) {
			return false
		}
		full = true
	}
	return full
}

// PickRunner chooses the runner for a step needing caps (KIN-65, KIN-76): among the eligible candidates below their
// parallel-step limit, a runner whose egress address check passes first (KIN-289), then one that is not failing, then one whose CLI is not near its usage limit (KIN-142), then the one that has to install the fewest of the step's tools, then the one whose disk is least full (ok, warning, high),
// then the one holding the fewest steps (held: CLAIMED, RUNNING or unknown attempts per runner id, including
// assignments made earlier in the same pass), ties broken by the smallest id. The choice is deterministic and does
// not depend on the candidates' order; an ineligible or full runner is never picked however idle it is.
func PickRunner(cands []RunnerCandidate, caps []string, held map[string]int) (RunnerCandidate, bool) {
	var best RunnerCandidate
	found := false
	for _, c := range cands {
		if !c.Eligible(caps) || c.Full(held[c.ID]) {
			continue
		}
		c.installs = len(c.Installs(caps))
		if !found || better(c, best, held) {
			best, found = c, true
		}
	}
	return best, found
}

// better orders two eligible runners for placement.
func better(a, b RunnerCandidate, held map[string]int) bool {
	switch {
	case a.EgressFailing != b.EgressFailing:
		return !a.EgressFailing
	case a.Failing() != b.Failing():
		return !a.Failing()
	case a.NearLimit != b.NearLimit:
		return !a.NearLimit
	case a.installs != b.installs:
		return a.installs < b.installs // a runner that has the tools goes before one that would install them
	case a.Disk != b.Disk:
		return a.Disk < b.Disk
	case held[a.ID] != held[b.ID]:
		return held[a.ID] < held[b.ID]
	default:
		return strings.Compare(a.ID, b.ID) < 0
	}
}

// AgentChoice is an AI CLI with its model ("" = the CLI's default) that routing may run a step with (KIN-33).
type AgentChoice struct {
	Agent string
	Model string
}

// Cooling is a runner's CLI held after cli_limit (KIN-79, KIN-83): until when, or (NeedsOwner) until the Owner
// marks it ready again after logging it in or fixing its billing.
type Cooling struct {
	Until      time.Time
	NeedsOwner bool
}

// PickRoute chooses the CLI and runner for a step (KIN-33, KB KIN-A-15 routing: … → Role binding → Runner
// capabilities → Session availability): the first choice of the permitted chain for which an eligible runner
// (PickRunner: capabilities, disk, least load; not one without AI work, NoAI) has the CLI installed and is not held on it after a usage limit or a
// logout (cli_limit). When nothing fits, the reason says why: every runner with a CLI of the chain is held
// (cli_limit: the earliest reset, or the Owner's action when only that lifts them) or no runner has any of them
// (runner). nearLimit (nil: none) reports a runner's CLI at 90% or more of a usage window (KIN-142): among the
// runners for that CLI it ranks below the others, but is never skipped.
func PickRoute(cands []RunnerCandidate, caps []string, held map[string]int, chain []AgentChoice,
	cooling func(runnerID, agent string) (Cooling, bool), nearLimit func(runnerID, agent string) bool) (RunnerCandidate, AgentChoice, Reason, bool) {
	if cooling == nil {
		cooling = func(string, string) (Cooling, bool) { return Cooling{}, false }
	}
	if nearLimit == nil {
		nearLimit = func(string, string) bool { return false }
	}
	if missing := MissingTools(cands, caps); len(cands) > 0 && len(missing) > 0 {
		// KIN-405: no runner has a tool the step needs: nothing else is worth saying until one has it.
		return RunnerCandidate{}, AgentChoice{}, Reason{Code: WaitRunner, Detail: NoRunnerWith(missing)}, false
	}
	var limited, owner []string
	var reset time.Time
	atLimit, undecided := false, false
	for _, c := range chain {
		var ok []RunnerCandidate
		for _, r := range cands {
			if !r.EligibleForCLI(c.Agent, caps) {
				undecided = undecided || r.NoAI && r.Eligible(append(slices.Clip(caps), c.Agent))
				continue
			}
			if h, cool := cooling(r.ID, c.Agent); cool {
				if !slices.Contains(limited, c.Agent) {
					limited = append(limited, c.Agent)
				}
				switch {
				case h.NeedsOwner:
					owner = append(owner, c.Agent+" on runner "+r.ID)
				case reset.IsZero() || h.Until.Before(reset):
					reset = h.Until
				}
				continue
			}
			r.NearLimit = nearLimit(r.ID, c.Agent)
			ok = append(ok, r)
		}
		if r, found := PickRunner(ok, caps, held); found {
			return r, c, Reason{}, true
		}
		atLimit = atLimit || AtLimit(ok, caps, held)
	}
	if len(limited) > 0 && reset.IsZero() {
		return RunnerCandidate{}, AgentChoice{}, Reason{Code: WaitCLILimit, Detail: fmt.Sprintf(
			"waiting for the Owner: %s logged out or refused by billing; log the CLI in on the runner (or fix its billing), then mark it ready again on the Agents page",
			strings.Join(owner, ", "))}, false
	}
	if len(limited) > 0 {
		return RunnerCandidate{}, AgentChoice{}, Reason{Code: WaitCLILimit, Detail: fmt.Sprintf(
			"waiting for a CLI limit to reset: %s: usage limit on every runner that has it, earliest reset %s",
			strings.Join(limited, ", "), reset.UTC().Format("2006-01-02 15:04 UTC"))}, false
	}
	if atLimit {
		return RunnerCandidate{}, AgentChoice{}, Reason{Code: WaitRunner, Detail: DetailRunnersAtLimit}, false
	}
	if undecided {
		return RunnerCandidate{}, AgentChoice{}, Reason{Code: WaitRunner, Detail: DetailEgressUndecided}, false
	}
	agents := make([]string, 0, len(chain))
	for _, c := range chain {
		if !slices.Contains(agents, c.Agent) {
			agents = append(agents, c.Agent)
		}
	}
	return RunnerCandidate{}, AgentChoice{}, Reason{Code: WaitRunner, Detail: fmt.Sprintf(
		"waiting for a runner: no approved, online runner of this project has a permitted CLI (%s) with the step's capabilities and disk space",
		strings.Join(agents, ", "))}, false
}

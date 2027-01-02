package domain

import (
	"strings"
	"time"
)

// Agent autonomy (KIN-291, KB KIN-A-20): what the Owner lets the platform do without asking, per project and, where
// set, per repository. The zero value asks, which is the behaviour of every project without a setting. It never lifts
// the independent review, a red CI, the sandbox or the network checks, and there is no
// setting for merging or pushing to main/master: the platform cannot do that at all, only open a pull request there.
// Since KIN-514 nothing is asked before a start (only a task's "ask me" and a pause hold it) and files beyond the plan
// scope do not stop a step; the risk of the files really changed gates the merge into dev instead.

// Autonomy is one setting's switches. Risk levels L0/L1 start and merge by the risk policy with or without it.
type Autonomy struct {
	Start bool // vestigial: stored and read, but ignored for starts since KIN-514 (a start is never asked about)
	Merge bool // merge into the integration branch without the Owner's approval
	// RequireCI never merges a repository that has no CI at all (KIN-436). Off, such a repository is merged like after
	// a green CI once the merge is allowed; a red, running or configured-but-silent check always holds the merge.
	RequireCI bool
	ReleasePR bool // after a merge, keep a pull request into main/master open (KIN-292); a person merges it
	// Bypass is full autonomy of the AI CLI (KIN-479): an implementer's CLI runs with its own permission prompts off
	// (--dangerously-skip-permissions and the like). The runner grants it only inside the verified strict-egress
	// sandbox and refuses the attempt elsewhere (KB KIN-A-21); reviewers, chats and planners never get it, and the
	// repository's deny rules still hold. Like RequireCI it is no level of autonomy, so it never changes the preset.
	Bypass bool
	// AutoDecide (KIN-482): when the agent asks for a decision, take the option it recommends instead of waiting for
	// the Owner. Only a choice with a recommendation on an L0/L1 plan; a confirmation, an L2/L3 plan (where the
	// Owner's own answer needs a step-up) or a request without a recommendation always waits. A per-decision rule,
	// like Bypass it never changes the preset.
	AutoDecide bool
}

// Preset names a combination in plain words.
type Preset string

// Presets.
const (
	PresetAsk    Preset = "ask"
	PresetDev    Preset = "dev"
	PresetMain   Preset = "main"
	PresetCustom Preset = "custom"
)

// Preset is the preset the switches amount to. RequireCI describes the repository, Bypass how its CLI runs and
// AutoDecide how its questions are answered rather than a level of autonomy, so none makes a preset custom.
func (a Autonomy) Preset() Preset {
	a.RequireCI, a.Bypass, a.AutoDecide = false, false, false
	switch {
	case a == Autonomy{}:
		return PresetAsk
	case a.Start && a.Merge && a.ReleasePR:
		return PresetMain
	case a.Start && a.Merge:
		return PresetDev
	}
	return PresetCustom
}

// Level is what the UI and API call an autonomy (KIN-511): "With review" (the agent plans, implements and opens the
// pull request, the Owner merges) or "Full" (it also merges into dev and keeps a release PR into main open; only a
// person merges main). Custom is a stored combination that is neither, such as the legacy "dev" preset.
type Level string

// Levels.
const (
	LevelReview Level = "review"
	LevelFull   Level = "full"
	LevelCustom Level = "custom"
)

// Level is the level the switches amount to; like Preset it ignores RequireCI, Bypass and AutoDecide.
func (a Autonomy) Level() Level {
	a.RequireCI, a.Bypass, a.AutoDecide = false, false, false
	switch {
	case a == Autonomy{} || a == Autonomy{Start: true}:
		return LevelReview
	case a.Start && a.Merge && a.ReleasePR:
		return LevelFull
	}
	return LevelCustom
}

// LevelSwitches are the switches a saved level stores; custom stores nothing of its own (the zero value).
func LevelSwitches(l Level) Autonomy {
	switch l {
	case LevelReview:
		return Autonomy{Start: true}
	case LevelFull:
		return Autonomy{Start: true, Merge: true, ReleasePR: true}
	}
	return Autonomy{}
}

// ChatLevel reports a level the project chat may set: a closed list, so nothing but "With review" and "Full" is ever
// taken from a chat command or an orchestrator action. Custom is a description of stored switches, never a target.
func ChatLevel(l Level) bool { return l == LevelReview || l == LevelFull }

// AtLevel is a with the switches of level l and nothing else changed: RequireCI, Bypass and AutoDecide stay what they
// are. Review only ever switches off (the merge and the release PR), so it tightens whatever is stored; Full switches
// on exactly what LevelSwitches names. A level that is no ChatLevel changes nothing.
func (a Autonomy) AtLevel(l Level) Autonomy {
	switch l {
	case LevelReview:
		a.Merge, a.ReleasePR = false, false
	case LevelFull:
		a.Start, a.Merge, a.ReleasePR = true, true, true
	}
	return a
}

func (a Autonomy) and(b Autonomy) Autonomy {
	return Autonomy{Start: a.Start && b.Start, Merge: a.Merge && b.Merge,
		RequireCI: a.RequireCI || b.RequireCI, ReleasePR: a.ReleasePR && b.ReleasePR, Bypass: a.Bypass && b.Bypass,
		AutoDecide: a.AutoDecide && b.AutoDecide}
}

// AutonomySetting is a stored setting with who set it and when.
type AutonomySetting struct {
	Autonomy
	ByID string // user id
	By   string // login at that time
	At   time.Time
}

// ProjectAutonomy is a project's setting and its repositories' own ones (by full name).
type ProjectAutonomy struct {
	Project      AutonomySetting
	Repositories map[string]AutonomySetting
	MemberPermit *Hold // stored apart (KIN-384)
}

// RepositoryKey is how a repository's setting is keyed: GitHub names ignore case.
func RepositoryKey(fullName string) string { return strings.ToLower(strings.TrimSpace(fullName)) }

// For is the setting in force for work on repos: a repository's own value replaces the project's, and of several
// repositories the strictest decides. No repository means nothing is known about the work: it asks. Who and when are
// those of the latest setting involved.
func (p ProjectAutonomy) For(repos ...string) AutonomySetting {
	var out AutonomySetting
	for i, r := range repos {
		s := p.Project
		for name, own := range p.Repositories {
			if RepositoryKey(name) == RepositoryKey(r) {
				s = own
			}
		}
		if i == 0 {
			out = s
			continue
		}
		all := out.and(s.Autonomy)
		if s.At.After(out.At) {
			out = s
		}
		out.Autonomy = all
	}
	return out
}

// Hold is a project's pause or a task's "ask me on this one": who set it and when.
type Hold struct {
	ByID string
	By   string
	At   time.Time
}

// AutoAction is something the platform did without asking.
type AutoAction string

// Automatic actions.
const (
	AutoStart          AutoAction = "start"
	AutoMerge          AutoAction = "merge"
	AutoMergeWithoutCI AutoAction = "merge_without_ci"
	AutoReleasePR      AutoAction = "release_pr"
	// AutoDecision: the agent's recommended option was taken for its decision request (KIN-482).
	AutoDecision AutoAction = "decision"
)

// AutoActionRecord keeps an automatic action with the setting that allowed it.
type AutoActionRecord struct {
	ID         string
	ProjectID  string
	TaskID     string
	Revision   int
	Action     AutoAction
	Repository string // "" for a start
	Head       string // the merged commit's head; the decision request's id for a decision; "" for a start
	URL        string // the pull request of a release_pr
	EnabledBy  string
	EnabledAt  time.Time
	At         time.Time
}

// ByOwner reports a decision a person made, as opposed to a grant of the risk policy.
func (a Approval) ByOwner() bool {
	return (a.State == StateApproved || a.State == StateRejected) && (a.ApproverID != "" || a.Approver != PolicyApprover)
}

// Exposure is why unattended work in a project needs a warning: text of outsiders can reach its agents.
type Exposure string

// Exposures.
const (
	ExposurePublicRepository  Exposure = "public_repository"
	ExposureUnknownVisibility Exposure = "unknown_visibility" // not read from GitHub yet
	ExposureExternalTracker   Exposure = "external_tracker"   // YouTrack: the platform does not know who may write there
	// ExposureCLIPermissionBypass is the warning of switching the AI CLI's permission bypass on (KIN-479): always
	// confirmed, whatever else the project exposes.
	ExposureCLIPermissionBypass Exposure = "cli_permission_bypass"
)

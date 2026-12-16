package domain

import (
	"encoding/json"
	"slices"
)

// SettingsApproval is the Owner's approval of widening lines of a repository settings file (KIN-425), as the assignment
// carries it: the file's repository-relative Path, the SHA-256 (lower-case hex) of the content it was approved for, and
// the allow lines approved. The runner applies it only to the file it read itself from the base's head, when the path
// and the hash are exactly these, and only for lines that file has (EffectiveRules): a changed file is a new hash and
// the approval stops applying. Only Claude's allow lines can be approved; a Codex sandbox or network widening cannot.
type SettingsApproval struct {
	Path   string
	SHA256 string
	Allow  []string
}

// approvedLine reports whether an approval for the exact hash of the repository's Claude settings file names line.
func approvedLine(repo RepoRules, approvals []SettingsApproval, line string) bool {
	if !ValidClaudeRule(line) {
		return false
	}
	hash := ""
	for _, f := range repo.Files {
		if f.Path == RepoClaudeSettings {
			hash = f.SHA256
		}
	}
	if !validHash(hash) {
		return false
	}
	for _, a := range approvals {
		if a.Path == RepoClaudeSettings && a.SHA256 == hash && slices.Contains(a.Allow, line) {
			return true
		}
	}
	return false
}

func validHash(h string) bool {
	if len(h) != 64 {
		return false
	}
	for _, c := range h {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Bounds of a SettingsReport: lines per list, the length of one line (a longer one is left out and counted, never cut:
// an approval names lines exactly) and the size of all lines together, so that the report fits the agent report.
const (
	MaxReportLines = 32
	MaxReportLine  = 256
	MaxReportBytes = 8 << 10
)

// SettingsLayer is one layer of agent settings as reported: Claude's permission lines and Codex's sandbox and network.
type SettingsLayer struct {
	Allow        []string `json:"allow,omitempty"`
	Deny         []string `json:"deny,omitempty"`
	Ask          []string `json:"ask,omitempty"`
	CodexSandbox string   `json:"codexSandbox,omitempty"`
	CodexNetwork *bool    `json:"codexNetwork,omitempty"`
}

// SettingsReport is what an attempt made of the agent settings (KIN-425), for the panel: the repository's settings
// files and their hashes, its sanitised lines (the panel shows what narrows and what was dropped), the allow lines
// dropped and those kept by an approval, and the machine's permission lines. Bounded (MaxReportLines, MaxReportLine,
// MaxReportBytes); More counts the lines left out.
type SettingsReport struct {
	RepoFiles []SettingsDigest `json:"repoFiles,omitempty"`
	Repo      SettingsLayer    `json:"repo"`
	Machine   SettingsLayer    `json:"machine"`
	Dropped   []string         `json:"dropped,omitempty"`
	Approved  []string         `json:"approved,omitempty"`
	More      int              `json:"more,omitempty"`
	// Mode is the permission mode the CLI ran in: allow lines (and so approvals) apply only in safe mode, and only to
	// Claude; elsewhere an approved line is reported as dropped.
	Mode Permissions `json:"mode,omitempty"`
}

// NewSettingsReport builds the report of rules (EffectiveRules of repo and machine) for a run of agent in mode p.
func NewSettingsReport(repo RepoRules, machine MachineRules, rules AgentRules, agent string, p Permissions) SettingsReport {
	r := SettingsReport{RepoFiles: slices.Clone(repo.Files), Mode: p}
	if agent != AgentClaude || p != PermissionsSafe { // no allow line reaches the CLI (Claude.Args, Codex): none applied
		rules.Dropped, rules.Approved = append(slices.Clone(rules.Dropped), rules.Approved...), nil
	}
	budget := MaxReportBytes
	take := func(lines []string) []string {
		var out []string
		for _, l := range lines {
			if len(out) == MaxReportLines || len(l) > MaxReportLine || len(l) > budget {
				r.More++
				continue
			}
			budget -= len(l)
			out = append(out, l)
		}
		return out
	}
	// The lines an Owner decides about first: they must not give way to the others.
	r.Dropped, r.Approved = take(rules.Dropped), take(rules.Approved)
	r.Repo = SettingsLayer{Allow: take(repo.Claude.Allow), Deny: take(repo.Claude.Deny), Ask: take(repo.Claude.Ask),
		CodexSandbox: repo.Codex.SandboxMode, CodexNetwork: repo.Codex.NetworkAccess}
	r.Machine = SettingsLayer{Allow: take(machine.Claude.Allow), Deny: take(machine.Claude.Deny), Ask: take(machine.Claude.Ask),
		CodexSandbox: machine.Codex.SandboxMode, CodexNetwork: machine.Codex.NetworkAccess}
	return r
}

// Empty reports whether there is nothing to report.
func (r SettingsReport) Empty() bool {
	x := r
	x.Mode = ""
	b, _ := json.Marshal(x)
	e, _ := json.Marshal(SettingsReport{})
	return string(b) == string(e)
}

// Size is the report's JSON size.
func (r SettingsReport) Size() int {
	b, _ := json.Marshal(r)
	return len(b)
}

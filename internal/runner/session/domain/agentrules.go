package domain

import (
	"fmt"
	"slices"
	"strings"
)

// AgentRules are the repository's agent settings as the CLI gets them (KIN-424): effective = platform floor ∩ the
// runner machine's settings ∩ the repository's narrowing. The floor is the permission mode's own flags (safe,
// read-only, bypass in the strict sandbox) and the platform's deny lines; the machine's settings (the operator's, trusted)
// are loaded by the CLI itself from its HOME; these rules add only what the repository narrows:
//
//   - Claude: the repository's deny and ask lines; an allow line only when the machine already allows it (the same
//     line or the bare tool), so it changes nothing the operator did not grant. A dropped allow line is counted.
//   - Codex: sandbox_mode read-only and sandbox_workspace_write.network_access false; a wider sandbox or network on
//     is dropped.
//
// Merge points: the owner's approval of a repository file's widening lines (KIN-425) and the operator's own hooks and
// MCP servers (KIN-437) are separate inputs of EffectiveRules / the dialects; nothing here may ever widen (Check).
type AgentRules struct {
	Claude       ClaudeRules `json:"claude"`
	Codex        CodexRules  `json:"codex"`
	DroppedAllow int         `json:"droppedAllow,omitempty"` // repository allow lines the machine does not grant
	// Dropped are those lines; Approved the repository allow lines kept only because the Owner approved them for the
	// exact content of the settings file (KIN-425). Both are for the attempt's report.
	Dropped  []string `json:"dropped,omitempty"`
	Approved []string `json:"approved,omitempty"`
}

// MaxCLIArg bounds one command-line argument of a CLI: Linux caps one at 128 KiB (MAX_ARG_STRLEN). Claude gets all its
// rules in the one --settings JSON; a command whose argument is longer fails the attempt rather than lose a deny line.
const MaxCLIArg = 120 << 10

// Empty reports whether the rules change nothing.
func (r AgentRules) Empty() bool { return r.Claude.Empty() && r.Codex.Empty() }

// EffectiveRules intersects the repository's sanitised rules with the machine's settings (see AgentRules). An allow
// line the machine does not grant is kept only when one of approvals names RepoClaudeSettings with the SHA-256 of the
// very file the rules were read from and that line (approvedLine); everything else in an approval is ignored.
func EffectiveRules(repo RepoRules, machine MachineRules, approvals ...SettingsApproval) AgentRules {
	out := AgentRules{Claude: ClaudeRules{Deny: slices.Clone(repo.Claude.Deny), Ask: slices.Clone(repo.Claude.Ask)}}
	for _, a := range repo.Claude.Allow {
		switch {
		case machineAllows(machine.Claude.Allow, a):
			out.Claude.Allow = append(out.Claude.Allow, a)
		case approvedLine(repo, approvals, a):
			out.Claude.Allow = append(out.Claude.Allow, a)
			out.Approved = append(out.Approved, a)
		default:
			out.Dropped = append(out.Dropped, a)
			out.DroppedAllow++
		}
	}
	if repo.Codex.SandboxMode == CodexReadOnly {
		out.Codex.SandboxMode = CodexReadOnly
	}
	if n := repo.Codex.NetworkAccess; n != nil && !*n {
		off := false
		out.Codex.NetworkAccess = &off
	}
	return out
}

// machineAllows reports whether the machine's allow lines already grant rule, a valid rule: a machine line identical
// to it, or the bare tool name of it ("Bash" grants "Bash(npm test)"). Specifier patterns are not reasoned about
// ("Bash(npm:*)" or "Bash(*)" grant no other line): dropping a redundant line changes nothing, keeping a wider one would
// widen.
func machineAllows(machine []string, rule string) bool {
	if !ValidClaudeRule(rule) {
		return false
	}
	for _, m := range machine {
		if m == rule || ValidClaudeRule(m) && !strings.Contains(m, "(") && strings.HasPrefix(rule, m+"(") {
			return true
		}
	}
	return false
}

// Check refuses rules that could widen: an invalid rule, more than MaxSettingsRules in a list, a Codex sandbox other
// than read-only, network access on. It does not know the machine's settings (that allow lines are granted already is
// EffectiveRules') nor the permission mode: the size of what a CLI gets is bounded where its arguments are built
// (MaxCLIArg). Lists are checked in allow, deny, ask order, so the error is the same every time.
func (r AgentRules) Check() error {
	for _, l := range []struct {
		name string
		list []string
	}{{"allow", r.Claude.Allow}, {"deny", r.Claude.Deny}, {"ask", r.Claude.Ask}} {
		if len(l.list) > MaxSettingsRules {
			return fmt.Errorf("too many %s rules", l.name)
		}
		for _, x := range l.list {
			if !ValidClaudeRule(x) {
				return fmt.Errorf("an invalid %s rule", l.name)
			}
		}
	}
	if r.Codex.SandboxMode != "" && r.Codex.SandboxMode != CodexReadOnly {
		return fmt.Errorf("codex sandbox %q widens", r.Codex.SandboxMode)
	}
	if r.Codex.NetworkAccess != nil && *r.Codex.NetworkAccess {
		return fmt.Errorf("codex network access widens")
	}
	return nil
}

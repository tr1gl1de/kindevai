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
}

// MaxAgentRulesBytes bounds the text of all rules together: Claude gets them in one command-line argument, which Linux
// caps at 128 KiB (JSON escaping at most doubles a rule). Rules over it fail the attempt rather than lose a deny line.
const MaxAgentRulesBytes = 48 << 10

// Empty reports whether the rules change nothing.
func (r AgentRules) Empty() bool { return r.Claude.Empty() && r.Codex.Empty() }

// EffectiveRules intersects the repository's sanitised rules with the machine's settings (see AgentRules).
func EffectiveRules(repo RepoRules, machine MachineRules) AgentRules {
	out := AgentRules{Claude: ClaudeRules{Deny: slices.Clone(repo.Claude.Deny), Ask: slices.Clone(repo.Claude.Ask)}}
	for _, a := range repo.Claude.Allow {
		if machineAllows(machine.Claude.Allow, a) {
			out.Claude.Allow = append(out.Claude.Allow, a)
		} else {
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

// machineAllows reports whether the machine's allow lines already grant rule: the same line, or the bare tool for any
// use of it. Specifier patterns are not reasoned about (a narrower line under "Bash(npm:*)" is dropped): dropping a
// redundant line changes nothing, keeping a wider one would widen.
func machineAllows(machine []string, rule string) bool {
	tool, _, _ := strings.Cut(rule, "(")
	for _, m := range machine {
		if m == rule || m == tool && !strings.Contains(m, "(") {
			return true
		}
	}
	return false
}

// Check refuses rules that could widen or not fit: an invalid or oversized rule list, all rules over
// MaxAgentRulesBytes, a Codex sandbox other than read-only, network access on. It does not know the machine's settings:
// that allow lines are granted already is EffectiveRules'.
func (r AgentRules) Check() error {
	total := 0
	for name, list := range map[string][]string{"allow": r.Claude.Allow, "deny": r.Claude.Deny, "ask": r.Claude.Ask} {
		if len(list) > MaxSettingsRules {
			return fmt.Errorf("too many %s rules", name)
		}
		for _, x := range list {
			if !ValidClaudeRule(x) {
				return fmt.Errorf("an invalid %s rule", name)
			}
			total += len(x)
		}
	}
	if total > MaxAgentRulesBytes {
		return fmt.Errorf("the rules exceed %d bytes", MaxAgentRulesBytes)
	}
	if r.Codex.SandboxMode != "" && r.Codex.SandboxMode != CodexReadOnly {
		return fmt.Errorf("codex sandbox %q widens", r.Codex.SandboxMode)
	}
	if r.Codex.NetworkAccess != nil && *r.Codex.NetworkAccess {
		return fmt.Errorf("codex network access widens")
	}
	return nil
}

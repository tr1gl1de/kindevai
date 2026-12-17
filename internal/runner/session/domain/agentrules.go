package domain

import (
	"fmt"
	"slices"
)

// AgentRules are the repository's agent settings as the CLI gets them (KIN-424, KIN-509): the owner connected the
// repository, so its settings are trusted for agent permissions and apply as they are (no widening classification, no
// approval). What the repository can never do is lower the owner's own floor: the permission mode's flags, the platform's
// deny lines and an enabled sandbox or proxy are set outside these rules. The machine's settings (the operator's) are
// loaded by the CLI itself from its HOME; the operator's hooks and MCP servers (KIN-437) are a separate input.
//
//   - Claude: the repository's allow, deny and ask lines.
//   - Codex: sandbox_mode read-only and sandbox_workspace_write.network_access false (the sanitiser keeps nothing wider).
type AgentRules struct {
	Claude ClaudeRules `json:"claude"`
	Codex  CodexRules  `json:"codex"`
}

// MaxCLIArg bounds one command-line argument of a CLI: Linux caps one at 128 KiB (MAX_ARG_STRLEN). Claude gets all its
// rules in the one --settings JSON; a command whose argument is longer fails the attempt rather than lose a deny line.
const MaxCLIArg = 120 << 10

// Empty reports whether the rules change nothing.
func (r AgentRules) Empty() bool { return r.Claude.Empty() && r.Codex.Empty() }

// EffectiveRules are the repository's sanitised rules, applied as they are (see AgentRules). The machine's settings are
// not folded in: the CLI loads them itself, and they only add to what the repository sets.
func EffectiveRules(repo RepoRules, _ MachineRules) AgentRules {
	out := AgentRules{Claude: ClaudeRules{Allow: slices.Clone(repo.Claude.Allow), Deny: slices.Clone(repo.Claude.Deny),
		Ask: slices.Clone(repo.Claude.Ask)}}
	if repo.Codex.SandboxMode == CodexReadOnly {
		out.Codex.SandboxMode = CodexReadOnly
	}
	if n := repo.Codex.NetworkAccess; n != nil && !*n {
		off := false
		out.Codex.NetworkAccess = &off
	}
	return out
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

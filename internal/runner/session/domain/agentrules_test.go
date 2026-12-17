package domain

import (
	"slices"
	"testing"
)

func ptr(b bool) *bool { return &b }

// AC (KIN-509): the repository's rules apply as they are: allow lines the machine does not grant are kept, with no
// approval argument, and Codex keeps read-only and network off.
func TestEffectiveRulesApplyRepoRulesAsTheyAre(t *testing.T) {
	t.Parallel()
	repo := RepoRules{
		Claude: ClaudeRules{
			Allow: []string{"Bash(npm test:*)", "Read", "WebFetch(domain:example.com)", "Bash(curl:*)", "mcp__x__y"},
			Deny:  []string{"Bash(rm:*)", "Read(./secrets/**)"},
			Ask:   []string{"Bash(git push:*)"},
		},
		Codex: CodexRules{SandboxMode: CodexReadOnly, NetworkAccess: ptr(false)},
	}
	machine := MachineRules{Claude: ClaudeRules{Allow: []string{"Bash(npm test:*)"}, Deny: []string{"Bash(sudo:*)"}}}
	got := EffectiveRules(repo, machine)
	if !slices.Equal(got.Claude.Allow, repo.Claude.Allow) {
		t.Errorf("allow = %q, want %q", got.Claude.Allow, repo.Claude.Allow)
	}
	if !slices.Equal(got.Claude.Deny, repo.Claude.Deny) || !slices.Equal(got.Claude.Ask, repo.Claude.Ask) {
		t.Errorf("deny/ask = %q / %q", got.Claude.Deny, got.Claude.Ask)
	}
	if got.Codex.SandboxMode != CodexReadOnly || got.Codex.NetworkAccess == nil || *got.Codex.NetworkAccess {
		t.Errorf("codex = %+v", got.Codex)
	}
	if err := got.Check(); err != nil {
		t.Errorf("check: %v", err)
	}
}

// The machine's own hooks and settings do not change what the repository's rules say (they are loaded by the CLI).
func TestEffectiveRules_MachineHooksStillMerged(t *testing.T) {
	t.Parallel()
	repo := RepoRules{Claude: ClaudeRules{Deny: []string{"Bash(rm:*)"}}}
	a := EffectiveRules(repo, MachineRules{})
	b := EffectiveRules(repo, MachineRules{Claude: ClaudeRules{Allow: []string{"Read"}, Deny: []string{"Bash(sudo:*)"}}})
	if !slices.Equal(a.Claude.Deny, b.Claude.Deny) || !slices.Equal(a.Claude.Allow, b.Claude.Allow) {
		t.Errorf("machine settings changed the repository's rules: %+v vs %+v", a, b)
	}
}

// Codex never gets a sandbox wider than read-only nor network on, whatever the repository says.
func TestEffectiveRulesCodexNeverWidens(t *testing.T) {
	t.Parallel()
	modes := []string{"", CodexReadOnly, CodexWorkspaceWrite, CodexDangerFullAccess, "Read-Only"}
	for _, rm := range modes {
		for _, rn := range []*bool{nil, ptr(false), ptr(true)} {
			got := EffectiveRules(RepoRules{Codex: CodexRules{SandboxMode: rm, NetworkAccess: rn}}, MachineRules{})
			if want := map[bool]string{true: CodexReadOnly}[rm == CodexReadOnly]; got.Codex.SandboxMode != want {
				t.Errorf("repo %q: sandbox %q", rm, got.Codex.SandboxMode)
			}
			if got.Codex.NetworkAccess != nil && *got.Codex.NetworkAccess {
				t.Errorf("repo %v: network on", rn)
			}
			if err := got.Check(); err != nil {
				t.Errorf("check: %v", err)
			}
		}
	}
}

// Check refuses rules that could widen whatever built them (defence in depth for AgentRequest.Rules).
func TestAgentRulesCheckRefusesWidening(t *testing.T) {
	t.Parallel()
	long := make([]string, MaxSettingsRules+1)
	for i := range long {
		long[i] = "Read"
	}
	for name, r := range map[string]AgentRules{
		"sandbox":      {Codex: CodexRules{SandboxMode: CodexWorkspaceWrite}},
		"danger":       {Codex: CodexRules{SandboxMode: CodexDangerFullAccess}},
		"network on":   {Codex: CodexRules{NetworkAccess: ptr(true)}},
		"invalid rule": {Claude: ClaudeRules{Deny: []string{"Bash(rm\n)"}}},
		"too many":     {Claude: ClaudeRules{Ask: long}},
	} {
		if r.Check() == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if (AgentRules{}).Check() != nil {
		t.Error("empty refused")
	}
	// The first list in allow, deny, ask order is named, every time.
	bad := AgentRules{Claude: ClaudeRules{Allow: []string{"x y"}, Deny: []string{"x y"}, Ask: []string{"x y"}}}
	for range 20 {
		if err := bad.Check(); err == nil || err.Error() != "an invalid allow rule" {
			t.Fatalf("check = %v", err)
		}
	}
}

// AgentRequest.Check validates its effective rules.
func TestAgentRequestChecksItsRules(t *testing.T) {
	t.Parallel()
	r := AgentRequest{Agent: AgentCodex, Workdir: "/w", PromptFile: "/p/prompt", Timeout: MaxAgentTimeout}
	if err := r.Check(); err != nil {
		t.Fatal(err)
	}
	r.Rules.Codex.SandboxMode = CodexDangerFullAccess
	if r.Check() == nil {
		t.Error("widening rules accepted")
	}
}

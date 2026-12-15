package domain

import (
	"slices"
	"strings"
	"testing"
)

func ptr(b bool) *bool { return &b }

// AC (KIN-424): effective = platform floor ∩ machine settings ∩ repository narrowing. The repository's deny and ask
// lines are added, its allow lines are kept only when the machine already allows them, Codex keeps only read-only and
// network off from the repository.
func TestEffectiveRulesNarrowOnly(t *testing.T) {
	t.Parallel()
	repo := RepoRules{
		Claude: ClaudeRules{
			Allow: []string{"Bash(npm test:*)", "Read", "WebFetch(domain:example.com)", "Bash(curl:*)", "mcp__x__y"},
			Deny:  []string{"Bash(rm:*)", "Read(./secrets/**)"},
			Ask:   []string{"Bash(git push:*)"},
		},
		Codex: CodexRules{SandboxMode: CodexReadOnly, NetworkAccess: ptr(false)},
	}
	machine := MachineRules{Claude: ClaudeRules{Allow: []string{"Bash(npm test:*)", "WebFetch", "Read(./src/**)"},
		Deny: []string{"Bash(sudo:*)"}}}
	got := EffectiveRules(repo, machine)
	if want := []string{"Bash(npm test:*)", "WebFetch(domain:example.com)"}; !slices.Equal(got.Claude.Allow, want) {
		t.Errorf("allow = %q, want %q", got.Claude.Allow, want)
	}
	if !slices.Equal(got.Claude.Deny, repo.Claude.Deny) || !slices.Equal(got.Claude.Ask, repo.Claude.Ask) {
		t.Errorf("deny/ask = %q / %q", got.Claude.Deny, got.Claude.Ask)
	}
	if got.Codex.SandboxMode != CodexReadOnly || got.Codex.NetworkAccess == nil || *got.Codex.NetworkAccess {
		t.Errorf("codex = %+v", got.Codex)
	}
	if got.DroppedAllow != 3 {
		t.Errorf("dropped = %d, want 3", got.DroppedAllow)
	}
	if err := got.Check(); err != nil {
		t.Errorf("check: %v", err)
	}
}

// AC (KIN-424): never widen — every combination of repository and machine settings gives rules that only narrow: no
// allow line the machine does not already allow, no Codex sandbox wider than read-only, never network on.
func TestEffectiveRulesNeverWidenMatrix(t *testing.T) {
	t.Parallel()
	allows := [][]string{nil, {"Bash"}, {"Bash(npm:*)"}, {"Edit", "Write(/etc/**)"}, {"Bash(npm:*)", "WebFetch"}}
	modes := []string{"", CodexReadOnly, CodexWorkspaceWrite, CodexDangerFullAccess}
	nets := []*bool{nil, ptr(false), ptr(true)}
	for _, ra := range allows {
		for _, ma := range allows {
			for _, rm := range modes {
				for _, mm := range modes {
					for _, rn := range nets {
						for _, mn := range nets {
							repo := RepoRules{Claude: ClaudeRules{Allow: ra, Deny: []string{"Bash(rm:*)"}},
								Codex: CodexRules{SandboxMode: rm, NetworkAccess: rn}}
							machine := MachineRules{Claude: ClaudeRules{Allow: ma}, Codex: CodexRules{SandboxMode: mm, NetworkAccess: mn}}
							got := EffectiveRules(repo, machine)
							for _, a := range got.Claude.Allow {
								if !machineAllows(ma, a) {
									t.Fatalf("repo %q machine %q: kept %q", ra, ma, a)
								}
							}
							if got.Codex.SandboxMode != "" && got.Codex.SandboxMode != CodexReadOnly {
								t.Fatalf("repo %q machine %q: sandbox %q", rm, mm, got.Codex.SandboxMode)
							}
							if got.Codex.NetworkAccess != nil && *got.Codex.NetworkAccess {
								t.Fatalf("network on (repo %v machine %v)", rn, mn)
							}
							if !slices.Contains(got.Claude.Deny, "Bash(rm:*)") {
								t.Fatalf("deny lost")
							}
							if err := got.Check(); err != nil {
								t.Fatalf("check: %v", err)
							}
						}
					}
				}
			}
		}
	}
}

// A bare tool in the machine's allow list covers any use of it; a specifier covers only the same line.
func TestMachineAllows(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		machine []string
		rule    string
		want    bool
	}{
		{[]string{"Bash"}, "Bash(npm test)", true},
		{[]string{"Bash"}, "Bash", true},
		{[]string{"Bash(npm:*)"}, "Bash(npm:*)", true},
		{[]string{"Bash(npm:*)"}, "Bash(npm test:*)", false}, // not reasoned about: dropped
		{[]string{"Bash(npm:*)"}, "Bash", false},
		{[]string{"Bash"}, "BashX(npm)", false},
		{[]string{"mcp__srv"}, "mcp__srv__tool", false},
		{nil, "Read", false},
	} {
		if got := machineAllows(c.machine, c.rule); got != c.want {
			t.Errorf("machine %q rule %q: %v, want %v", c.machine, c.rule, got, c.want)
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
	big := make([]string, 0, MaxSettingsRules)
	for range MaxSettingsRules {
		big = append(big, "Bash("+strings.Repeat("x", 250)+")")
	}
	for name, r := range map[string]AgentRules{
		"too long":     {Claude: ClaudeRules{Deny: big}},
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

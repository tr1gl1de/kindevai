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

// keptByOracle is the never-widen rule stated independently of machineAllows: a repository allow line is kept exactly
// when it is a valid rule and some machine line is identical to it, or is exactly the bare tool name followed in the
// line by "(".
func keptByOracle(machine []string, line string) bool {
	if !ValidClaudeRule(line) {
		return false
	}
	for _, m := range machine {
		if line == m || strings.HasPrefix(line, m+"(") && !strings.ContainsAny(m, "() ") && m != "" {
			return true
		}
	}
	return false
}

// AC (KIN-424): never widen — every combination of repository and machine settings, adversarial lines included, keeps
// an allow line exactly when the independent oracle does, never a Codex sandbox wider than read-only, never network on.
func TestEffectiveRulesNeverWidenMatrix(t *testing.T) {
	t.Parallel()
	lines := []string{"Bash", "bash", "Bash ", "Bash(*)", "Bash(rm:*)", "Bash( x)", "Bash()", "Bash(", "Bashx",
		"Bashx(y)", "Bash(npm:*)", "Bash(npm test:*)", "mcp__srv", "mcp__srv__tool", "Edit", "Write(/etc/**)", "WebFetch",
		"WebFetch(domain:example.com)", ""}
	var lists [][]string
	for _, l := range lines {
		lists = append(lists, []string{l})
	}
	lists = append(lists, nil, lines, []string{"Bash(*)", "mcp__srv"}, []string{"bash", "Bash "})
	modes := []string{"", CodexReadOnly, CodexWorkspaceWrite, CodexDangerFullAccess, "Read-Only"}
	nets := []*bool{nil, ptr(false), ptr(true)}
	for _, ma := range lists {
		for _, line := range lines {
			repo := RepoRules{Claude: ClaudeRules{Allow: []string{line}, Deny: []string{"Bash(rm:*)"}}}
			got := EffectiveRules(repo, MachineRules{Claude: ClaudeRules{Allow: ma}})
			want := keptByOracle(ma, line)
			if kept := slices.Contains(got.Claude.Allow, line); kept != want {
				t.Errorf("machine %q, repo allow %q: kept %v, oracle %v", ma, line, kept, want)
			}
			if !slices.Equal(got.Claude.Deny, []string{"Bash(rm:*)"}) {
				t.Fatalf("deny lost: %q", got.Claude.Deny)
			}
			if got.DroppedAllow+len(got.Claude.Allow) != 1 {
				t.Errorf("machine %q, repo %q: kept %d dropped %d", ma, line, len(got.Claude.Allow), got.DroppedAllow)
			}
		}
	}
	for _, rm := range modes {
		for _, mm := range modes {
			for _, rn := range nets {
				for _, mn := range nets {
					got := EffectiveRules(RepoRules{Codex: CodexRules{SandboxMode: rm, NetworkAccess: rn}},
						MachineRules{Codex: CodexRules{SandboxMode: mm, NetworkAccess: mn}})
					if want := map[bool]string{true: CodexReadOnly}[rm == CodexReadOnly]; got.Codex.SandboxMode != want {
						t.Errorf("repo %q machine %q: sandbox %q", rm, mm, got.Codex.SandboxMode)
					}
					if wantOff := rn != nil && !*rn; (got.Codex.NetworkAccess != nil) != wantOff ||
						got.Codex.NetworkAccess != nil && *got.Codex.NetworkAccess {
						t.Errorf("repo %v machine %v: network %v", rn, mn, got.Codex.NetworkAccess)
					}
					if err := got.Check(); err != nil {
						t.Errorf("check: %v", err)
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
		{[]string{"Bash(*)"}, "Bash(rm:*)", false},
		{[]string{"bash"}, "Bash", false},
		{[]string{"Bash "}, "Bash(x)", false},
		{[]string{"Bash"}, "Bash( x)", true},
		{[]string{"Bash"}, "Bash()", true},
		{[]string{"Bash"}, "Bash(", false}, // not a valid rule
		{[]string{"Bash"}, "Bashx", false},
		{[]string{""}, "Bash", false},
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

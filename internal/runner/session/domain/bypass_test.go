package domain

import (
	"errors"
	"testing"
)

// KIN-479: a reviewer only reads (KIN-35). The Control Plane never asks for the permission bypass for one, so such an
// assignment is a bug or an attack: refused, never run read-only or with the bypass.
func TestAReviewerAskingForTheBypassIsRefused(t *testing.T) {
	t.Parallel()
	reviewer := func(bypass bool) Assignment {
		a := valid()
		cli(AgentClaude, func(a *Assignment) {
			a.Role, a.Base, a.DiffBase, a.DiffHead, a.BypassPermissions = RoleReviewer, "dev", "abc123", "def456", bypass
		})(&a)
		return a
	}
	if err := CheckAssignment(reviewer(false), Policy{}); err != nil {
		t.Fatalf("a plain reviewer: %v", err)
	}
	if err := CheckAssignment(reviewer(true), Policy{}); !errors.Is(err, ErrInvalidAssignment) {
		t.Fatalf("a reviewer asking for the bypass: %v", err)
	}
}

// KIN-479 review: the bypass is allowed for an implementer only (an allowlist): a planner, an empty role or any role the
// runner does not know asking for it is refused.
func TestOnlyAnImplementerMayAskForTheBypass(t *testing.T) {
	t.Parallel()
	for role, ok := range map[string]bool{RoleImplementer: true, "planner": false, "": false, "deployer": false} {
		a := valid()
		cli(AgentClaude, func(a *Assignment) { a.Role, a.BypassPermissions = role, true })(&a)
		err := CheckAssignment(a, Policy{})
		if ok && err != nil || !ok && !errors.Is(err, ErrInvalidAssignment) {
			t.Errorf("role %q: %v", role, err)
		}
	}
}

// KIN-509: the bypass is never available to a reviewer, a planner or a chat turn, whatever the repository's settings say
// (the settings carry no bypass at all).
func TestReviewerPlannerChatNeverBypass(t *testing.T) {
	t.Parallel()
	for _, role := range []string{RoleReviewer, "planner", RoleChat} {
		a := valid()
		cli(AgentClaude, func(a *Assignment) {
			a.Role, a.Base, a.DiffBase, a.DiffHead, a.BypassPermissions = role, "dev", "abc123", "def456", true
		})(&a)
		if err := CheckAssignment(a, Policy{}); !errors.Is(err, ErrInvalidAssignment) {
			t.Errorf("role %q asking for the bypass: %v", role, err)
		}
	}
}

// KIN-509: an owner-enabled sandbox (Confined) is a property of the request, not of the rules: the most permissive
// repository settings produce rules that neither clear it nor pass the request check without it.
func TestRepoSettingsCannotDisableOwnerSandbox(t *testing.T) {
	t.Parallel()
	repo := RepoRules{Claude: ClaudeRules{Allow: []string{"Bash", "WebFetch", "Write(/etc/**)"}},
		Codex: CodexRules{SandboxMode: CodexDangerFullAccess, NetworkAccess: ptr(true)}}
	r := AgentRequest{Agent: AgentCodex, Workdir: "/w", PromptFile: "/p/prompt", Timeout: MaxAgentTimeout, Confined: true,
		Rules: EffectiveRules(repo, MachineRules{})}
	if err := r.Check(); err != nil {
		t.Fatal(err)
	}
	if !r.Confined || r.Rules.Codex.SandboxMode != "" || r.Rules.Codex.NetworkAccess != nil {
		t.Errorf("repository settings changed the sandbox: %+v", r)
	}
	r.Unpack = []string{"a.tar"}
	r.Confined = false
	if r.Check() == nil {
		t.Error("unpacking outside the sandbox accepted")
	}
}

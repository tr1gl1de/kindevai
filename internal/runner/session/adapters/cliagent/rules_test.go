//go:build unix

package cliagent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// claudeSettings decodes the one --settings JSON of a Claude command line.
func claudeSettings(t *testing.T, argv []string) (s struct {
	DisableAllHooks bool `json:"disableAllHooks"`
	Permissions     struct {
		Allow []string `json:"allow"`
		Deny  []string `json:"deny"`
		Ask   []string `json:"ask"`
	} `json:"permissions"`
}) {
	t.Helper()
	if strings.Count(strings.Join(argv, "\n"), "--settings") != 1 {
		t.Fatalf("--settings not given once: %q", argv)
	}
	i := slices.Index(argv, "--settings")
	if err := json.Unmarshal([]byte(argv[i+1]), &s); err != nil {
		t.Fatalf("settings %q: %v", argv[i+1], err)
	}
	return s
}

func ptrBool(b bool) *bool { return &b }

// AC (KIN-424): the repository's deny and ask lines hold in every Claude mode — safe, read-only and the bypass in the
// strict sandbox (the dialect's arguments for effective rules) — after the platform's own deny lines; allow lines (already granted by the machine) only in safe mode;
// hooks stay off and only the user's settings load.
func TestClaudeAppliesRepositoryRulesInEveryMode(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	dir := filepath.Join(t.TempDir(), "reads")
	r := f.request(domain.AgentClaude)
	r.ReadDirs = []string{dir}
	r.Rules = domain.AgentRules{Claude: domain.ClaudeRules{Allow: []string{"Bash(npm test:*)"},
		Deny: []string{"Bash(rm:*)", "Read(./secrets/**)"}, Ask: []string{"Bash(git push:*)"}}}
	floor := "Edit(/" + dir + "/**)"
	for _, p := range []domain.Permissions{domain.PermissionsSafe, domain.PermissionsReadOnly, domain.PermissionsBypass} {
		argv := Claude{}.Args(r, p)
		s := claudeSettings(t, argv)
		if !s.DisableAllHooks {
			t.Errorf("%s: hooks on", p)
		}
		if want := []string{floor, "Bash(rm:*)", "Read(./secrets/**)"}; !slices.Equal(s.Permissions.Deny, want) {
			t.Errorf("%s: deny = %q, want %q", p, s.Permissions.Deny, want)
		}
		if !slices.Equal(s.Permissions.Ask, []string{"Bash(git push:*)"}) {
			t.Errorf("%s: ask = %q", p, s.Permissions.Ask)
		}
		wantAllow := []string(nil)
		if p == domain.PermissionsSafe {
			wantAllow = []string{"Bash(npm test:*)"}
		}
		if !slices.Equal(s.Permissions.Allow, wantAllow) {
			t.Errorf("%s: allow = %q, want %q", p, s.Permissions.Allow, wantAllow)
		}
		if i := slices.Index(argv, "--setting-sources"); i < 0 || argv[i+1] != "user" {
			t.Errorf("%s: %q", p, argv)
		}
	}
}

// Without repository rules the settings are as before (no permissions block unless the platform denies something).
func TestClaudeSettingsWithoutRules(t *testing.T) {
	t.Parallel()
	if got := safeSettings(domain.AgentRequest{}, domain.PermissionsSafe); got != `{"disableAllHooks":true}` {
		t.Errorf("settings = %s", got)
	}
}

// AC (KIN-424): Codex in safe mode narrows to the repository's read-only sandbox and network off; nothing the
// repository says widens it, and its read-only mode and bypass (unsupported for repository rules until KIN-426) are
// unchanged.
func TestCodexAppliesRepositoryRules(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.request(domain.AgentCodex)
	r.Outputs = filepath.Join(t.TempDir(), "outbox")
	r.Rules = domain.AgentRules{Codex: domain.CodexRules{SandboxMode: domain.CodexReadOnly, NetworkAccess: ptrBool(false)}}
	argv := strings.Join(Codex{}.Args(r, domain.PermissionsSafe), " ")
	if !strings.Contains(argv, "--sandbox read-only") || strings.Contains(argv, "workspace-write") ||
		!strings.Contains(argv, "-c sandbox_workspace_write.network_access=false") {
		t.Errorf("safe: %s", argv)
	}
	r.Rules.Codex.SandboxMode = ""
	argv = strings.Join(Codex{}.Args(r, domain.PermissionsSafe), " ")
	if !strings.Contains(argv, "--sandbox workspace-write") || !strings.Contains(argv, "network_access=false") {
		t.Errorf("network only: %s", argv)
	}
	ro := strings.Join(Codex{}.Args(r, domain.PermissionsReadOnly), " ")
	by := strings.Join(Codex{}.Args(r, domain.PermissionsBypass), " ")
	if strings.Contains(ro, "network_access") || !strings.Contains(ro, "--sandbox read-only") ||
		strings.Contains(by, "-c ") || strings.Contains(by, "--sandbox") {
		t.Errorf("read-only %s / bypass %s", ro, by)
	}
	if strings.Contains(strings.Join(Codex{}.Args(f.request(domain.AgentCodex), domain.PermissionsSafe), " "),
		"network_access") {
		t.Error("network_access set without a rule")
	}
}

// AC (KIN-424, the machine layer): the adapter intersects the repository's rules with the machine settings in the
// CLI's own HOME: an allow line the operator granted is kept, others are dropped; deny and ask always pass.
func TestAdapterIntersectsWithTheMachineSettings(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	if err := os.MkdirAll(filepath.Join(f.home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	machine := `{"permissions":{"allow":["Bash(npm test:*)","WebFetch"]}}`
	if err := os.WriteFile(filepath.Join(f.home, ".claude", "settings.json"), []byte(machine), 0o600); err != nil {
		t.Fatal(err)
	}
	r := f.request(domain.AgentClaude)
	r.Repo = domain.RepoRules{Claude: domain.ClaudeRules{
		Allow: []string{"Bash(npm test:*)", "WebFetch(domain:example.com)", "Bash(curl:*)", "Edit"},
		Deny:  []string{"Bash(rm:*)"}, Ask: []string{"Bash(git push:*)"}}}
	r.Rules = domain.AgentRules{Claude: domain.ClaudeRules{Allow: []string{"Bash"}}} // the caller's is replaced
	s := claudeSettings(t, args(t, f.adapter(Claude{}), r, domain.PermissionsSafe))
	if want := []string{"Bash(npm test:*)", "WebFetch(domain:example.com)"}; !slices.Equal(s.Permissions.Allow, want) {
		t.Errorf("allow = %q, want %q", s.Permissions.Allow, want)
	}
	if !slices.Equal(s.Permissions.Deny, []string{"Bash(rm:*)"}) || !slices.Equal(s.Permissions.Ask, []string{"Bash(git push:*)"}) {
		t.Errorf("deny %q ask %q", s.Permissions.Deny, s.Permissions.Ask)
	}

	g := newFixture(t) // no machine settings: no allow line survives
	r2 := g.request(domain.AgentClaude)
	r2.Repo = r.Repo
	if s := claudeSettings(t, args(t, g.adapter(Claude{}), r2, domain.PermissionsSafe)); len(s.Permissions.Allow) != 0 {
		t.Errorf("allow without machine settings: %q", s.Permissions.Allow)
	}

	c := g.request(domain.AgentCodex) // Codex: the repository's wider sandbox and network on are dropped
	c.Repo = domain.RepoRules{Codex: domain.CodexRules{SandboxMode: domain.CodexDangerFullAccess, NetworkAccess: ptrBool(true)}}
	argv := strings.Join(args(t, g.adapter(Codex{}), c, domain.PermissionsSafe), " ")
	if !strings.Contains(argv, "--sandbox workspace-write") || strings.Contains(argv, "network_access") ||
		strings.Contains(argv, "danger") {
		t.Errorf("codex widened: %s", argv)
	}
}

// The --settings argument stays one bounded argument: a rule's HTML characters are not escaped.
func TestClaudeSettingsKeepRuleTextAsIs(t *testing.T) {
	t.Parallel()
	r := domain.AgentRequest{Rules: domain.AgentRules{Claude: domain.ClaudeRules{Deny: []string{"Bash(a<b && c>d)"}}}}
	if got := safeSettings(r, domain.PermissionsBypass); !strings.Contains(got, `"Bash(a<b && c>d)"`) || strings.HasSuffix(got, "\n") {
		t.Errorf("settings = %q", got)
	}
}

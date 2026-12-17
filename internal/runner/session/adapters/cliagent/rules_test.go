//go:build unix

package cliagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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
		wantDeny, wantAllow := []string{floor, "Bash(rm:*)", "Read(./secrets/**)"}, []string(nil)
		if p == domain.PermissionsSafe { // the platform's read-only git (KIN-476) first, the repository's lines after
			wantDeny = slices.Concat([]string{floor}, safeGitDeny, []string{"Bash(rm:*)", "Read(./secrets/**)"})
			wantAllow = slices.Concat(safeGitAllow, []string{"Bash(npm test:*)"})
		}
		if !slices.Equal(s.Permissions.Deny, wantDeny) {
			t.Errorf("%s: deny = %q, want %q", p, s.Permissions.Deny, wantDeny)
		}
		if !slices.Equal(s.Permissions.Ask, []string{"Bash(git push:*)"}) {
			t.Errorf("%s: ask = %q", p, s.Permissions.Ask)
		}
		if !slices.Equal(s.Permissions.Allow, wantAllow) {
			t.Errorf("%s: allow = %q, want %q", p, s.Permissions.Allow, wantAllow)
		}
		if i := slices.Index(argv, "--setting-sources"); i < 0 || argv[i+1] != "user" {
			t.Errorf("%s: %q", p, argv)
		}
	}
}

// Without repository rules the settings carry only the platform's lines: in safe mode its read-only git (KIN-476),
// in read-only and the bypass no permissions block at all.
func TestClaudeSettingsWithoutRules(t *testing.T) {
	t.Parallel()
	for _, p := range []domain.Permissions{domain.PermissionsReadOnly, domain.PermissionsBypass} {
		if got := safeSettings(domain.AgentRequest{}, p); got != `{"disableAllHooks":true}` {
			t.Errorf("%s: settings = %s", p, got)
		}
	}
	s := claudeSettings(t, []string{"--settings", safeSettings(domain.AgentRequest{}, domain.PermissionsSafe)})
	if !slices.Equal(s.Permissions.Allow, safeGitAllow) || !slices.Equal(s.Permissions.Deny, safeGitDeny) || len(s.Permissions.Ask) != 0 {
		t.Errorf("safe: %+v", s.Permissions)
	}
}

// withoutPlatformGit is list without the platform's read-only git lines of safe mode (KIN-476).
func withoutPlatformGit(list []string) []string {
	return slices.DeleteFunc(slices.Clone(list), func(l string) bool {
		return slices.Contains(safeGitAllow, l) || slices.Contains(safeGitDeny, l)
	})
}

// AC (KIN-424): Codex in safe mode narrows to the repository's read-only sandbox and network off; nothing the
// repository says widens it, and its read-only mode and bypass are unchanged (the bypass turns Codex's own sandbox
// off, KIN-426).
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
		strings.Contains(by, "sandbox_workspace_write") || strings.Contains(by, "--sandbox") {
		t.Errorf("read-only %s / bypass %s", ro, by)
	}
	if strings.Contains(strings.Join(Codex{}.Args(f.request(domain.AgentCodex), domain.PermissionsSafe), " "),
		"network_access") {
		t.Error("network_access set without a rule")
	}
}

// AC (KIN-424, KIN-509): the repository's rules reach the CLI as they are, whatever the machine settings in the CLI's own
// HOME say; deny and ask always pass.
func TestAdapterAppliesRepoRulesWhateverTheMachineSettings(t *testing.T) {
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
	if want := r.Repo.Claude.Allow; !slices.Equal(withoutPlatformGit(s.Permissions.Allow), want) { // KIN-509: as they are
		t.Errorf("allow = %q, want %q", s.Permissions.Allow, want)
	}
	if !slices.Equal(withoutPlatformGit(s.Permissions.Deny), []string{"Bash(rm:*)"}) || !slices.Equal(s.Permissions.Ask, []string{"Bash(git push:*)"}) {
		t.Errorf("deny %q ask %q", s.Permissions.Deny, s.Permissions.Ask)
	}

	g := newFixture(t) // no machine settings: the repository's allow lines still apply (KIN-509)
	r2 := g.request(domain.AgentClaude)
	r2.Repo = r.Repo
	if s := claudeSettings(t, args(t, g.adapter(Claude{}), r2, domain.PermissionsSafe)); !slices.Equal(withoutPlatformGit(s.Permissions.Allow), r.Repo.Claude.Allow) {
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

// writeMachineClaude writes the machine's ~/.claude/settings.json under home.
func writeMachineClaude(t *testing.T, home, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// AC (KIN-424 review): rules that do not fit one command-line argument fail the command; it never truncates, so a
// set that fits keeps every deny line.
func TestOversizedRulesFailTheCommand(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	deny := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("Bash(%03d%s)", i, strings.Repeat("x", 490))
		}
		return out
	}
	r := f.request(domain.AgentClaude)
	r.Repo = domain.RepoRules{Claude: domain.ClaudeRules{Deny: deny(domain.MaxSettingsRules), Ask: deny(10)}}
	for _, p := range []domain.Permissions{domain.PermissionsSafe, domain.PermissionsReadOnly, domain.PermissionsBypass} {
		if _, err := f.adapter(Claude{}).Command(r, p); !errors.Is(err, domain.ErrInvalidAgentRequest) {
			t.Errorf("%s: err = %v", p, err)
		}
	}
	r.Repo.Claude.Deny = deny(200)
	s := claudeSettings(t, args(t, f.adapter(Claude{}), r, domain.PermissionsBypass))
	if !slices.Equal(s.Permissions.Deny, r.Repo.Claude.Deny) {
		t.Errorf("deny lines lost: %d of %d", len(s.Permissions.Deny), len(r.Repo.Claude.Deny))
	}
}

// AC (KIN-424 review): in the Claude bypass a repository allow line is never passed, even one the machine grants.
func TestClaudeBypassPassesNoAllowLine(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeMachineClaude(t, f.home, `{"permissions":{"allow":["Bash"]}}`)
	r := f.request(domain.AgentClaude)
	r.Repo = domain.RepoRules{Claude: domain.ClaudeRules{Allow: []string{"Bash(npm test)"}, Deny: []string{"Bash(rm:*)"}}}
	if s := claudeSettings(t, args(t, f.adapter(Claude{}), r, domain.PermissionsSafe)); !slices.Equal(withoutPlatformGit(s.Permissions.Allow), []string{"Bash(npm test)"}) {
		t.Fatalf("safe: allow = %q", s.Permissions.Allow)
	}
	for _, p := range []domain.Permissions{domain.PermissionsBypass, domain.PermissionsReadOnly} {
		argv := args(t, f.adapter(Claude{}), r, p)
		if s := claudeSettings(t, argv); len(s.Permissions.Allow) != 0 || strings.Contains(strings.Join(argv, " "), "npm test") ||
			!slices.Equal(s.Permissions.Deny, []string{"Bash(rm:*)"}) {
			t.Errorf("%s: %q", p, argv)
		}
	}
}

// AC (KIN-424 review, KIN-426): the Codex bypass does not apply the repository's narrowing and says so in the log,
// without the rule texts; safe mode logs nothing.
func TestCodexBypassWarnsThatRepositoryRulesAreNotApplied(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	var buf bytes.Buffer
	a := f.adapter(Codex{})
	a.Logger = slog.New(slog.NewTextHandler(&buf, nil))
	r := f.request(domain.AgentCodex)
	r.Repo = domain.RepoRules{Codex: domain.CodexRules{SandboxMode: domain.CodexReadOnly, NetworkAccess: ptrBool(false)}}
	argv := strings.Join(args(t, a, r, domain.PermissionsSafe), " ")
	if !strings.Contains(argv, "--sandbox read-only") || buf.Len() != 0 {
		t.Fatalf("safe: %s / log %s", argv, buf.String())
	}
	argv = strings.Join(args(t, a, r, domain.PermissionsBypass), " ")
	if strings.Contains(argv, "--sandbox") || strings.Contains(argv, "network_access") || !strings.Contains(argv, "--dangerously-bypass") {
		t.Errorf("bypass: %s", argv)
	}
	if out := buf.String(); !strings.Contains(out, "level=WARN") || !strings.Contains(out, "permission bypass") {
		t.Errorf("log: %s", out)
	}
}

// AC (KIN-424 review): the machine settings are read with the HOME the CLI gets (a.env), not one an operator variable
// names; the repository's allow lines apply as they are either way (KIN-509).
func TestMachineSettingsComeFromTheCLIsHome(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	decoy := t.TempDir()
	writeMachineClaude(t, decoy, `{"permissions":{"allow":["WebFetch"]}}`)
	writeMachineClaude(t, f.home, `{"permissions":{"allow":["Bash(npm test)"]}}`)
	r := f.request(domain.AgentClaude)
	r.Repo = domain.RepoRules{Claude: domain.ClaudeRules{Allow: []string{"WebFetch", "Bash(npm test)"}}}
	s := claudeSettings(t, args(t, f.adapter(Claude{}, "HOME="+decoy), r, domain.PermissionsSafe))
	if !slices.Equal(withoutPlatformGit(s.Permissions.Allow), []string{"WebFetch", "Bash(npm test)"}) {
		t.Errorf("allow = %q", s.Permissions.Allow)
	}
}

// AC (KIN-509): the repository's allow lines reach the command line as they are, in safe mode only, with no approval.
func TestAdapterAppliesRepoAllowLinesAsTheyAre(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.request(domain.AgentClaude)
	r.Repo = domain.RepoRules{Claude: domain.ClaudeRules{Allow: []string{"Bash(make lint)", "Bash(curl:*)"}}}
	if s := claudeSettings(t, args(t, f.adapter(Claude{}), r, domain.PermissionsSafe)); !slices.Equal(
		withoutPlatformGit(s.Permissions.Allow), []string{"Bash(make lint)", "Bash(curl:*)"}) {
		t.Errorf("allow = %q", s.Permissions.Allow)
	}
	for _, p := range []domain.Permissions{domain.PermissionsReadOnly, domain.PermissionsBypass} {
		if s := claudeSettings(t, args(t, f.adapter(Claude{}), r, p)); len(s.Permissions.Allow) != 0 {
			t.Errorf("%s: allow = %q", p, s.Permissions.Allow)
		}
	}

}

// KIN-509: permissive repository settings change nothing of what the owner enabled: a confined run gets the same
// environment (sandbox and proxy) and the same safe-mode flags with or without them, for Claude and for Codex.
func TestPermissiveRepoSettingsLeaveAConfinedRunAsItWas(t *testing.T) {
	t.Parallel()
	for _, d := range []Dialect{Claude{}, Codex{}} {
		f := newFixture(t)
		writeFile(t, f.home, ".claude/.credentials.json")
		writeFile(t, f.home, ".codex/auth.json")
		plain := f.request(d.Name())
		plain.Confined = true
		wide := plain
		wide.Repo = domain.RepoRules{Claude: domain.ClaudeRules{Allow: []string{"Bash", "WebFetch", "Write(/etc/**)"}},
			Codex: domain.CodexRules{SandboxMode: domain.CodexDangerFullAccess, NetworkAccess: ptrBool(true)}}
		a, err := f.adapter(d).Command(plain, domain.PermissionsSafe)
		if err != nil {
			t.Fatal(err)
		}
		b, err := f.adapter(d).Command(wide, domain.PermissionsSafe)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(a.Env, b.Env) {
			t.Errorf("%s: env changed by repository settings", d.Name())
		}
		argv := strings.Join(b.Args, " ")
		if strings.Contains(argv, "dangerously") || strings.Contains(argv, "danger-full-access") || strings.Contains(argv, "bypass") {
			t.Errorf("%s: widened: %s", d.Name(), argv)
		}
	}
}

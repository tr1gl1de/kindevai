package domain

import (
	"slices"
	"strings"
	"testing"
)

const (
	hashA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// repoWithHash is a repository whose .claude/settings.json (content hash h) asks to allow lines the machine does not grant.
func repoWithHash(h string) RepoRules {
	return RepoRules{
		Claude: ClaudeRules{Allow: []string{"Bash(npm test:*)", "Bash(make lint)", "WebFetch(domain:example.com)"},
			Deny: []string{"Bash(rm:*)"}},
		Files: []SettingsDigest{{Path: RepoClaudeSettings, SHA256: h}},
	}
}

// AC (KIN-425): an approval of the exact file hash makes the chosen dropped allow lines effective, and only those.
func TestApprovalOfTheExactHashKeepsChosenLines(t *testing.T) {
	t.Parallel()
	got := EffectiveRules(repoWithHash(hashA), MachineRules{},
		SettingsApproval{Path: RepoClaudeSettings, SHA256: hashA, Allow: []string{"Bash(make lint)"}})
	if want := []string{"Bash(make lint)"}; !slices.Equal(got.Claude.Allow, want) || !slices.Equal(got.Approved, want) {
		t.Errorf("allow = %q, approved = %q, want %q", got.Claude.Allow, got.Approved, want)
	}
	if want := []string{"Bash(npm test:*)", "WebFetch(domain:example.com)"}; !slices.Equal(got.Dropped, want) || got.DroppedAllow != 2 {
		t.Errorf("dropped = %q (%d), want %q", got.Dropped, got.DroppedAllow, want)
	}
	if err := got.Check(); err != nil {
		t.Errorf("check: %v", err)
	}
}

// AC (KIN-425): the runner never applies an approval for a different hash (the file changed since it was approved), for
// another path, or for a file it could not hash; an approved line the file does not have is never added.
func TestApprovalForAnotherHashIsNeverApplied(t *testing.T) {
	t.Parallel()
	all := []string{"Bash(npm test:*)", "Bash(make lint)", "WebFetch(domain:example.com)", "Bash(curl:*)"}
	for name, c := range map[string]struct {
		repo RepoRules
		a    SettingsApproval
	}{
		"stale hash":          {repoWithHash(hashB), SettingsApproval{Path: RepoClaudeSettings, SHA256: hashA, Allow: all}},
		"another path":        {repoWithHash(hashA), SettingsApproval{Path: RepoCodexConfig, SHA256: hashA, Allow: all}},
		"settings.local.json": {repoWithHash(hashA), SettingsApproval{Path: ".claude/settings.local.json", SHA256: hashA, Allow: all}},
		"file not hashed":     {repoWithHash(""), SettingsApproval{Path: RepoClaudeSettings, SHA256: "", Allow: all}},
		"upper-case hash":     {repoWithHash(hashA), SettingsApproval{Path: RepoClaudeSettings, SHA256: strings.ToUpper(hashA), Allow: all}},
		"no such file": {RepoRules{Claude: ClaudeRules{Allow: all}},
			SettingsApproval{Path: RepoClaudeSettings, SHA256: hashA, Allow: all}},
	} {
		got := EffectiveRules(c.repo, MachineRules{}, c.a)
		if len(got.Claude.Allow) != 0 || len(got.Approved) != 0 {
			t.Errorf("%s: allow = %q, approved = %q, want none", name, got.Claude.Allow, got.Approved)
		}
	}
	got := EffectiveRules(repoWithHash(hashA), MachineRules{},
		SettingsApproval{Path: RepoClaudeSettings, SHA256: hashA, Allow: []string{"Bash(curl:*)", "Bash"}})
	if len(got.Claude.Allow) != 0 {
		t.Errorf("lines the file does not have: allow = %q", got.Claude.Allow)
	}
}

// A line the machine grants stays kept without an approval and is not counted as approved; several approvals of the
// same file add up, each still bound to the hash.
func TestApprovalsAddToTheMachineLayer(t *testing.T) {
	t.Parallel()
	machine := MachineRules{Claude: ClaudeRules{Allow: []string{"Bash(npm test:*)"}}}
	got := EffectiveRules(repoWithHash(hashA), machine,
		SettingsApproval{Path: RepoClaudeSettings, SHA256: hashA, Allow: []string{"Bash(npm test:*)", "Bash(make lint)"}},
		SettingsApproval{Path: RepoClaudeSettings, SHA256: hashB, Allow: []string{"WebFetch(domain:example.com)"}})
	if want := []string{"Bash(npm test:*)", "Bash(make lint)"}; !slices.Equal(got.Claude.Allow, want) {
		t.Errorf("allow = %q, want %q", got.Claude.Allow, want)
	}
	if want := []string{"Bash(make lint)"}; !slices.Equal(got.Approved, want) {
		t.Errorf("approved = %q, want %q", got.Approved, want)
	}
	if want := []string{"WebFetch(domain:example.com)"}; !slices.Equal(got.Dropped, want) {
		t.Errorf("dropped = %q, want %q", got.Dropped, want)
	}
}

// The report carries what the panel shows, bounded: the repository's files and lines, the dropped and approved lines,
// the machine's permission lines; an over-long line is left out and counted, never cut (an approval matches lines exactly).
func TestSettingsReportIsBounded(t *testing.T) {
	t.Parallel()
	repo := repoWithHash(hashA)
	repo.Codex = CodexRules{SandboxMode: "danger-full-access"}
	long := "Bash(" + strings.Repeat("x", MaxReportLine) + ")"
	repo.Claude.Deny = append(repo.Claude.Deny, long)
	for i := range MaxReportLines + 3 {
		repo.Claude.Ask = append(repo.Claude.Ask, "Bash(ask"+strings.Repeat("y", i)+")")
	}
	machine := MachineRules{Claude: ClaudeRules{Allow: []string{"Read"}, Deny: []string{"Bash(sudo:*)"}},
		Codex: CodexRules{SandboxMode: "workspace-write"}}
	rules := EffectiveRules(repo, machine, SettingsApproval{Path: RepoClaudeSettings, SHA256: hashA, Allow: []string{"Bash(make lint)"}})
	r := NewSettingsReport(repo, machine, rules, AgentClaude, PermissionsSafe)
	if r.Mode != PermissionsSafe {
		t.Errorf("mode = %q", r.Mode)
	}
	if !slices.Equal(r.RepoFiles, repo.Files) || r.Repo.CodexSandbox != "danger-full-access" || r.Machine.CodexSandbox != "workspace-write" {
		t.Errorf("report = %+v", r)
	}
	if !slices.Equal(r.Repo.Deny, []string{"Bash(rm:*)"}) || len(r.Repo.Ask) != MaxReportLines {
		t.Errorf("deny = %q, ask = %d lines", r.Repo.Deny, len(r.Repo.Ask))
	}
	if r.More != 4 { // the long deny line and three ask lines
		t.Errorf("more = %d, want 4", r.More)
	}
	if !slices.Equal(r.Approved, []string{"Bash(make lint)"}) || len(r.Dropped) != 2 ||
		!slices.Equal(r.Machine.Allow, []string{"Read"}) || !slices.Equal(r.Machine.Deny, []string{"Bash(sudo:*)"}) {
		t.Errorf("report = %+v", r)
	}
	if n := r.Size(); n > MaxReportBytes {
		t.Errorf("size = %d, want at most %d", n, MaxReportBytes)
	}
	if NewSettingsReport(RepoRules{}, MachineRules{}, AgentRules{}, AgentClaude, PermissionsSafe).Empty() != true {
		t.Error("nothing to report is empty")
	}
}

// Review (KIN-425): the panel never claims an approval applied when it did not: outside safe mode, and for Codex (which
// takes no allow lines), the approved lines are reported as dropped, with the mode.
func TestReportKeepsApprovedLinesDroppedWhereAllowLinesDoNotApply(t *testing.T) {
	t.Parallel()
	repo := repoWithHash(hashA)
	rules := EffectiveRules(repo, MachineRules{}, SettingsApproval{Path: RepoClaudeSettings, SHA256: hashA, Allow: []string{"Bash(make lint)"}})
	for _, c := range []struct {
		agent string
		p     Permissions
	}{{AgentClaude, PermissionsReadOnly}, {AgentClaude, PermissionsBypass}, {AgentCodex, PermissionsSafe}} {
		r := NewSettingsReport(repo, MachineRules{}, rules, c.agent, c.p)
		if len(r.Approved) != 0 || !slices.Contains(r.Dropped, "Bash(make lint)") || len(r.Dropped) != 3 || r.Mode != c.p {
			t.Errorf("%s %s: approved %q dropped %q mode %q", c.agent, c.p, r.Approved, r.Dropped, r.Mode)
		}
	}
}

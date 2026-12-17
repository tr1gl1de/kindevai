package cliagent

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// bashRuleMatches is Claude Code's documented matching of one Bash rule against one simple command (code.claude.com
// permissions, "Wildcard patterns"): `*` is any text, ":*" at the end is " *", a trailing " *" that is the only wildcard
// also matches the bare command, no `*` is an exact match. The installed CLI is checked against the same rules in
// realgit_integration_test.go; this model keeps the table below fast and runnable in CI.
func bashRuleMatches(rule, cmd string) bool {
	pat, ok := strings.CutPrefix(rule, "Bash(")
	if !ok || !strings.HasSuffix(pat, ")") {
		return false
	}
	pat = strings.TrimSuffix(pat, ")")
	if p, ok := strings.CutSuffix(pat, ":*"); ok {
		pat = p + " *"
	}
	if strings.Count(pat, "*") == 1 && strings.HasSuffix(pat, " *") && cmd == strings.TrimSuffix(pat, " *") {
		return true
	}
	parts := strings.Split(pat, "*")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile(`^` + strings.Join(parts, ".*") + `$`).MatchString(cmd)
}

// decide is Claude Code's answer for one simple command in print mode: a deny line wins, then an allow line; anything
// else would prompt, which print mode refuses.
func decide(allow, deny []string, cmd string) string {
	match := func(l []string) bool {
		return slices.ContainsFunc(l, func(r string) bool { return bashRuleMatches(r, cmd) })
	}
	switch {
	case match(deny):
		return "deny"
	case match(allow):
		return "allow"
	}
	return "prompt"
}

// AC (KIN-476): safe mode's settings allow only git log/show/diff/status/rev-parse and the listing forms of git branch,
// each line with the subcommand before any wildcard; read-only and the bypass carry none of the platform's git lines.
func TestClaudeSafeModeAllowsOnlyReadOnlyGit(t *testing.T) {
	t.Parallel()
	s := claudeSettings(t, Claude{}.Args(domain.AgentRequest{}, domain.PermissionsSafe))
	readOnly := []string{"log", "show", "diff", "status", "rev-parse", "branch"}
	for _, l := range s.Permissions.Allow {
		sub, ok := strings.CutPrefix(l, "Bash(git ")
		word, _, _ := strings.Cut(strings.TrimSuffix(sub, ")"), " ")
		if !ok || !slices.Contains(readOnly, word) {
			t.Errorf("allow line %q is not a read-only git subcommand", l)
		}
	}
	for _, sub := range readOnly {
		if decide(s.Permissions.Allow, s.Permissions.Deny, "git "+sub) != "allow" {
			t.Errorf("bare git %s is not allowed", sub)
		}
	}
	for _, p := range []domain.Permissions{domain.PermissionsReadOnly, domain.PermissionsBypass} {
		s := claudeSettings(t, Claude{}.Args(domain.AgentRequest{}, p))
		if len(s.Permissions.Allow)+len(s.Permissions.Deny) != 0 {
			t.Errorf("%s: %+v", p, s.Permissions)
		}
	}
}

// AC (KIN-476): what the generated safe-mode settings decide per command: read-only git runs; options that write
// (--output), run programs (--ext-diff, --textconv, -c, --exec-path), read or act outside the worktree (--no-index,
// -C, --git-dir, --work-tree), shell expansions that could assemble such an option, writing git branch forms and git
// push/commit/config never run.
func TestSafeModeGitDecisions(t *testing.T) {
	t.Parallel()
	s := claudeSettings(t, Claude{}.Args(domain.AgentRequest{}, domain.PermissionsSafe))
	cases := map[string]string{
		"git log":                             "allow",
		"git log --oneline -20":               "allow",
		"git log --format=%h %s -- a.go":      "allow",
		"git log -1 HEAD@{1}":                 "allow",
		"git show HEAD~1:internal/x.go":       "allow",
		"git show --stat HEAD":                "allow",
		"git diff":                            "allow",
		"git diff --stat origin/dev...HEAD":   "allow",
		"git diff --no-ext-diff HEAD":         "allow",
		"git status --porcelain":              "allow",
		"git rev-parse --show-toplevel":       "allow",
		"git branch":                          "allow",
		"git branch -a":                       "allow",
		"git branch -vv":                      "allow",
		"git branch --show-current":           "allow",
		"git branch --list feature/*":         "allow",
		"git branch --contains HEAD":          "allow",
		"git branch --merged dev":             "allow",
		"git log -1 --output=/home/u/.bashrc": "deny",
		"git log -1 --output /home/u/.bashrc": "deny",
		"git diff --output=x HEAD":            "deny",
		"git show --ext-diff HEAD":            "deny",
		"git log -p --no-textconv":            "allow",
		"git diff --ext HEAD":                 "deny",
		"git log -p --textconv":               "deny",
		"git diff --no-index /etc/passwd a":   "deny",
		"git -c core.pager=sh log":            "deny",
		"git --no-pager -c core.pager=sh log": "deny",
		"git --config-env=core.pager=X log":   "deny",
		"git -C /other log":                   "deny",
		"git --no-pager -C /other log":        "deny",
		"git --git-dir=/other/.git log":       "deny",
		"git --work-tree=/other status":       "deny",
		"git --exec-path=/tmp log":            "deny",
		"git log $X":                          "deny",
		"git log `id`":                        "deny",
		"git log --o{u,}tput=x":               "deny",
		"git log --o{u..u}tput=x":             "deny",
		"git push origin HEAD":                "deny",
		"git push":                            "deny",
		"git commit -m x":                     "deny",
		"git commit":                          "deny",
		"git config user.name x":              "deny",
		"git config --get user.name":          "deny",
		"git branch new":                      "prompt",
		"git branch -v new":                   "prompt",
		"git branch -D dev":                   "prompt",
		"git branch -m a b":                   "prompt",
		"git branch --all -M a b":             "prompt",
		"git checkout dev":                    "prompt",
		"git reset --hard":                    "prompt",
		"git clean -fdx":                      "prompt",
		"git stash":                           "prompt",
		"git fetch":                           "prompt",
		"git tag v1":                          "prompt",
		"git remote add x y":                  "prompt",
		"git logx":                            "prompt",
		"gitk":                                "prompt",
	}
	for cmd, want := range cases {
		if got := decide(s.Permissions.Allow, s.Permissions.Deny, cmd); got != want {
			t.Errorf("%q: %s, want %s", cmd, got, want)
		}
	}
}

// AC (KIN-476, KIN-423..425): the repository's rules still only narrow read-only git: its deny line refuses an
// allowed git command, and its allow line, even one the operator grants on the machine, cannot re-open git push.
func TestRepositoryRulesOnlyNarrowSafeGit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	writeMachineClaude(t, f.home, `{"permissions":{"allow":["Bash(git push *)","Bash(git -C *)"]}}`)
	r := f.request(domain.AgentClaude)
	r.Repo = domain.RepoRules{Claude: domain.ClaudeRules{Allow: []string{"Bash(git push *)", "Bash(git -C *)"},
		Deny: []string{"Bash(git log *)"}}}
	s := claudeSettings(t, args(t, f.adapter(Claude{}), r, domain.PermissionsSafe))
	for cmd, want := range map[string]string{
		"git log -1":           "deny",
		"git status":           "allow",
		"git push origin HEAD": "deny",
		"git -C /other status": "deny",
	} {
		if got := decide(s.Permissions.Allow, s.Permissions.Deny, cmd); got != want {
			t.Errorf("%q: %s, want %s", cmd, got, want)
		}
	}
	if i, j := slices.Index(s.Permissions.Deny, safeGitDeny[0]), slices.Index(s.Permissions.Deny, "Bash(git log *)"); i < 0 || j < i {
		t.Errorf("deny order: %q", s.Permissions.Deny)
	}
}

// The model of Claude Code's matching itself, on the documented examples.
func TestBashRuleMatches(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		rule, cmd string
		want      bool
	}{
		{"Bash(npm run build)", "npm run build", true},
		{"Bash(npm run build)", "npm run build --watch", false},
		{"Bash(npm run *)", "npm run", true},
		{"Bash(npm run *)", "npm install", false},
		{"Bash(git log * main)", "git log --output=x main", true},
		{"Bash(git log * main)", "git log main", false},
		{"Bash(ls *)", "ls", true},
		{"Bash(ls *)", "lsof", false},
		{"Bash(ls*)", "lsof", true},
		{"Bash(ls:*)", "ls -la", true},
		{"Bash(* --help *)", "npm --help", false},
		{"Read(./x)", "./x", false},
	} {
		if got := bashRuleMatches(c.rule, c.cmd); got != c.want {
			t.Errorf("%s ~ %q = %v", c.rule, c.cmd, got)
		}
	}
}

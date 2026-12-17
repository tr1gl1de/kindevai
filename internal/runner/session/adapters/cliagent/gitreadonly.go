package cliagent

import (
	"fmt"
	"os"
	"strconv"
)

// Read-only git in Claude's safe mode (KIN-476). Safe mode denies every shell command in print mode, so without these
// lines the agent cannot even run `git log`. The platform allows a few read-only git subcommands and denies the forms
// of them that write files, run programs or leave the worktree; everything else still prompts, which print mode
// denies.
//
// How Claude Code matches (code.claude.com permissions; realgit_integration_test.go runs the installed CLI): a rule
// matches the command text, `*` stands for any text, a trailing " *" also matches the bare command; a compound
// command (`|`, `;`, `&&`, …) runs only when every part is allowed, and a deny line beats any allow line, the
// operator's included. So:
//   - every allow line starts with `git <subcommand>`: git's global options (-c, -C, --exec-path, --git-dir, …), which
//     come before the subcommand, never match one;
//   - `git branch` is allowed only in its listing forms: with a name, `git branch -v x` creates a branch;
//   - the deny lines refuse, anywhere in a git command, the options that write a file (--output) or run a configured
//     program (--ext-diff, --textconv), --no-index (it reads files outside the repository), the global options above,
//     and the expansions with which the shell could assemble such an option out of the matched text (`$`, backticks,
//     brace lists and sequences): a deny line matches words, the shell runs what it expands them to.
//
// Claude Code checks the paths of an allowed git command itself: one outside the working directories (as in `git diff
// /etc/a /etc/b`, which git compares with an implicit --no-index) or a redirect there is refused, a `cd` before git
// prompts. Verified with Claude Code 2.1.351 (verifiedClaudeGit) in a linked worktree like the runner's: there its
// built-in read-only git prompts, which is why these lines are needed at all.
//
// The worktree's git config and hooks are the platform's (the admin directory lives in the mirror, outside every
// directory Claude may edit), so a diff or textconv driver named by the repository's .gitattributes has no command.
// Claude Code refuses to write .git, a HEAD or anything under a .git directory itself (protected paths), so the agent
// cannot point the worktree at a git directory of its own either. Outside the bypass two more layers follow:
//   - safeGitEnv, in the environment of the CLI and every program it runs: configuration on the command line, which
//     beats every file, turns off what would still run a program (fsmonitor, hooks, pager, gpg; diff.external and
//     textconv drivers cannot be switched off this way; they would have to come from the platform's own repository
//     config, which names none);
//   - the isolation of the agent's own git, for the read-only subcommands safe mode allows (agentGitSubcommands): no
//     system or global configuration (the operator's ~/.gitconfig could name a pager, textconv, diff or gpg program)
//     and no transport (protocol.allow=never, no ssh; a lazy fetch of a partial clone included). The pinned git adds
//     it (gitpin.go, KIN-488), so a tool the operator allows (npm ci, go mod download, cargo with the git CLI) still
//     fetches its git dependencies with the operator's credential helpers and URL rewrites (KIN-494); there it also
//     drops the operator's GIT_PAGER, GIT_EXTERNAL_DIFF and GIT_CONFIG_PARAMETERS. Without a pinned git (no worktree
//     of git's, or no git on the CLI's PATH) isolatedGitEnv goes to the whole environment instead.
//     The price of the narrower scope: a dependency installer the operator allows fetches with the operator's git
//     credentials, a URL the agent wrote into a manifest included (KIN-A-13, follow-up KIN-495).
// The attempt's commit identity comes in GIT_AUTHOR_*/GIT_COMMITTER_* (KIN-438), so it does not depend on the global
// user.name. The bypass runs in the strict sandbox and keeps git's own configuration.

// safeGitConfig are the GIT_CONFIG_KEY_n=VALUE_n pairs of safeGitEnv: nothing a tool's git needs.
var safeGitConfig = [][2]string{
	{"core.fsmonitor", "false"},
	{"core.hooksPath", "/dev/null"},
	{"core.pager", "cat"},
	{"log.showSignature", "false"},
	{"gpg.program", "false"},
	{"gpg.ssh.program", "false"},
	{"gpg.x509.program", "false"},
}

// agentGitConfig are the pairs the agent's own read-only git gets on top of safeGitConfig: no transport.
var agentGitConfig = [][2]string{
	{"core.sshCommand", "false"},
	{"protocol.allow", "never"},
}

// agentGitSubcommands are the subcommands of safeGitAllow, the ones the pinned git isolates.
var agentGitSubcommands = []string{"log", "show", "diff", "status", "rev-parse", "branch"}

// safeGitEnv is the git environment of every program of a Claude run outside the bypass (it comes after the
// operator's variables, so it wins).
func safeGitEnv() []string {
	return append([]string{"GIT_ATTR_NOSYSTEM=1"}, gitConfigEnv(safeGitConfig)...)
}

// isolatedGitEnv is the git environment of the agent's own read-only git: safeGitEnv, no system or global
// configuration and no transport.
func isolatedGitEnv() []string {
	return append([]string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ATTR_NOSYSTEM=1"},
		gitConfigEnv(append(append([][2]string{}, safeGitConfig...), agentGitConfig...))...)
}

// gitConfigEnv is pairs as GIT_CONFIG_COUNT and GIT_CONFIG_KEY_n/VALUE_n.
func gitConfigEnv(pairs [][2]string) []string {
	env := []string{"GIT_CONFIG_COUNT=" + strconv.Itoa(len(pairs))}
	for i, kv := range pairs {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]))
	}
	return env
}

// safeGitAllow are the allow lines of safe mode.
var safeGitAllow = []string{
	"Bash(git log *)",
	"Bash(git show *)",
	"Bash(git diff *)",
	"Bash(git status *)",
	"Bash(git rev-parse *)",
	// git branch lists only bare, with -a/-r/-v alone, or with an option that implies --list (a name is then a pattern).
	"Bash(git branch)",
	"Bash(git branch -a)",
	"Bash(git branch -r)",
	"Bash(git branch -v)",
	"Bash(git branch -vv)",
	"Bash(git branch -av)",
	"Bash(git branch -avv)",
	"Bash(git branch -rv)",
	"Bash(git branch --all)",
	"Bash(git branch --remotes)",
	"Bash(git branch --show-current)",
	"Bash(git branch --list *)",
	"Bash(git branch --contains *)",
	"Bash(git branch --no-contains *)",
	"Bash(git branch --merged *)",
	"Bash(git branch --no-merged *)",
	"Bash(git branch --points-at *)",
}

// safeGitDeny are the deny lines of safe mode, before the repository's.
var safeGitDeny = []string{
	// Options of log/show/diff that write a file, run a program or read outside the repository, as a word of their own
	// (Claude Code matches the shell's words: quotes and backslashes removed); a prefix, so an abbreviation of one is
	// covered too, while --no-ext-diff and --no-textconv, the safe forms, stay allowed.
	"Bash(git * --ou*)",
	"Bash(git * --ext*)",
	"Bash(git * --textc*)",
	"Bash(git * --no-index*)",
	// Global options: configuration that runs programs, another repository or git directory, another exec path.
	"Bash(git -c *)",
	"Bash(git -* -c *)",
	"Bash(git *--config-env*)",
	"Bash(git -C *)",
	"Bash(git -* -C *)",
	"Bash(git *--exec-path*)",
	"Bash(git *--git-dir*)",
	"Bash(git *--work-tree*)",
	"Bash(git *--namespace*)",
	// Shell expansions that build a word the rules do not see: a variable, a substitution, a brace expansion (Claude
	// Code removes quotes and backslashes before it matches, so `--o''utput` is still "--output"; it also refuses
	// most of these itself — these lines keep that independent of its version). HEAD@{1} stays allowed.
	"Bash(git *$*)",
	"Bash(git *`*)",
	"Bash(git *{*,*}*)",
	"Bash(git *{*..*}*)",
	// Writes the platform does itself: the runner commits and pushes the attempt's work (workspace/adapters/gitcli).
	"Bash(git push *)",
	"Bash(git commit *)",
	"Bash(git config *)",
}

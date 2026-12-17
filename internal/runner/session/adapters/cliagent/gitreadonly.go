package cliagent

// Read-only git in Claude's safe mode (KIN-476). Safe mode denies every shell command in print mode, so without these
// lines the agent cannot even run `git log`. The platform allows a few read-only git subcommands and denies the forms
// of them that write files, run programs or leave the worktree; everything else still prompts, which print mode
// denies.
//
// How Claude Code matches (code.claude.com permissions; realgit_integration_test.go runs the installed CLI): a rule matches the command
// text, `*` stands for any text, a trailing " *" also matches the bare command; a compound command (`|`, `;`, `&&`, …)
// runs only when every part is allowed, and a deny line beats any allow line, the operator's included. So:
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
// prompts. Verified with Claude Code 2.1.351 in a linked worktree like the runner's: there its built-in read-only git
// prompts, which is why these lines are needed at all.
//
// The worktree's git config and hooks are the platform's (the admin directory lives in the mirror, outside every
// directory Claude may edit), so a diff or textconv driver named by the repository's .gitattributes has no command.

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

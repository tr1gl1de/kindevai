//go:build unix

package cliagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// The scope of the operator's git credentials (KIN-495), the layer after the pinned git (gitpin.go). Since KIN-494 a
// tool the operator allows (npm ci, go mod download, cargo with the git CLI) fetches git dependencies with the git on
// the CLI's PATH and its own environment; without this layer that meant the operator's ~/.gitconfig — credential
// helpers, URL rewrites, extra headers — and ssh keys for any URL a manifest names, one the agent wrote included.
// With a pinned git (Claude outside the bypass) every program of the run gets instead:
//   - GIT_CONFIG_GLOBAL: a configuration the runner writes into the attempt's state directory, so nothing of the
//     operator's global configuration applies (url.insteadOf, http.extraHeader, cookies, client certificates, includes);
//   - one credential helper (the list reset first, a system helper such as osxkeychain included) that passes a request
//     on to `git credential fill|approve|reject` with the operator's own configuration, from / and without the
//     caller's git variables (no repository configuration, no recursion), only when its URL lies under the scope:
//     the project's repositories on the git host (domain.GitRepositoryPrefixes) and the operator's allowlist
//     (--agent-git-allow); otherwise git asks no helper of the operator's and sends no credentials. useHttpPath gives
//     the helper the path to match;
//   - an ssh command that runs the operator's ssh (GIT_SSH_COMMAND, GIT_SSH or ssh) only for a repository under the
//     scope (ssh.variant=ssh, so git passes OpenSSH arguments) and refuses every other one; GIT_SSH_COMMAND names it
//     too (it beats core.sshCommand, and npm sets its own only when the variable is unset);
//   - KINDEV_GIT_HOME, an empty directory the pinned git makes the HOME of a tool's git, so curl reads no ~/.netrc of
//     the operator's (the helper and ssh restore the operator's HOME for the operator's own programs);
//   - the same credential and ssh keys once more as configuration on the command line (GIT_CONFIG_COUNT), which beats
//     a repository's own configuration: an agent-made repository cannot add a helper (store, reading the operator's
//     ~/.git-credentials) or an ssh command of its own. The operator's GIT_SSH*, GIT_CONFIG_PARAMETERS are dropped.
//
// The agent's own read-only git keeps the full isolation of the pinned git (no global configuration, no transport).
// What stays outside: a program the operator allows runs code of its own (an install script) that may read the
// operator's files directly, a tool's own `git -c` beats the scope, and a git run by absolute path (not the pinned
// one) still reads ~/.netrc; a --git-base-url no prefix can express scopes only the allowlist; the operator's --agent-git-credentials
// operator restores KIN-494 (their global configuration as it is).

// GitScopeDir is the directory of the scope's configuration and helpers in the attempt's state directory.
const GitScopeDir = "git-scope"

// DefaultGitBaseURL is where the project's repositories live when the runner names no other host.
const DefaultGitBaseURL = "https://github.com"

// GitCredentials is the scope of the operator's git credentials for the programs of a Claude run outside the bypass.
type GitCredentials struct {
	// Operator is the operator's opt-out (--agent-git-credentials operator): the operator's global configuration as it
	// is, for every URL (KIN-494).
	Operator bool
	// BaseURL is the runner's git host (--git-base-url; "" DefaultGitBaseURL): the project's "owner/name" repositories
	// are scoped there.
	BaseURL string
	// Allow are the operator's extra URL prefixes (--agent-git-allow; domain.GitCredentialPrefix).
	Allow []string
}

// Check validates the operator's settings and canonicalises Allow (what a log may show: never the raw input). The
// opt-out checks nothing. A git host no prefix can express (file://, an IPv6 address, percent-encoding) is no error: the
// project's repositories then get no credentials, only the allowlist does, and warning says so.
func (c *GitCredentials) Check() (warning string, err error) {
	if c.Operator {
		return "", nil
	}
	allow := make([]string, 0, len(c.Allow))
	for _, a := range c.Allow {
		p, err := domain.GitCredentialPrefix(a)
		if err != nil {
			return "", fmt.Errorf("an allowed git URL prefix: %w", ErrBadGitPrefix)
		}
		allow = append(allow, p)
	}
	c.Allow = allow
	if _, ok := c.base(); !ok {
		return "the git base URL is no https or http URL the credential scope can express: the project's repositories " +
			"get no git credentials of yours (only --agent-git-allow does)", nil
	}
	return "", nil
}

// ErrBadGitPrefix: an allowlist entry that is no URL prefix the scope can hold (the entry itself is never named: it
// could hold a credential).
var ErrBadGitPrefix = errors.New("not an https, http or ssh URL prefix without credentials, query or percent-encoding")

// base is the git host of the project's repositories; false when no prefix can express it.
func (c GitCredentials) base() (string, bool) {
	b := c.BaseURL
	if b == "" {
		b = DefaultGitBaseURL
	}
	p, err := domain.GitCredentialPrefix(b)
	if err != nil || strings.HasPrefix(p, "ssh://") {
		return "", false
	}
	return b, true
}

// prefixes are the scope of a run of the project's repositories repos.
func (c GitCredentials) prefixes(repos []string) ([]string, error) {
	var out []string
	if b, ok := c.base(); ok {
		var err error
		if out, err = domain.GitRepositoryPrefixes(b, repos); err != nil {
			return nil, err
		}
	}
	for _, a := range c.Allow {
		p, err := domain.GitCredentialPrefix(a)
		if err != nil {
			return nil, fmt.Errorf("%w", ErrBadGitPrefix)
		}
		out = append(out, p)
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// gitCredentialScript is the credential helper; %[1]s is the scope's prefixes (one per line) as a single-quoted shell
// word, %[2]s the lines that restore the operator's variables, %[3]s the pinned git (single-quoted), which from / runs
// the real one.
//
//nolint:gosec // G101: a helper script that holds no credential
const gitCredentialScript = `#!/bin/sh
# The credential helper of a tool's git (kindevai runner, KIN-495): the operator's credentials only for the
# project's repositories and the runner's allowlist.
[ -z "${KINDEV_GIT_SCOPE_INNER-}" ] || exit 0
allowed=%[1]s
nl='
'
input= proto= host= path=
while IFS= read -r line; do
	[ -n "$line" ] || break
	input=$input$line$nl
	case $line in
	protocol=*) proto=${line#protocol=} ;;
	host=*) host=${line#host=} ;;
	path=*) path=${line#path=} ;;
	esac
done
u=
case $proto in
http | https) [ -z "$host" ] || u=$(printf '%%s://%%s/' "$proto" "$host" | tr 'A-Z' 'a-z') ;;
esac
if [ -n "$u" ] && [ -n "$path" ]; then
	case /$path/ in
	*/./* | */../*) u= ;;
	*) u=$u$(printf '%%s/' "${path#/}" | sed 's#\.git/#/#g') ;;
	esac
fi
ok=
if [ -n "$u" ]; then
	while IFS= read -r p; do
		[ -n "$p" ] || continue
		case $u in "$p"*) ok=1 ;; esac
	done <<EOF
$allowed
EOF
fi
[ -n "$ok" ] || exit 0
case $1 in
get) sub=fill ;;
store) sub=approve ;;
erase) sub=reject ;;
*) exit 0 ;;
esac
cd / || exit 0
for v in $(env | sed -n 's/^\(GIT_[A-Za-z0-9_]*\)=.*/\1/p'); do unset "$v"; done
unset SSH_ASKPASS KINDEV_GIT_HOME
%[2]s
GIT_TERMINAL_PROMPT=0
KINDEV_GIT_SCOPE_INNER=1
export GIT_TERMINAL_PROMPT KINDEV_GIT_SCOPE_INNER
printf '%%s' "$input" | %[3]s -c core.askPass= -c credential.interactive=false credential "$sub" 2>/dev/null
exit 0
`

// gitSSHScript is the ssh command; %[1]s is the scope's prefixes as for gitCredentialScript, %[2]s the line that runs
// the operator's ssh.
const gitSSHScript = `#!/bin/sh
# The ssh of a tool's git (kindevai runner, KIN-495): the operator's ssh only for the project's repositories and the
# runner's allowlist.
allowed=%[1]s
n=$#
i=0
prev=
port=
host=
cmd=
for a in "$@"; do
	i=$((i + 1))
	if [ "$prev" = -p ]; then port=$a; fi
	prev=$a
	if [ "$i" -eq $((n - 1)) ]; then host=$a; fi
	if [ "$i" -eq "$n" ]; then cmd=$a; fi
done
host=$(printf '%%s' "${host##*@}" | tr 'A-Z' 'a-z')
case $port in "" | 22) ;; *) host=$host:$port ;; esac
u=
p=
case $cmd in
"git-upload-pack '"*"'" | "git-receive-pack '"*"'" | "git-upload-archive '"*"'")
	p=${cmd#* \'}
	p=${p%%\'}
	case $p in
	*\'* | "") ;;
	*)
		p=${p#/}
		case /$p/ in
		*/./* | */../*) ;;
		*) u=ssh://$host/$(printf '%%s/' "$p" | sed 's#\.git/#/#g') ;;
		esac
		;;
	esac
	;;
esac
ok=
if [ -n "$u" ] && [ -n "$host" ]; then
	while IFS= read -r q; do
		[ -n "$q" ] || continue
		case $u in "$q"*) ok=1 ;; esac
	done <<EOF
$allowed
EOF
fi
if [ -z "$ok" ]; then
	echo "kindevai: git over ssh to $host ($p) is outside the project's repositories and the runner's --agent-git-allow (KIN-495)" >&2
	exit 1
fi
%[2]s
`

// scopedEnvVars are the operator's variables the credential helper restores for the operator's own git.
var scopedEnvVars = []string{"HOME", "XDG_CONFIG_HOME", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM",
	"GIT_CONFIG_PARAMETERS"}

// droppedGitVars are the operator's git variables the programs of a scoped run do not get: what would name another
// ssh or configuration beside the scope's (the global configuration and GIT_CONFIG_COUNT are replaced).
var droppedGitVars = []string{"GIT_SSH", "GIT_SSH_COMMAND", "GIT_SSH_VARIANT", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_GLOBAL",
	"GIT_CONFIG_COUNT", "KINDEV_GIT_HOME"}

// scopeGitCredentials writes the scope of a run of the project's repositories repos into dir/GitScopeDir (dir holds
// the pinned git) and returns env with it.
func scopeGitCredentials(dir string, c GitCredentials, repos []string, env []string) ([]string, error) {
	prefixes, err := c.prefixes(repos)
	if err != nil {
		return nil, fmt.Errorf("scoping git credentials: %w", err)
	}
	scope := filepath.Join(dir, GitScopeDir)
	// As for the pinned git: whatever lies at scope (a reused state directory) is removed, never followed.
	if err := os.RemoveAll(scope); err != nil {
		return nil, fmt.Errorf("scoping git credentials: %w", err)
	}
	if err := os.Mkdir(scope, 0o700); err != nil {
		return nil, fmt.Errorf("scoping git credentials: %w", err)
	}
	allowed := shellQuote(strings.Join(prefixes, "\n"))
	var restore []string
	for _, k := range scopedEnvVars {
		if v, ok := envLookup(env, k); ok {
			restore = append(restore, k+"="+shellQuote(v)+"; export "+k)
		} else {
			restore = append(restore, "unset "+k)
		}
	}
	helper, ssh, config := filepath.Join(scope, "credential"), filepath.Join(scope, "ssh"), filepath.Join(scope, "gitconfig")
	if err := writeFileAtomic(helper, []byte(fmt.Sprintf(gitCredentialScript, allowed, strings.Join(restore, "\n"),
		shellQuote(filepath.Join(dir, GitPinDir, "git")))), 0o700); err != nil {
		return nil, fmt.Errorf("scoping git credentials: %w", err)
	}
	inner := "exec ssh \"$@\""
	home := "unset HOME"
	if v, ok := envLookup(env, "HOME"); ok {
		home = "HOME=" + shellQuote(v) + "; export HOME"
	}
	if v, ok := envLookup(env, "GIT_SSH_COMMAND"); ok && v != "" { // as git runs it
		inner = "exec /bin/sh -c " + shellQuote(v+` "$@"`) + " " + shellQuote(v) + ` "$@"`
	} else if v, ok := envLookup(env, "GIT_SSH"); ok && v != "" {
		inner = "exec " + shellQuote(v) + ` "$@"`
	}
	if err := writeFileAtomic(ssh, []byte(fmt.Sprintf(gitSSHScript, allowed, "unset KINDEV_GIT_HOME\n"+home+"\n"+inner)), 0o700); err != nil {
		return nil, fmt.Errorf("scoping git credentials: %w", err)
	}
	pairs := [][2]string{
		{"credential.helper", ""}, // resets the list: no helper of the system's or a repository's before it
		{"credential.helper", "!" + shellQuote(helper)},
		{"credential.useHttpPath", "true"},
		{"core.sshCommand", shellQuote(ssh)},
		{"ssh.variant", "ssh"},
	}
	var b strings.Builder
	b.WriteString("# The global git configuration of the programs of this attempt (kindevai runner, KIN-495): the operator's\n" +
		"# credentials and ssh only for these URL prefixes; nothing else of the operator's global configuration.\n")
	for _, p := range prefixes {
		b.WriteString("#   " + p + "\n")
	}
	section := ""
	for _, kv := range pairs {
		sec, key, _ := strings.Cut(kv[0], ".")
		if sec != section {
			b.WriteString("[" + sec + "]\n")
			section = sec
		}
		b.WriteString("\t" + key + " = " + gitConfigValue(kv[1]) + "\n")
	}
	if err := writeFileAtomic(config, []byte(b.String()), 0o600); err != nil {
		return nil, fmt.Errorf("scoping git credentials: %w", err)
	}
	out := make([]string, 0, len(env)+2*len(pairs)+len(safeGitConfig)*2+2)
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(droppedGitVars, k) && !strings.HasPrefix(k, "GIT_CONFIG_KEY_") && !strings.HasPrefix(k, "GIT_CONFIG_VALUE_") {
			out = append(out, kv)
		}
	}
	gitHome := filepath.Join(scope, "home") // the HOME of a tool's git (the pinned git sets it): no ~/.netrc of the operator's
	if err := os.Mkdir(gitHome, 0o700); err != nil {
		return nil, fmt.Errorf("scoping git credentials: %w", err)
	}
	// GIT_SSH_COMMAND too: it beats core.sshCommand, and a tool may set its own only when it is unset (npm does).
	out = append(out, "GIT_CONFIG_GLOBAL="+config, "GIT_SSH_COMMAND="+shellQuote(ssh), "GIT_SSH_VARIANT=ssh",
		"KINDEV_GIT_HOME="+gitHome)
	return append(out, gitConfigEnv(append(append([][2]string{}, safeGitConfig...), pairs...))...), nil
}

// gitConfigValue is v as a quoted value of a git configuration file.
func gitConfigValue(v string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
}

// envLookup is the last value of key in env and whether it is set.
func envLookup(env []string, key string) (string, bool) {
	v, ok := "", false
	for _, kv := range env {
		if x, found := strings.CutPrefix(kv, key+"="); found {
			v, ok = x, true
		}
	}
	return v, ok
}

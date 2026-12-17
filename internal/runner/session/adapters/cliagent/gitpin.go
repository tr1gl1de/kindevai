//go:build unix

package cliagent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Git pinned to the worktree's administrative directory (KIN-488), the third layer of Claude's git outside the bypass
// after the protected paths and safeGitEnv (gitreadonly.go). The runner's own git names the administrative directory
// in the mirror (GIT_DIR, workspace gitcli) instead of following the worktree's .git file, which the agent could
// rewrite; the agent's git does the same through a `git` first on the CLI's PATH, a script in the attempt's state
// directory (outside every directory Claude may edit) that runs the real git:
//   - pinned (GIT_DIR=<admin>, GIT_WORK_TREE=<worktree>) when it runs in the worktree or a subdirectory of it that no
//     repository of its own lies under (a directory with a .git between it and the worktree);
//   - unchanged anywhere else, when the caller names a repository itself (GIT_DIR, GIT_WORK_TREE, -C, --git-dir,
//     --work-tree) and for init and clone, which make a repository of their own (pinned, a test suite's `git init`
//     in a fresh directory of the worktree would re-initialise the administrative directory and commit to it).
//
// Exporting GIT_DIR and GIT_WORK_TREE to the CLI instead would reach every program it runs: a test suite's git in a
// temporary repository would read and commit to the attempt's repository (git init re-initialises GIT_DIR), and git
// run from a copy of another repository (ReadDirs) would answer with the attempt's repository as if run at its top.
// Claude's own git (its status at the start) goes through the same PATH. Its read-only subcommands (agentGitSubcommands)
// also get isolatedGitEnv here — no system or global configuration, no transport — wherever they run, while a tool's
// clone, ls-remote or fetch (a git dependency of npm ci) keeps the environment it was given (KIN-494).

// GitPinDir is the directory of the pinned git in the attempt's state directory.
const GitPinDir = "git-pin"

// gitPinScript is the pinned git; its %[n]s 1-4 are single-quoted shell words: 1 the real git found on the runner's
// PATH, 2 the worktree with its symlinks resolved (pwd -P gives the same form), 3 the administrative directory, 4 the
// script's own directory; 5 is the case pattern of agentGitSubcommands, 6 isolatedGitEnv as NAME='value' words. Where
// 1 is not visible (the strict sandbox shows only system directories) it runs the next git on the PATH, never itself.
const gitPinScript = `#!/bin/sh
# The agent's git (kindevai runner, KIN-488): the attempt's worktree reads its repository from the mirror's
# administrative directory, never through its .git file.
g=%[1]s
if [ ! -f "$g" ] || [ ! -x "$g" ]; then # not visible where the CLI runs (the sandbox): the next git on the PATH
	g=
	set -f
	IFS=:
	for p in $PATH; do
		case $p in /*) ;; *) continue ;; esac
		if [ "$p" != %[4]s ] && [ -f "$p/git" ] && [ -x "$p/git" ]; then g=$p/git; break; fi
	done
	unset IFS
	set +f
	if [ -z "$g" ]; then echo "git: not found" >&2; exit 127; fi
fi
sub=
skip=
for a in "$@"; do # the subcommand, after the global options and their values
	if [ -n "$skip" ]; then skip=; continue; fi
	case $a in
	-c | -C | --git-dir | --work-tree | --namespace | --super-prefix | --config-env | --attr-source) skip=1 ;;
	-*) ;;
	*) sub=$a; break ;;
	esac
done
case $sub in
%[5]s) # the read-only git of safe mode: isolated wherever it runs (KIN-494, gitreadonly.go)
	unset GIT_PAGER GIT_EXTERNAL_DIFF GIT_CONFIG_PARAMETERS
	export %[6]s ;;
*) # a tool's git with the scoped credentials (KIN-495, gitcreds.go): a HOME without the operator's ~/.netrc
	if [ -n "${KINDEV_GIT_HOME-}" ]; then HOME=$KINDEV_GIT_HOME; export HOME; fi ;;
esac
if [ -n "${GIT_DIR+x}${GIT_WORK_TREE+x}" ]; then exec "$g" "$@"; fi
skip=
for a in "$@"; do
	if [ -n "$skip" ]; then skip=; continue; fi
	case $a in
	-C | --git-dir* | --work-tree*) exec "$g" "$@" ;;
	-c | --namespace | --super-prefix | --config-env | --attr-source) skip=1 ;;
	-*) ;;
	init | clone) exec "$g" "$@" ;;
	*) break ;;
	esac
done
d=$(pwd -P 2>/dev/null) || exec "$g" "$@"
case "$d/" in
%[2]s/*) ;;
*) exec "$g" "$@" ;;
esac
while [ "$d" != %[2]s ]; do
	if [ -e "$d/.git" ]; then exec "$g" "$@"; fi
	d=${d%%/*}
done
GIT_DIR=%[3]s
GIT_WORK_TREE=%[2]s
export GIT_DIR GIT_WORK_TREE
exec "$g" "$@"
`

// shellQuote is s as one single-quoted shell word.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// pinGit writes the pinned git into dir/GitPinDir for the worktree workdir and its administrative directory gitDir
// and puts it first on env's PATH; pinned says it did. Without a git on that PATH there is nothing to pin: env is
// returned unchanged and the caller isolates the whole environment instead.
func pinGit(dir, workdir, gitDir string, env []string) (_ []string, pinned bool, _ error) {
	bin := filepath.Join(dir, GitPinDir)
	path := envValue(env, "PATH")
	real := lookPathIn(path, "git", bin)
	if real == "" {
		return env, false, nil
	}
	wt, err := filepath.EvalSymlinks(workdir)
	if err != nil {
		return nil, false, fmt.Errorf("resolving the worktree: %w", err)
	}
	// A state directory reused for the same step and fence may hold anything at bin (it is writable inside the
	// sandbox): removed, never followed (RemoveAll removes a symlink itself, not what it names).
	if err := os.RemoveAll(bin); err != nil {
		return nil, false, fmt.Errorf("creating the pinned git: %w", err)
	}
	if err := os.Mkdir(bin, 0o700); err != nil {
		return nil, false, fmt.Errorf("creating the pinned git: %w", err)
	}
	isolated := make([]string, 0, len(isolatedGitEnv()))
	for _, kv := range isolatedGitEnv() {
		k, v, _ := strings.Cut(kv, "=")
		isolated = append(isolated, k+"="+shellQuote(v))
	}
	script := fmt.Sprintf(gitPinScript, shellQuote(real), shellQuote(wt), shellQuote(gitDir), shellQuote(bin),
		strings.Join(agentGitSubcommands, " | "), strings.Join(isolated, " "))
	if err := writeFileAtomic(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		return nil, false, fmt.Errorf("writing the pinned git: %w", err)
	}
	if path != "" {
		path = bin + string(filepath.ListSeparator) + path
	} else {
		path = bin
	}
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "PATH=") {
			out = append(out, kv)
		}
	}
	return append(out, "PATH="+path), true, nil
}

// lookPathIn is the first executable regular file name in the absolute directories of path, skipping skip.
func lookPathIn(path, name, skip string) string {
	for _, d := range filepath.SplitList(path) {
		if !filepath.IsAbs(d) || filepath.Clean(d) == filepath.Clean(skip) {
			continue
		}
		p := filepath.Join(d, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// writeFileAtomic writes b to p through a temporary file in the same directory.
//
// The file is executed right after (the pinned git, the ssh wrapper). A process forked by another goroutine while the
// write descriptor is open inherits it until its own exec, and executing the file meanwhile fails with ETXTBSY
// ("text file busy", golang/go#22315). Holding the fork lock for reading from create to close keeps every fork out of
// that window, so no child ever holds the descriptor.
func writeFileAtomic(p string, b []byte, perm os.FileMode) error {
	name, err := writeTemp(filepath.Dir(p), b, perm)
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(name) }() //nolint:gosec // our own temp file in the target directory
	return os.Rename(name, p)              //nolint:gosec // our own temp file, the caller's target
}

func writeTemp(dir string, b []byte, perm os.FileMode) (string, error) {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	fail := func(err error) (string, error) {
		_ = tmp.Close()
		_ = os.Remove(name)
		return "", err
	}
	if _, err := tmp.Write(b); err != nil {
		return fail(err)
	}
	if err := tmp.Chmod(perm); err != nil {
		return fail(err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
}

package nsbox

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// The sandbox's filesystem view (KIN-80, KB KIN-A-22). The helper builds a new root on an empty tmpfs and pivots
// into it, so nothing of the host is visible unless placed there:
//
//   - systemDirs, bound read-only (symlinks such as /bin -> usr/bin are recreated), and of /etc only etcEntries
//     (no service configuration of the host: /etc/<service> may hold tokens the runner's uid can read);
//   - its own /dev (null, zero, full, random, urandom, tty), /proc, /tmp, /var/tmp and /dev/shm;
//   - the agent's HOME: a private tmpfs with copies of the CLI's login files (domain.CLIHomeFiles), never copied
//     back, and the task's CLI session store bound read-write where the CLI keeps its sessions (Spec.HomeBinds,
//     KIN-86);
//   - the attempt's worktree and state directory, read-write;
//   - the copies of the project's other repositories the agent may read (Spec.ReadOnly, KIN-329), read-only and noexec;
//   - of the worktree's repository mirror only mirrorEntries, read-only, and the worktree's own administrative
//     directory (index, HEAD) read-write;
//   - the agent's binary (and its script interpreter) when it lives outside the system directories, read-only;
//   - the releases of the runner's SDK directory that the agent's PATH names (Spec.SDKs: the Go or Node the runner
//     installed for the step), read-only but executable. The other versions and the rest of the data directory
//     stay hidden.
//
// This file holds the host-side path logic (no namespaces needed); fsview_linux.go builds the view.

// systemDirs are bound read-only into every sandbox (those that exist).
var systemDirs = []string{"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32", "/nix/store"}

// etcEntries are the parts of /etc the sandbox's /etc holds, read-only (those that exist): users, name resolution,
// the dynamic linker, TLS roots, time zone, alternatives.
var etcEntries = []string{"passwd", "group", "nsswitch.conf", "hosts", "host.conf", "gai.conf", "resolv.conf",
	"protocols", "services", "ld.so.cache", "ld.so.conf", "ld.so.conf.d", "ssl", "ca-certificates",
	"ca-certificates.conf", "pki", "localtime", "timezone", "alternatives", "os-release", "lsb-release",
	"debian_version", "mime.types", "gitconfig", "inputrc", "shells", "environment", "locale.alias", "locale.conf"}

// visibleSystem are the host paths the view shows read-only, for the preflight's probes.
func visibleSystem() []string {
	out := append([]string{}, systemDirs...)
	for _, e := range etcEntries {
		out = append(out, "/etc/"+e)
	}
	return out
}

// SystemVisible reports that the host program at path, with its symbolic links resolved, lies in the system
// directories every sandbox shows read-only (systemDirs): a tool found there runs inside a sandbox as it does on
// the host. Anything else (a home directory, a Homebrew prefix, /opt) is not there for a sandboxed agent.
func SystemVisible(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	target, err := filepath.EvalSymlinks(path)
	return err == nil && withinAny(filepath.Clean(path), systemDirs) && withinAny(target, systemDirs)
}

// mirrorEntries are what git in a worktree needs of its mirror (read-only); the other worktrees' administrative
// directories, FETCH_HEAD and the like stay hidden.
var mirrorEntries = []string{"HEAD", "config", "objects", "refs", "packed-refs", "shallow", "info"}

// within reports p == dir or p below dir.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

func withinAny(p string, dirs []string) bool {
	for _, d := range dirs {
		if within(p, d) {
			return true
		}
	}
	return false
}

// maxGitFile bounds the worktree's .git file and the gitdir file it names.
const maxGitFile = 4 << 10

func readSmall(p string, limit int64) ([]byte, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	f, err := os.Open(p) //nolint:gosec // G304: a path the sandbox owns, checked above
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(io.LimitReader(f, limit))
}

// gitDirs finds the repository mirror and the administrative directory of a worktree made by `git worktree add`
// (KIN-29). The worktree's .git file may have been rewritten by an earlier attempt's agent, so its claim is only
// trusted when the administrative directory lies in <mirror>/worktrees/<worktree's name>, inside the runner's
// data directory, and points back at this worktree; anything else exposes no repository (ok false).
func gitDirs(workdir, dataDir string) (mirror, admin string, ok bool) {
	if workdir == "" || dataDir == "" {
		return "", "", false
	}
	b, err := readSmall(filepath.Join(workdir, ".git"), maxGitFile)
	if err != nil {
		return "", "", false
	}
	gd, found := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
	if !found || !filepath.IsAbs(gd) || filepath.Clean(gd) != gd {
		return "", "", false
	}
	admin = gd
	mirror = filepath.Dir(filepath.Dir(admin))
	if filepath.Base(filepath.Dir(admin)) != "worktrees" || filepath.Base(admin) != filepath.Base(workdir) ||
		!within(mirror, dataDir) || mirror == dataDir || withinAny(workdir, []string{mirror}) {
		return "", "", false
	}
	// No symlink anywhere: the checked path is the one bound.
	if r, err := filepath.EvalSymlinks(admin); err != nil || r != admin {
		return "", "", false
	}
	back, err := readSmall(filepath.Join(admin, "gitdir"), maxGitFile)
	if err != nil || strings.TrimSpace(string(back)) != filepath.Join(workdir, ".git") {
		return "", "", false
	}
	for _, p := range []string{"HEAD", "objects"} {
		if _, err := os.Lstat(filepath.Join(mirror, p)); err != nil {
			return "", "", false
		}
	}
	return mirror, admin, true
}

// exposure places a program that lives outside the system directories into the sandbox: unit (the file, or the
// npm package holding it) is bound read-only at its own path and link, when set, is a symlink to target.
type exposure struct {
	link, target, unit string
}

// lookPath finds name on a PATH value (absolute entries only).
func lookPath(name, path string) (string, error) {
	if filepath.IsAbs(name) {
		return name, nil
	}
	if strings.Contains(name, "/") {
		return "", fmt.Errorf("%s: not an absolute path", name)
	}
	for _, d := range filepath.SplitList(path) {
		if !filepath.IsAbs(d) {
			continue
		}
		p := filepath.Join(d, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s: not found", name)
}

// packageRoot is the npm package directory holding p (…/node_modules/<name> or …/node_modules/@scope/<name>), or
// p itself.
func packageRoot(p string) string {
	i := strings.LastIndex(p, "/node_modules/")
	if i < 0 {
		return p
	}
	rest := strings.Split(p[i+len("/node_modules/"):], "/")
	n := 1
	if strings.HasPrefix(rest[0], "@") {
		n = 2
	}
	if len(rest) <= n {
		return p
	}
	return p[:i] + "/node_modules/" + strings.Join(rest[:n], "/")
}

// interpreter returns the program a script's #! line runs (`#!/usr/bin/env node` -> node), "" for a binary.
func interpreter(p string) string {
	f, err := os.Open(p) //nolint:gosec // G304: the agent's own program
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	head := make([]byte, 256)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	if !bytes.HasPrefix(head, []byte("#!")) {
		return ""
	}
	line, _, _ := bytes.Cut(head[2:], []byte("\n"))
	fs := strings.Fields(string(line))
	if len(fs) == 0 {
		return ""
	}
	if filepath.Base(fs[0]) != "env" {
		return fs[0]
	}
	for _, a := range fs[1:] {
		if !strings.HasPrefix(a, "-") && !strings.Contains(a, "=") {
			return a
		}
	}
	return ""
}

// expose returns what makes program (and its #! interpreter, found on path) runnable inside the sandbox. A
// program inside the system directories or a visible directory (the worktree, the state directory) needs nothing. An installation inside the runner's data directory, or one
// whose unit would hold a hidden directory (the data directory, a whole HOME), is refused (the sandbox then does
// not verify).
func expose(program, path string, dataDirs, hidden, visible []string) ([]exposure, error) {
	var out []exposure
	for depth := 0; program != "" && depth < 2; depth++ {
		p, err := lookPath(program, path)
		if err != nil {
			return nil, err
		}
		target, err := filepath.EvalSymlinks(p)
		if err != nil {
			return nil, fmt.Errorf("resolving %s: %w", filepath.Base(p), err)
		}
		if !withinAny(target, systemDirs) && !withinAny(target, visible) {
			unit := packageRoot(target)
			bad := withinAny(unit, dataDirs)
			for _, h := range append(append([]string{}, dataDirs...), hidden...) {
				bad = bad || h != "" && within(h, unit)
			}
			if bad {
				return nil, fmt.Errorf("%s is installed in a directory the sandbox hides", filepath.Base(p))
			}
			e := exposure{target: target, unit: unit}
			if p != target && !withinAny(p, systemDirs) {
				e.link = p
			}
			out = append(out, e)
		}
		program = interpreter(target)
	}
	return out, nil
}

// sdkReleases are the releases of the runner's SDK directory sdkDir that the PATH of env names: for an entry
// <sdkDir>/<sdk>/<version>/… the directory <sdkDir>/<sdk>/<version>, each once. The runner's wiring puts an SDK's
// bin directory on the PATH of the attempt that uses it, and nothing else of the data directory gets there.
func sdkReleases(env []string, sdkDir string) []string {
	path := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v // the last one wins, as for exec
		}
	}
	var out []string
	for _, d := range filepath.SplitList(path) {
		if !filepath.IsAbs(d) || filepath.Clean(d) != d || d == sdkDir || !within(d, sdkDir) {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(d, strings.TrimSuffix(sdkDir, "/")+"/"), "/")
		if len(parts) < 2 {
			continue
		}
		if rel := filepath.Join(sdkDir, parts[0], parts[1]); !contains(out, rel) {
			out = append(out, rel)
		}
	}
	return out
}

// checkSDK accepts a release of the runner's SDK directory to show read-only: exactly <sdkDir>/<sdk>/<version>, with
// sdkDir a directory inside the runner's data directory, reached through no link, overlapping nothing the agent may
// write (checkReadOnly).
func checkSDK(p, sdkDir string, dataDirs, writable []string) error {
	bad := func(why string) error { return fmt.Errorf("SDK directory %s: %s", p, why) }
	if sdkDir == "" || !filepath.IsAbs(sdkDir) || filepath.Clean(sdkDir) != sdkDir {
		return bad("no SDK directory of the runner")
	}
	inData := false
	for _, d := range dataDirs {
		inData = inData || (sdkDir != d && within(sdkDir, d))
	}
	if !inData {
		return bad("the SDK directory is not inside the runner's data directory")
	}
	if !filepath.IsAbs(p) || filepath.Clean(p) != p || filepath.Dir(filepath.Dir(p)) != sdkDir {
		return bad("not a release of the SDK directory")
	}
	return checkReadOnly(p, dataDirs, writable)
}

// checkReadOnly accepts a directory of copies (KIN-329): a clean path inside the runner's data directory, reached through no
// link below it, that neither holds nor lies inside a directory the agent may write.
func checkReadOnly(p string, dataDirs, writable []string) error {
	bad := func(why string) error { return fmt.Errorf("read-only directory %s: %s", p, why) }
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return bad("not a clean absolute path")
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return bad("not there")
	}
	inside := false
	for _, d := range dataDirs {
		rd, err := filepath.EvalSymlinks(d)
		if err != nil || !within(p, d) || p == d {
			continue
		}
		inside = inside || resolved == filepath.Join(rd, strings.TrimPrefix(p, strings.TrimSuffix(d, "/")))
	}
	if !inside {
		return bad("not a plain directory of the runner's data directory")
	}
	for _, w := range writable {
		for _, x := range []string{p, resolved} {
			if within(x, w) || within(w, x) {
				return bad("overlaps a writable directory")
			}
		}
	}
	return nil
}

// probes lists the host paths below root that must not exist in the sandbox: every entry except those inside a
// visible unit (bound with its contents) or equal to a visible point (a copied file, a link); an ancestor of
// something visible is searched further. At most budget paths are listed.
func probes(root string, units, points []string, budget int) []string {
	var out []string
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		ents, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range ents {
			if len(out) >= budget {
				return
			}
			p := filepath.Join(dir, e.Name())
			if withinAny(p, units) || contains(points, p) {
				continue
			}
			if ancestor(p, units) || ancestor(p, points) {
				if depth < 16 {
					walk(p, depth+1)
				}
				continue
			}
			out = append(out, p)
		}
	}
	walk(root, 0)
	return out
}

// rootProbes are the probes of a hidden root: the root itself when nothing visible lies inside it, its other
// entries when something does, and the root (a certain leak) when it lies inside something visible.
func rootProbes(root string, units, points []string) []string {
	switch {
	case root == "":
		return nil
	case withinAny(root, units):
		return []string{root}
	case ancestor(root, units) || ancestor(root, points) || contains(points, root):
		return probes(root, units, points, maxProbes)
	}
	return []string{root}
}

// maxProbes bounds the paths each filesystem leak test checks.
const maxProbes = 512

func contains(list []string, p string) bool {
	for _, l := range list {
		if l == p {
			return true
		}
	}
	return false
}

// ancestor reports p strictly above one of paths.
func ancestor(p string, paths []string) bool {
	for _, q := range paths {
		if q != p && within(q, p) {
			return true
		}
	}
	return false
}

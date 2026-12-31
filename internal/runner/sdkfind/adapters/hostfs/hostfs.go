//go:build unix

// Package hostfs finds the step tools installed on the runner's machine: on the service's PATH first, then in the
// closed list of standard directories and version managers of the sdkfind domain. A Go in /usr/local/go/bin or a
// Node under nvm is not on a service's PATH, and without this a step that needs it waited for a runner forever.
//
// What is searched is fixed by the platform; a task, a repository or the Control Plane names no directory here. A
// candidate is accepted only when it is an executable regular file that, with symbolic links resolved, stays inside
// the installation it was found in, and when the file and every directory from it up to the installation's root
// belong to root or to the runner's user and can be written by nobody else but a group the runner's user is in
// (domain.Owner.Trusts). The directories above the installation's root (/usr/local, the home directory's parents)
// are the system's and are not checked.
//
// Symbolic links are followed one at a time, not by the resolved path alone: every link of the chain, a link in
// place of a directory included, must be in a directory inside the installation that passes the same check up to
// the root. So /usr/bin/node -> /etc/alternatives/node -> /usr/bin/nodejs is not accepted though it ends where
// it started: its middle link is outside /usr, where nothing here vouches for it. A chain longer than maxLinks is
// not accepted either.
//
// What this does NOT cover, and the caller has to: a place the runner's user can write (Found.UserWritable) can
// be written by anything that runs as that user, a session of an AI CLI included. That is every place in the home
// directory (Found.InHome: ~/.local/bin, ~/go/bin, the version managers) and any other one whose file or
// directories the runner's user owns or may write through a group: a Homebrew prefix (/opt/homebrew,
// /home/linuxbrew/.linuxbrew), a /usr/local/go unpacked without sudo. A file one task leaves there
// (~/.local/bin/git) would be found for the next one. So whoever wires this into the capabilities and into a
// session's PATH must, for every Found with UserWritable, (1) put the found directories after the service's PATH,
// never before it, (2) keep them read-only or absent inside the sandbox of a session, and (3) take into account
// that asking such a binary for its version runs it outside the sandbox; Found.Version is there so that the
// version managers' tools need not be run for that. Only a Found with UserWritable false (root's, nobody else
// may write) is as safe as the service's PATH.
package hostfs

import (
	"io/fs"
	"math"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"

	"github.com/tr1gl1de/kindevai/internal/runner/sdkfind/domain"
)

// MaxVersions bounds the entries of one version manager's directory. A directory with more is not searched: a
// partial read returns whichever entries the filesystem lists first, so the highest version could not be told.
const MaxVersions = 256

// Found is a tool on this machine.
type Found struct {
	Tool string
	// Path is the binary as it is named in its directory (a link such as bin/npm is kept, not resolved).
	Path string
	// Dir is the directory to put on a session's PATH.
	Dir    string
	Origin domain.Origin
	// Source is the version manager or kind of directory (domain.Source…); empty on the service's PATH.
	Source string
	// Version is the installed version when the location keeps a directory per version (nvm, fnm, asdf, mise,
	// volta, pyenv, ~/sdk/go*) and the directory's name is one; empty elsewhere and on the service's PATH.
	Version string
	// InHome: found in the home directory of the runner's user (by the path).
	InHome bool
	// UserWritable: a session that runs as the runner's user can replace the binary: it is in the home directory,
	// or the file or a directory between it and the installation's root, a link's directory included, is the
	// runner's user's or writable by a group of its (domain.Owner.CanWrite). Always false on the service's PATH,
	// which is not looked at here. See the package comment for what the caller owes such a place.
	UserWritable bool
}

// Finder looks tools up. LookPath is the lookup used so far (the service's PATH, then the runner's own CLI
// directory); nil: nothing is on PATH.
type Finder struct {
	Layout domain.Layout
	// Self is the runner's user and its groups; a binary must be root's or its.
	Self     domain.Owner
	LookPath func(name string) (string, error)
}

// New is the Finder of this machine and this process's user. The home directory is $HOME or, for a service that
// has none, the user database's; without either the system directories are still searched.
func New(lookPath func(name string) (string, error)) *Finder {
	return &Finder{
		Layout:   domain.Layout{Home: homeDir(), GOOS: runtime.GOOS},
		Self:     domain.Owner{UID: id(os.Getuid()), GID: id(os.Getgid()), Groups: groups()},
		LookPath: lookPath,
	}
}

// groups are the supplementary groups of this process; none when they cannot be read, and then only the primary
// group may write what is found.
func groups() []uint32 {
	gids, err := os.Getgroups()
	if err != nil {
		return nil
	}
	out := make([]uint32, 0, len(gids))
	for _, g := range gids {
		out = append(out, id(g))
	}
	return out
}

// id is a user or group id of this process in the type the filesystem reports owners in. One out of range (it
// is not on unix) becomes the highest id, which no ordinary file has.
func id(n int) uint32 {
	if n < 0 || n > math.MaxUint32 {
		return math.MaxUint32
	}
	return uint32(n)
}

func homeDir() string {
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		return home
	}
	if u, err := user.Current(); err == nil && filepath.IsAbs(u.HomeDir) {
		return u.HomeDir
	}
	return ""
}

// Find returns tool from the service's PATH or, when it is not there, from the first location that has it.
func (f *Finder) Find(tool string) (Found, bool) {
	if f.LookPath != nil {
		if p, err := f.LookPath(tool); err == nil {
			return Found{Tool: tool, Path: p, Dir: filepath.Dir(p), Origin: domain.OriginPath}, true
		}
	}
	for _, loc := range domain.Locations(tool, f.Layout) {
		if p, version, writable, ok := f.lookIn(loc, tool); ok {
			return Found{Tool: tool, Path: p, Dir: filepath.Dir(p), Origin: domain.OriginFound, Source: loc.Source,
				Version: version, InHome: loc.InHome, UserWritable: loc.InHome || writable}, true
		}
	}
	return Found{}, false
}

// FindPath has the signature of exec.LookPath, to stand in for it: the capabilities then advertise what Find
// finds. A missing tool is exec.ErrNotFound.
func (f *Finder) FindPath(tool string) (string, error) {
	if found, ok := f.Find(tool); ok {
		return found.Path, nil
	}
	return "", &exec.Error{Name: tool, Err: exec.ErrNotFound}
}

// PathDirs returns the directories to append to a session's PATH so that it has tools: one per tool found outside
// the service's PATH, in the order asked, each once. Tools on PATH or not found add nothing.
func (f *Finder) PathDirs(tools []string) []string {
	var dirs []string
	for _, tool := range tools {
		found, ok := f.Find(tool)
		if !ok || found.Origin != domain.OriginFound || slices.Contains(dirs, found.Dir) {
			continue
		}
		dirs = append(dirs, found.Dir)
	}
	return dirs
}

// lookIn returns the tool's binary in loc: in its directory or in its highest installed version that has it, then
// with that version when the directory's name says one, and whether the runner's user can write what was checked.
func (f *Finder) lookIn(loc domain.Location, tool string) (path, version string, writable, ok bool) {
	root, err := filepath.EvalSymlinks(loc.Root)
	if err != nil {
		return "", "", false, false
	}
	if loc.Dir != "" {
		p := filepath.Join(loc.Dir, tool)
		writable, ok = f.accept(p, loc.Root, root)
		return p, "", writable, ok
	}
	for _, v := range versions(loc) {
		p := filepath.Join(loc.VersionsIn, loc.Prefix+v, loc.Sub, tool)
		if writable, ok = f.accept(p, loc.Root, root); ok {
			return p, domain.VersionOf(v), writable, true
		}
	}
	return "", "", false, false
}

// versions lists the version names in loc (without the prefix), highest first; none when the directory has more
// than MaxVersions entries.
func versions(loc domain.Location) []string {
	d, err := os.Open(loc.VersionsIn)
	if err != nil {
		return nil
	}
	defer d.Close()
	names, _ := d.Readdirnames(MaxVersions + 1) // what was read before an error still counts
	if len(names) > MaxVersions {
		return nil
	}
	var out []string
	for _, name := range names {
		if v, ok := strings.CutPrefix(name, loc.Prefix); ok && v != "" {
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return domain.CompareVersions(b, a) })
	return out
}

// maxLinks bounds the symbolic links followed from a location to its binary (Linux itself follows 40).
const maxLinks = 16

// accept reports that p, a path under the location's root locRoot, is a binary to use: followed link by link from
// root (locRoot with links followed) it stays inside root, every link on the way is in a trusted directory, it
// ends in a regular executable file, and that file and the directories from it up to root can be changed only by
// those domain.Owner.Trusts lets. writable: the runner's user is one of them for the file or any such directory.
func (f *Finder) accept(p, locRoot, root string) (writable, ok bool) {
	rel, err := filepath.Rel(locRoot, p)
	if err != nil {
		return false, false
	}
	c := check{self: f.Self, root: root}
	resolved, ok := c.follow(rel)
	if !ok || !under(resolved, root) {
		return false, false
	}
	fi, err := os.Lstat(resolved)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 || !c.trusts(fi) {
		return false, false
	}
	if !c.trustsDirs(filepath.Dir(resolved)) {
		return false, false
	}
	return c.writable, true
}

// check is one candidate's walk: what is trusted is asked of self, inside root; writable collects whether the
// runner's user can write anything that was checked.
type check struct {
	self     domain.Owner
	root     string
	writable bool
}

// follow resolves rel from the root one path element at a time, as the kernel does, and returns the real path. A
// symbolic link is followed only when the directory it is in is the root or inside it and trusted up to the root:
// whoever can write that directory can point the link elsewhere after the check. An absolute link starts again
// from "/", so it is accepted when it names the installation by its real path, with no link on the way.
func (c *check) follow(rel string) (string, bool) {
	cur, pending, links := c.root, elements(rel), 0
	for len(pending) > 0 {
		el := pending[0]
		pending = pending[1:]
		switch el {
		case "", ".":
			continue
		case "..":
			cur = filepath.Dir(cur) // cur has no links in it, so its parent is the lexical one
			continue
		}
		next := filepath.Join(cur, el)
		fi, err := os.Lstat(next)
		if err != nil {
			return "", false
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			cur = next
			continue
		}
		if links++; links > maxLinks || !c.inside(cur) || !c.trustsDirs(cur) {
			return "", false
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", false
		}
		if filepath.IsAbs(target) {
			cur = string(filepath.Separator)
		}
		pending = append(elements(target), pending...)
	}
	return cur, true
}

func elements(path string) []string {
	return strings.Split(filepath.Clean(path), string(filepath.Separator))
}

// inside reports that dir is the root or in it.
func (c *check) inside(dir string) bool { return dir == c.root || under(dir, c.root) }

// trustsDirs reports that dir, a real path, and every directory above it up to and including the root are
// trusted directories.
func (c *check) trustsDirs(dir string) bool {
	for {
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() || !c.trusts(fi) {
			return false
		}
		if dir == c.root {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir || !under(dir, c.root) {
			return false
		}
		dir = parent
	}
}

func (c *check) trusts(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || !c.self.Trusts(st.Uid, st.Gid, fi.Mode().Perm()) {
		return false
	}
	if c.self.CanWrite(st.Uid, st.Gid, fi.Mode().Perm()) {
		c.writable = true
	}
	return true
}

// under reports that p is strictly inside dir.
func under(p, dir string) bool {
	return strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

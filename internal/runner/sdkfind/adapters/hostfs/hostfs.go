//go:build unix

// Package hostfs finds the step tools installed on the runner's machine: on the service's PATH first, then in the
// closed list of standard directories and version managers of the sdkfind domain. A Go in /usr/local/go/bin or a
// Node under nvm is not on a service's PATH, and without this a step that needs it waited for a runner forever.
//
// What is searched is fixed by the platform; a task, a repository or the Control Plane names no directory here. A
// candidate is accepted only when it is an executable regular file that, with symbolic links resolved, stays inside
// the installation it was found in, and when the file and every directory from it up to the installation's root
// belong to root or to the runner's user and can be written by nobody else (domain.Owner.Trusts). The directories
// above the installation's root (/usr/local, the home directory's parents) are the system's and are not checked.
//
// What this does NOT cover, and the caller has to: the places in the home directory (Found.InHome: ~/.local/bin,
// ~/go/bin, the version managers) can be written by anything that runs as the runner's user, a session of an AI
// CLI included. A file one task leaves there (~/.local/bin/git) would be found for the next one. So whoever wires
// this into the capabilities and into a session's PATH must (1) put the found directories after the service's PATH,
// never before it, (2) keep them read-only or absent inside the sandbox of a session, and (3) take into account
// that asking such a binary for its version runs it outside the sandbox; Found.Version is there so that the
// version managers' tools need not be run for that.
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
	// InHome: found in the home directory of the runner's user, where a session of the same user can write.
	InHome bool
}

// Finder looks tools up. LookPath is the lookup used so far (the service's PATH, then the runner's own CLI
// directory); nil: nothing is on PATH.
type Finder struct {
	Layout domain.Layout
	// Self is the runner's user; a binary must be root's or its.
	Self     domain.Owner
	LookPath func(name string) (string, error)
}

// New is the Finder of this machine and this process's user. The home directory is $HOME or, for a service that
// has none, the user database's; without either the system directories are still searched.
func New(lookPath func(name string) (string, error)) *Finder {
	return &Finder{
		Layout:   domain.Layout{Home: homeDir(), GOOS: runtime.GOOS},
		Self:     domain.Owner{UID: id(os.Getuid()), GID: id(os.Getgid())},
		LookPath: lookPath,
	}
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
		if p, version, ok := f.lookIn(loc, tool); ok {
			return Found{Tool: tool, Path: p, Dir: filepath.Dir(p), Origin: domain.OriginFound, Source: loc.Source,
				Version: version, InHome: loc.InHome}, true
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
// with that version when the directory's name says one.
func (f *Finder) lookIn(loc domain.Location, tool string) (path, version string, ok bool) {
	root, err := filepath.EvalSymlinks(loc.Root)
	if err != nil {
		return "", "", false
	}
	if loc.Dir != "" {
		p := filepath.Join(loc.Dir, tool)
		return p, "", f.accept(p, loc.Root, root)
	}
	for _, v := range versions(loc) {
		p := filepath.Join(loc.VersionsIn, loc.Prefix+v, loc.Sub, tool)
		if f.accept(p, loc.Root, root) {
			return p, domain.VersionOf(v), true
		}
	}
	return "", "", false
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

// accept reports that p, a path under the location's root locRoot, is a binary to use: with links followed it is
// inside root (locRoot with links followed), a regular executable file, and it and the directories that lead to it
// from the root, both as named and as resolved, can be changed only by root and the runner's user.
func (f *Finder) accept(p, locRoot, root string) bool {
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil || !under(resolved, root) {
		return false
	}
	fi, err := os.Stat(resolved)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 || !f.trusts(fi) {
		return false
	}
	return f.trustsDirs(filepath.Dir(resolved), root) && f.trustsDirs(filepath.Dir(p), locRoot)
}

// trustsDirs reports that dir and every directory above it up to and including top are trusted. A link among the
// named ones is followed: what counts is the directory it stands for (the directory holding the link is one of
// the checked ones too, being above it).
func (f *Finder) trustsDirs(dir, top string) bool {
	for {
		fi, err := os.Stat(dir)
		if err != nil || !fi.IsDir() || !f.trusts(fi) {
			return false
		}
		if dir == top {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir || !under(dir, top) {
			return false
		}
		dir = parent
	}
}

func (f *Finder) trusts(fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && f.Self.Trusts(st.Uid, st.Gid, fi.Mode().Perm())
}

// under reports that p is strictly inside dir.
func under(p, dir string) bool {
	return strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

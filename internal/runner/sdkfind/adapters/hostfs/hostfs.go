// Package hostfs finds the step tools installed on the runner's machine: on the service's PATH first, then in the
// closed list of standard directories and version managers of the sdkfind domain. A Go in /usr/local/go/bin or a
// Node under nvm is not on a service's PATH, and without this a step that needs it waited for a runner forever.
//
// What is searched is fixed by the platform; a task, a repository or the Control Plane names no directory here. A
// candidate is accepted only when it is an executable regular file that, with symbolic links resolved, stays inside
// the installation it was found in and that no other user of the machine can replace.
package hostfs

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/sdkfind/domain"
)

// MaxVersions bounds the entries read from one version manager's directory.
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
}

// Finder looks tools up. LookPath is the lookup used so far (the service's PATH, then the runner's own CLI
// directory); nil: nothing is on PATH.
type Finder struct {
	Layout   domain.Layout
	LookPath func(name string) (string, error)
}

// New is the Finder of this machine and this process's user. Without a home directory only PATH is searched.
func New(lookPath func(name string) (string, error)) *Finder {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		home = ""
	}
	return &Finder{Layout: domain.Layout{Home: home, GOOS: runtime.GOOS}, LookPath: lookPath}
}

// Find returns tool from the service's PATH or, when it is not there, from the first location that has it.
func (f *Finder) Find(tool string) (Found, bool) {
	if f.LookPath != nil {
		if p, err := f.LookPath(tool); err == nil {
			return Found{Tool: tool, Path: p, Dir: filepath.Dir(p), Origin: domain.OriginPath}, true
		}
	}
	for _, loc := range domain.Locations(tool, f.Layout) {
		if p, ok := lookIn(loc, tool); ok {
			return Found{Tool: tool, Path: p, Dir: filepath.Dir(p), Origin: domain.OriginFound, Source: loc.Source}, true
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

// lookIn returns the tool's binary in loc: in its directory or in its highest installed version that has it.
func lookIn(loc domain.Location, tool string) (string, bool) {
	root, err := filepath.EvalSymlinks(loc.Root)
	if err != nil {
		return "", false
	}
	if loc.Dir != "" {
		p := filepath.Join(loc.Dir, tool)
		return p, accept(p, root)
	}
	for _, v := range versions(loc) {
		p := filepath.Join(loc.VersionsIn, loc.Prefix+v, loc.Sub, tool)
		if accept(p, root) {
			return p, true
		}
	}
	return "", false
}

// versions lists the version names in loc (without the prefix), highest first.
func versions(loc domain.Location) []string {
	d, err := os.Open(loc.VersionsIn)
	if err != nil {
		return nil
	}
	defer d.Close()
	names, _ := d.Readdirnames(MaxVersions) // what was read before an error still counts
	var out []string
	for _, name := range names {
		if v, ok := strings.CutPrefix(name, loc.Prefix); ok && v != "" {
			out = append(out, v)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return domain.CompareVersions(b, a) })
	return out
}

// accept reports that p is a binary to use: with links followed it is inside root (already followed by the caller), a
// regular executable file, and neither it nor its directory can be written by everyone.
func accept(p, root string) bool {
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil || !strings.HasPrefix(resolved, strings.TrimSuffix(root, string(filepath.Separator))+string(filepath.Separator)) {
		return false
	}
	fi, err := os.Stat(resolved)
	if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 || fi.Mode().Perm()&0o002 != 0 {
		return false
	}
	for _, dir := range []string{filepath.Dir(resolved), filepath.Dir(p)} {
		di, err := os.Stat(dir)
		if err != nil || di.Mode().Perm()&0o002 != 0 {
			return false
		}
	}
	return true
}

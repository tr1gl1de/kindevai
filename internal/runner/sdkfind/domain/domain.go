// Package domain says where a step tool (protocol step capability) may be installed on the runner's machine
// besides the service's PATH: a closed list of standard directories and of version managers' layouts. Nothing here
// comes from a task, a repository or the Control Plane; the list is the platform's. Pure: the filesystem is looked at
// by the adapter (adapters/hostfs).
package domain

import (
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
)

// Origin says how the runner got a tool; it is reported with the tool in the capabilities.
type Origin string

const (
	// OriginPath: on the service's PATH (or in the runner's own CLI directory), as before.
	OriginPath Origin = "path"
	// OriginFound: installed on the machine outside the service's PATH, in one of Locations.
	OriginFound Origin = "found"
)

// Sources of a location: the version manager or the kind of directory. Fixed names, shown to the owner.
const (
	SourceGoDist   = "go-dist" // /usr/local/go, the layout of the official tarball
	SourceGoSDK    = "go-sdk"  // ~/sdk/go<version>, golang.org/dl
	SourceGoBin    = "go-bin"  // ~/go/bin
	SourceNvm      = "nvm"
	SourceFnm      = "fnm"
	SourceVolta    = "volta"
	SourceMise     = "mise"
	SourceAsdf     = "asdf"
	SourcePyenv    = "pyenv"
	SourceHomebrew = "homebrew"
	SourceUserBin  = "user-bin" // ~/.local/bin
	SourceDocker   = "docker"   // ~/.docker/bin (Docker Desktop)
	SourceSystem   = "system"   // /usr/local/bin, /usr/bin
)

// tools is the closed list of what is looked for: the step capabilities. The AI CLIs are not here: the runner
// installs and finds them itself (cliinstall).
var tools = []string{"docker", "git", "go", "make", "node", "npm", "python3"}

// Tools returns the tools that have locations, sorted (a copy).
func Tools() []string { return append([]string(nil), tools...) }

// Layout is the machine: the home directory of the runner's user and the OS. FSRoot prefixes the absolute system
// directories (tests); empty means "/". Home may be empty (a system service often has no HOME): then only the
// system directories are locations. A Home that is not an absolute path is no home.
type Layout struct {
	Home   string
	GOOS   string
	FSRoot string
}

// Location is one place a tool's binary may be in. Either Dir is set (the binary is Dir/<tool>), or VersionsIn is:
// then every entry of VersionsIn whose name starts with Prefix is one installed version and the binary is
// VersionsIn/<entry>/Sub/<tool>; the highest version wins.
//
// Root is the installation the location belongs to: the binary, with symbolic links resolved, must stay inside
// Root (also resolved), so a link that leads out of the installation is not accepted.
type Location struct {
	Source     string
	Root       string
	Dir        string
	VersionsIn string
	Prefix     string
	Sub        string
	// InHome: the location is in the home directory of the runner's user, so a session of an AI CLI that runs as
	// that user can write there (see the package comment of adapters/hostfs).
	InHome bool
}

// Owner is the runner's user: the user and the primary group of its process.
type Owner struct{ UID, GID uint32 }

// Trusts reports that a file or directory with this owner, group and permissions cannot be changed by another
// user of the machine than root and the runner's own.
//
// The group may write only when it is the runner's own primary group: with a group per user (umask 002) the
// directories of a version manager are like that. Where that group is shared (staff on macOS) and the owner let
// it write, its members are trusted as the owner trusted them.
func (o Owner) Trusts(uid, gid uint32, perm fs.FileMode) bool {
	if uid != 0 && uid != o.UID {
		return false
	}
	if perm&0o002 != 0 {
		return false
	}
	return perm&0o020 == 0 || gid == o.GID
}

// Locations lists where tool may be, in the order they are tried. An unknown tool has none. Without a home
// directory the places in it are left out and the system ones stay.
func Locations(tool string, l Layout) []Location {
	if !known(tool) {
		return nil
	}
	if !filepath.IsAbs(l.Home) {
		l.Home = ""
	}
	b := builder{l: l}
	switch tool {
	case "go":
		b.bin(SourceGoDist, b.sys("/usr/local/go"))
		b.versions(SourceGoSDK, b.home("sdk"), "", "go", "bin")
		b.homebrew()
		b.versions(SourceMise, b.home(".local/share/mise"), "installs/go", "", "bin")
		b.versions(SourceAsdf, b.home(".asdf"), "installs/golang", "", "go/bin")
		b.userBin()
		b.bin(SourceGoBin, b.home("go"))
	case "node", "npm":
		b.versions(SourceNvm, b.home(".nvm"), "versions/node", "v", "bin")
		for _, root := range b.fnmRoots() {
			b.versions(SourceFnm, root, "node-versions", "v", "installation/bin")
		}
		b.versions(SourceVolta, b.home(".volta"), "tools/image/node", "", "bin")
		b.versions(SourceMise, b.home(".local/share/mise"), "installs/node", "", "bin")
		b.versions(SourceAsdf, b.home(".asdf"), "installs/nodejs", "", "bin")
		b.homebrew()
		b.userBin()
	case "python3":
		b.versions(SourcePyenv, b.home(".pyenv"), "versions", "", "bin")
		b.versions(SourceMise, b.home(".local/share/mise"), "installs/python", "", "bin")
		b.versions(SourceAsdf, b.home(".asdf"), "installs/python", "", "bin")
		b.homebrew()
		b.userBin()
	case "docker":
		b.homebrew()
		b.userBin()
		b.bin(SourceDocker, b.home(".docker"))
	default: // git, make
		b.homebrew()
		b.userBin()
	}
	b.bin(SourceSystem, b.sys("/usr/local"))
	b.bin(SourceSystem, b.sys("/usr"))
	return b.out
}

func known(tool string) bool {
	for _, t := range tools {
		if t == tool {
			return true
		}
	}
	return false
}

type builder struct {
	l   Layout
	out []Location
}

// home is a path in the home directory; empty without one, and add leaves such a location out.
func (b *builder) home(rel string) string {
	if b.l.Home == "" {
		return ""
	}
	return filepath.Join(b.l.Home, filepath.FromSlash(rel))
}

func (b *builder) sys(abs string) string {
	return filepath.Join(b.l.FSRoot, filepath.FromSlash(abs))
}

func (b *builder) add(loc Location) {
	if loc.Root == "" {
		return
	}
	loc.InHome = b.l.Home != "" &&
		(loc.Root == b.l.Home || strings.HasPrefix(loc.Root, b.l.Home+string(filepath.Separator)))
	b.out = append(b.out, loc)
}

// bin is the location root/bin.
func (b *builder) bin(source, root string) {
	b.add(Location{Source: source, Root: root, Dir: filepath.Join(root, "bin")})
}

func (b *builder) versions(source, root, in, prefix, sub string) {
	b.add(Location{Source: source, Root: root, VersionsIn: filepath.Join(root, filepath.FromSlash(in)),
		Prefix: prefix, Sub: filepath.FromSlash(sub)})
}

// homebrew: the prefixes Homebrew installs into (Apple Silicon, Linuxbrew). An Intel Mac's prefix is /usr/local,
// which every tool has as a system location.
func (b *builder) homebrew() {
	if b.l.GOOS == "darwin" {
		b.bin(SourceHomebrew, b.sys("/opt/homebrew"))
		return
	}
	b.bin(SourceHomebrew, b.sys("/home/linuxbrew/.linuxbrew"))
	b.bin(SourceHomebrew, b.home(".linuxbrew"))
}

// userBin is ~/.local/bin; a link from it may lead anywhere inside the home directory, not out of it.
func (b *builder) userBin() {
	b.add(Location{Source: SourceUserBin, Root: b.l.Home, Dir: b.home(".local/bin")})
}

func (b *builder) fnmRoots() []string {
	roots := []string{b.home(".local/share/fnm"), b.home(".fnm")}
	if b.l.GOOS == "darwin" {
		roots = append([]string{b.home("Library/Application Support/fnm")}, roots...)
	}
	return roots
}

// VersionOf is the version a version directory's name says (the entry without the location's Prefix): the name
// when it is dotted numbers with an optional pre-release ("1.22.3", "1.23rc1"); empty for an alias ("latest",
// "lts-iron") or anything else, which says no version.
func VersionOf(name string) string {
	nums, rest := versionNumbers(name)
	if len(nums) == 0 || len(name) > maxVersionLen {
		return ""
	}
	for i := 0; i < len(rest); i++ {
		if !versionChar(rest[i]) {
			return ""
		}
	}
	return name
}

func versionChar(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '.' || c == '-' || c == '+'
}

// maxVersionLen bounds a version reported from a directory's name.
const maxVersionLen = 64

// CompareVersions orders two version directory names (a Location's entry without its Prefix): by their leading
// dotted numbers, a release above its pre-release ("1.23" > "1.23rc1"), and a name without a leading number (an
// alias such as "latest" or "system") below every numbered one. Equal ones are ordered by name, so the result is
// stable.
func CompareVersions(a, b string) int {
	na, ra := versionNumbers(a)
	nb, rb := versionNumbers(b)
	for i := 0; i < len(na) || i < len(nb); i++ {
		var x, y int
		if i < len(na) {
			x = na[i]
		}
		if i < len(nb) {
			y = nb[i]
		}
		if x != y {
			return cmpInt(x, y)
		}
	}
	if (len(na) == 0) != (len(nb) == 0) { // an alias against a number
		return cmpInt(len(na), len(nb))
	}
	if (ra == "") != (rb == "") { // a release against a pre-release
		if ra == "" {
			return 1
		}
		return -1
	}
	return strings.Compare(a, b)
}

// maxVersionParts bounds the numbers read from a name; a number too long to be a version part ends the reading.
const maxVersionParts = 4

func versionNumbers(s string) (nums []int, rest string) {
	for len(nums) < maxVersionParts {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == 0 || i > 9 {
			break
		}
		n, _ := strconv.Atoi(s[:i])
		nums, s = append(nums, n), s[i:]
		if !strings.HasPrefix(s, ".") {
			break
		}
		s = s[1:]
	}
	return nums, s
}

func cmpInt(x, y int) int {
	switch {
	case x < y:
		return -1
	case x > y:
		return 1
	}
	return 0
}

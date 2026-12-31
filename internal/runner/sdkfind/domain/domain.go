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
	// that user can write there (see the package comment of adapters/hostfs). It is by the path only: a place
	// outside the home directory that the runner's user owns (a Homebrew prefix) is as writable, which the adapter
	// tells from the owners (Owner.CanWrite).
	InHome bool
}

// Owner is the runner's user: the user, the primary group and the supplementary groups of its process.
type Owner struct {
	UID, GID uint32
	Groups   []uint32
}

// Trusts reports that a file or directory with this owner, group and permissions cannot be changed by another
// user of the machine than root, the runner's own and those the owner let in through a group of the runner's.
//
// The group may write only when the runner's user is in it: its primary group (with a group per user, umask 002,
// the directories of a version manager are like that) or a supplementary one (Homebrew makes its prefix
// ug=rwx with the group admin, while the primary group on macOS is staff). Where such a group is shared, its
// members are trusted as the owner trusted them: they are the ones who administer the installation. A group the
// runner's user is not in is another user's way in.
func (o Owner) Trusts(uid, gid uint32, perm fs.FileMode) bool {
	if uid != 0 && uid != o.UID {
		return false
	}
	if perm&0o002 != 0 {
		return false
	}
	return perm&0o020 == 0 || o.memberOf(gid)
}

// CanWrite reports that the runner's user itself can change a file or directory with this owner, group and
// permissions: it owns it (an owner can always give itself the permission), a group it is in may write, or it is
// root. What a session of an AI CLI that runs as the runner's user can do too.
func (o Owner) CanWrite(uid, gid uint32, perm fs.FileMode) bool {
	return o.UID == 0 || uid == o.UID || perm&0o002 != 0 || perm&0o020 != 0 && o.memberOf(gid)
}

func (o Owner) memberOf(gid uint32) bool {
	if gid == o.GID {
		return true
	}
	for _, g := range o.Groups {
		if g == gid {
			return true
		}
	}
	return false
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
// when it is one to four dotted numbers with an optional suffix that starts with a letter, "-" or "+" ("1.22.3",
// "1.23rc1", "21.0.0-rc.1"); empty for an alias ("latest", "lts-iron") or anything else ("1.", "1..2",
// "1.2.3.4.5"), which says no version.
func VersionOf(name string) string {
	if nums, _ := parseVersion(name); len(nums) == 0 {
		return ""
	}
	return name
}

// parseVersion reads a version name: its numbers and the suffix after them. No numbers: the name is no version.
func parseVersion(name string) (nums []int, suffix string) {
	nums, suffix = versionNumbers(name)
	if len(nums) == 0 || len(name) > maxVersionLen || !versionSuffix(suffix) {
		return nil, ""
	}
	return nums, suffix
}

// versionSuffix reports that s is what may follow a version's numbers: nothing, or a pre-release or build that
// starts with a letter, "-" or "+", has only letters, digits, ".", "-" and "+" and does not end with a dot.
func versionSuffix(s string) bool {
	if s == "" {
		return true
	}
	if c := s[0]; c == '.' || c >= '0' && c <= '9' || s[len(s)-1] == '.' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !versionChar(s[i]) {
			return false
		}
	}
	return true
}

func versionChar(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '.' || c == '-' || c == '+'
}

// maxVersionLen bounds a version reported from a directory's name.
const maxVersionLen = 64

// CompareVersions orders two version directory names (a Location's entry without its Prefix): by their dotted
// numbers, a release above its pre-release ("1.23" > "1.23rc1"), and a name that is no version (VersionOf: an
// alias such as "latest" or "system", or a malformed one such as "1..2") below every version. Equal ones are
// ordered by name, so the result is stable.
func CompareVersions(a, b string) int {
	na, ra := parseVersion(a)
	nb, rb := parseVersion(b)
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

// maxVersionParts bounds the numbers of a version.
const maxVersionParts = 4

// versionNumbers reads the leading dotted numbers of s, at most maxVersionParts of them; rest is what follows. A
// dot belongs to the numbers only between two of them, so rest keeps a trailing or doubled dot, a fifth number
// (".5") and a number too long to be a version part.
func versionNumbers(s string) (nums []int, rest string) {
	for {
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == 0 || i > 9 {
			return nums, s
		}
		n, _ := strconv.Atoi(s[:i])
		nums, s = append(nums, n), s[i:]
		if len(nums) == maxVersionParts || len(s) < 2 || s[0] != '.' || s[1] < '0' || s[1] > '9' {
			return nums, s
		}
		s = s[1:]
	}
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

package domain_test

import (
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkfind/domain"
)

func TestToolsAreTheStepCapabilities(t *testing.T) {
	t.Parallel()
	if got, want := domain.Tools(), protocol.StepCapabilities(); !slices.Equal(got, want) {
		t.Fatalf("Tools() = %v, want the step capabilities %v", got, want)
	}
}

func TestLocationsAreAClosedListInsideHomeAndSystemDirs(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"linux", "darwin"} {
		for _, tool := range domain.Tools() {
			t.Run(goos+"/"+tool, func(t *testing.T) {
				t.Parallel()
				l := domain.Layout{Home: "/home/u", GOOS: goos, FSRoot: "/fs"}
				locs := domain.Locations(tool, l)
				if len(locs) == 0 {
					t.Fatal("no locations")
				}
				for _, loc := range locs {
					dir := loc.Dir
					if (loc.Dir == "") == (loc.VersionsIn == "") {
						t.Errorf("%+v: exactly one of Dir and VersionsIn must be set", loc)
					}
					if dir == "" {
						dir = loc.VersionsIn
					}
					if loc.Source == "" || loc.Root == "" {
						t.Errorf("%+v: no source or root", loc)
					}
					if dir != loc.Root && !strings.HasPrefix(dir, loc.Root+string(filepath.Separator)) {
						t.Errorf("%+v: outside its root", loc)
					}
					if !strings.HasPrefix(loc.Root, "/home/u") && !strings.HasPrefix(loc.Root, "/fs/") {
						t.Errorf("%+v: neither in the home directory nor under the filesystem root", loc)
					}
				}
			})
		}
	}
}

func TestLocationsUnknownTool(t *testing.T) {
	t.Parallel()
	l := domain.Layout{Home: "/home/u", GOOS: "linux"}
	for _, tool := range []string{"claude", "codex", "", "../go", "go/../../bin/sh", "bash"} {
		if locs := domain.Locations(tool, l); locs != nil {
			t.Errorf("Locations(%q) = %v, want none", tool, locs)
		}
	}
}

// Regression: a system service often has no HOME (systemd without User=, a launchd daemon). The system
// directories are still searched then; only the places in the home directory are left out.
func TestLocationsWithoutHomeAreTheSystemOnes(t *testing.T) {
	t.Parallel()
	sources := func(tool, goos, home string) []string {
		var out []string
		for _, loc := range domain.Locations(tool, domain.Layout{Home: home, GOOS: goos, FSRoot: "/fs"}) {
			if !strings.HasPrefix(loc.Root, "/fs/") {
				t.Errorf("%s on %s, home %q: %+v is not a system directory", tool, goos, home, loc)
			}
			if loc.InHome {
				t.Errorf("%s on %s, home %q: %+v says it is in the home directory", tool, goos, home, loc)
			}
			if len(out) == 0 || out[len(out)-1] != loc.Source {
				out = append(out, loc.Source)
			}
		}
		return out
	}
	for _, home := range []string{"", "relative/home", "."} { // a home that is not an absolute path is none
		tests := []struct {
			tool, goos string
			want       []string
		}{
			{"go", "linux", []string{"go-dist", "homebrew", "system"}},
			{"go", "darwin", []string{"go-dist", "homebrew", "system"}},
			{"node", "linux", []string{"homebrew", "system"}},
			{"npm", "darwin", []string{"homebrew", "system"}},
			{"python3", "linux", []string{"homebrew", "system"}},
			{"docker", "darwin", []string{"homebrew", "system"}},
			{"git", "linux", []string{"homebrew", "system"}},
			{"make", "darwin", []string{"homebrew", "system"}},
		}
		for _, tt := range tests {
			if got := sources(tt.tool, tt.goos, home); !slices.Equal(got, tt.want) {
				t.Errorf("%s on %s, home %q: sources %v, want %v", tt.tool, tt.goos, home, got, tt.want)
			}
		}
	}
}

func TestLocationsInHomeAreMarked(t *testing.T) {
	t.Parallel()
	for _, goos := range []string{"linux", "darwin"} {
		for _, tool := range domain.Tools() {
			var inHome int
			for _, loc := range domain.Locations(tool, domain.Layout{Home: "/home/u", GOOS: goos, FSRoot: "/fs"}) {
				under := loc.Root == "/home/u" || strings.HasPrefix(loc.Root, "/home/u/")
				if loc.InHome != under {
					t.Errorf("%s on %s: %+v: InHome = %v, want %v", tool, goos, loc, loc.InHome, under)
				}
				if under {
					inHome++
				}
			}
			if inHome == 0 {
				t.Errorf("%s on %s: no location in the home directory", tool, goos)
			}
		}
	}
}

func TestOwnerTrusts(t *testing.T) {
	t.Parallel()
	self := domain.Owner{UID: 1000, GID: 1000, Groups: []uint32{1000, 80, 20}}
	tests := []struct {
		name     string
		uid, gid uint32
		perm     fs.FileMode
		want     bool
	}{
		{"the runner's own file", 1000, 1000, 0o755, true},
		{"root's file", 0, 0, 0o755, true},
		{"root's file, private", 0, 0, 0o700, true},
		{"another user's file", 1001, 1000, 0o755, false},
		{"another user's file nobody else may write", 1001, 1001, 0o700, false},
		{"anyone may write", 1000, 1000, 0o757, false},
		{"root's, anyone may write", 0, 0, 0o777, false},
		{"anyone may write, sticky (as /tmp)", 0, 0, 0o777 | fs.ModeSticky, false},
		{"the runner's own group may write (umask 002)", 1000, 1000, 0o775, true},
		{"root's file the runner's group may write", 0, 1000, 0o775, true},
		{"another group may write", 1000, 50, 0o775, false},
		{"root's group may write", 0, 0, 0o775, false},
		{"another group may only read", 1000, 50, 0o750, true},
		{"a supplementary group of the runner may write (Homebrew: admin)", 1000, 80, 0o775, true},
		{"root's, a supplementary group of the runner may write", 0, 80, 0o775, true},
		{"another user's, a supplementary group of the runner may write", 1001, 80, 0o775, false},
		{"a supplementary group may write, and anyone", 1000, 80, 0o777, false},
	}
	for _, tt := range tests {
		if got := self.Trusts(tt.uid, tt.gid, tt.perm); got != tt.want {
			t.Errorf("%s: Trusts(%d, %d, %v) = %v, want %v", tt.name, tt.uid, tt.gid, tt.perm, got, tt.want)
		}
	}
	if (domain.Owner{UID: 1000, GID: 1000}).Trusts(1000, 80, 0o775) {
		t.Error("without supplementary groups only the primary group may write")
	}
	root := domain.Owner{}
	if !root.Trusts(0, 0, 0o775) || root.Trusts(1000, 1000, 0o755) {
		t.Error("a runner that is root trusts root's files only")
	}
}

// CanWrite is what Found.UserWritable is told from: the runner's user, and so a session of an AI CLI that runs
// as it, can change the file or directory.
func TestOwnerCanWrite(t *testing.T) {
	t.Parallel()
	self := domain.Owner{UID: 1000, GID: 1000, Groups: []uint32{1000, 80}}
	tests := []struct {
		name     string
		uid, gid uint32
		perm     fs.FileMode
		want     bool
	}{
		{"its own", 1000, 1000, 0o755, true},
		{"its own, read-only (it can chmod)", 1000, 1000, 0o555, true},
		{"root's, nobody else may write", 0, 0, 0o755, false},
		{"root's, its primary group may write", 0, 1000, 0o775, true},
		{"root's, a supplementary group of its may write", 0, 80, 0o775, true},
		{"root's, its group may only read", 0, 80, 0o755, false},
		{"root's, another group may write", 0, 50, 0o775, false},
		{"anyone may write", 0, 0, 0o777, true},
	}
	for _, tt := range tests {
		if got := self.CanWrite(tt.uid, tt.gid, tt.perm); got != tt.want {
			t.Errorf("%s: CanWrite(%d, %d, %v) = %v, want %v", tt.name, tt.uid, tt.gid, tt.perm, got, tt.want)
		}
	}
	if !(domain.Owner{}).CanWrite(0, 0, 0o755) {
		t.Error("a runner that is root can write everywhere")
	}
}

func TestLocationsOrder(t *testing.T) {
	t.Parallel()
	sources := func(tool, goos string) []string {
		var out []string
		for _, loc := range domain.Locations(tool, domain.Layout{Home: "/home/u", GOOS: goos}) {
			if len(out) == 0 || out[len(out)-1] != loc.Source {
				out = append(out, loc.Source)
			}
		}
		return out
	}
	tests := []struct {
		tool, goos string
		want       []string
	}{
		{"go", "linux", []string{"go-dist", "go-sdk", "homebrew", "mise", "asdf", "user-bin", "go-bin", "system"}},
		{"node", "linux", []string{"nvm", "fnm", "volta", "mise", "asdf", "homebrew", "user-bin", "system"}},
		{"npm", "darwin", []string{"nvm", "fnm", "volta", "mise", "asdf", "homebrew", "user-bin", "system"}},
		{"python3", "linux", []string{"pyenv", "mise", "asdf", "homebrew", "user-bin", "system"}},
		{"docker", "darwin", []string{"homebrew", "user-bin", "docker", "system"}},
		{"git", "linux", []string{"homebrew", "user-bin", "system"}},
		{"make", "linux", []string{"homebrew", "user-bin", "system"}},
	}
	for _, tt := range tests {
		if got := sources(tt.tool, tt.goos); !slices.Equal(got, tt.want) {
			t.Errorf("%s on %s: sources %v, want %v", tt.tool, tt.goos, got, tt.want)
		}
	}
}

func TestVersionOf(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"1.22.3":                       "1.22.3",
		"20.11.1":                      "20.11.1",
		"1.23rc1":                      "1.23rc1",
		"22":                           "22",
		"3.13.0a1":                     "3.13.0a1",
		"21.0.0-rc.1":                  "21.0.0-rc.1",
		"latest":                       "",
		"lts-iron":                     "",
		"system":                       "",
		"":                             "",
		"v20.11.1":                     "", // the prefix is the location's, not the version's
		"1.22.3+build.5":               "1.22.3+build.5",
		"1.2.3.4":                      "1.2.3.4",
		"1.2.3.4-rc1":                  "1.2.3.4-rc1",
		"1.":                           "",
		"1..2":                         "",
		".1":                           "",
		"1.2.3.4.5":                    "", // more numbers than a version has
		"1.2.3.":                       "",
		"1.2-rc.":                      "",
		"1.2-":                         "1.2-",
		"1.2 && id":                    "",
		"1.2\n3":                       "",
		"1.2/../..":                    "",
		"99999999999999999999.1":       "",
		"1." + strings.Repeat("0", 80): "",
	} {
		if got := domain.VersionOf(name); got != want {
			t.Errorf("VersionOf(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	t.Parallel()
	// each list is in ascending order
	for _, asc := range [][]string{
		{"9.11.2", "18.20.0", "20.9.0", "20.11.1"},
		{"1.9", "1.21.13", "1.22rc1", "1.22", "1.22.0", "1.22.3"},
		{"latest", "lts", "system", "0.1", "22", "22.3.0"},
		{"", "1"},
		{"99999999999999999999.1", "1.0"},       // not a version number: an alias
		{"1.2.3.4.5", "1.2.3.4-rc1", "1.2.3.4"}, // a fifth number: no version, below every version
		{"1.", "1..2", "latest", "0.0.1", "1", "1.2"},
	} {
		for i := range asc {
			for j := range asc {
				got, want := domain.CompareVersions(asc[i], asc[j]), 0
				switch {
				case i < j:
					want = -1
				case i > j:
					want = 1
				}
				if got != want {
					t.Errorf("CompareVersions(%q, %q) = %d, want %d", asc[i], asc[j], got, want)
				}
			}
		}
	}
}

package domain_test

import (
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

func TestLocationsUnknownToolOrNoHome(t *testing.T) {
	t.Parallel()
	l := domain.Layout{Home: "/home/u", GOOS: "linux"}
	for _, tool := range []string{"claude", "codex", "", "../go", "go/../../bin/sh", "bash"} {
		if locs := domain.Locations(tool, l); locs != nil {
			t.Errorf("Locations(%q) = %v, want none", tool, locs)
		}
	}
	if locs := domain.Locations("go", domain.Layout{GOOS: "linux"}); locs != nil {
		t.Errorf("no home: %v, want none", locs)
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

func TestCompareVersions(t *testing.T) {
	t.Parallel()
	// each list is in ascending order
	for _, asc := range [][]string{
		{"9.11.2", "18.20.0", "20.9.0", "20.11.1"},
		{"1.9", "1.21.13", "1.22rc1", "1.22", "1.22.0", "1.22.3"},
		{"latest", "lts", "system", "0.1", "22", "22.3.0"},
		{"", "1"},
		{"99999999999999999999.1", "1.0"}, // not a version number: an alias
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

package domain

import (
	"errors"
	"testing"
)

func TestParseSeed(t *testing.T) {
	t.Parallel()
	s, err := ParseSeed("Acme/API=/home/dev/src/api/")
	if err != nil || s.Repository != "Acme/API" || s.Path != "/home/dev/src/api" {
		t.Fatalf("%+v %v", s, err)
	}
	for _, bad := range []string{"", "acme/api", "acme/api=", "acme/api=relative/path", "acme/api=./x", "acme=/x",
		"../x/y=/x", "acme/.git=/x", "=/x", "acme/api=/x\nb"} {
		if _, err := ParseSeed(bad); !errors.Is(err, ErrInvalidSeed) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestParseSeedsRefusesDuplicates(t *testing.T) {
	t.Parallel()
	seeds, err := ParseSeeds([]string{"acme/api=/a", "acme/web=/b"})
	if err != nil || len(seeds) != 2 || seeds.For("ACME/Api") != "/a" || seeds.For("acme/web") != "/b" || seeds.For("x/y") != "" {
		t.Fatalf("%v %v", seeds, err)
	}
	if got := seeds.Repositories(); len(got) != 2 || got[0] != "acme/api" || got[1] != "acme/web" {
		t.Fatalf("repositories %v", got)
	}
	if _, err := ParseSeeds([]string{"acme/api=/a", "Acme/Api=/b"}); !errors.Is(err, ErrInvalidSeed) {
		t.Fatalf("duplicate: %v", err)
	}
	if _, err := ParseSeeds(make([]string, MaxSeeds+1)); !errors.Is(err, ErrInvalidSeed) {
		t.Fatalf("too many: %v", err)
	}
	if s, err := ParseSeeds(nil); err != nil || len(s) != 0 {
		t.Fatalf("none: %v %v", s, err)
	}
}

func TestRemoteMatches(t *testing.T) {
	t.Parallel()
	gh := "https://github.com"
	for _, tc := range []struct {
		remote, base, repo string
		want               bool
	}{
		{"https://github.com/acme/api.git", gh, "acme/api", true},
		{"https://github.com/Acme/Api", gh, "acme/api", true},
		{"https://github.com/acme/api/", gh, "acme/api", true},
		{"https://user@github.com/acme/api.git", gh, "acme/api", true},
		{"git@github.com:acme/api.git", gh, "acme/api", true},
		{"ssh://git@github.com/acme/api.git", gh, "acme/api", true},
		{"ssh://git@github.com:22/acme/api", gh, "acme/api", true},
		{"https://gitlab.com/acme/api.git", gh, "acme/api", false},
		{"https://github.com/acme/web.git", gh, "acme/api", false},
		{"https://github.com/evil/acme/api.git", gh, "acme/api", false},
		{"https://github.com.evil.com/acme/api.git", gh, "acme/api", false},
		{"git@github.com:other/api.git", gh, "acme/api", false},
		{"/srv/git/acme/api.git", "file:///srv/git", "acme/api", true},
		{"file:///srv/git/acme/api", "file:///srv/git", "acme/api", true},
		{"/srv/other/acme/api.git", "file:///srv/git", "acme/api", false},
		{"https://ghe.example.com/scm/acme/api.git", "https://ghe.example.com/scm", "acme/api", true},
		{"", gh, "acme/api", false},
		{"https://github.com/acme/api.git", gh, "bad", false},
	} {
		if got := RemoteMatches(tc.remote, tc.base, tc.repo); got != tc.want {
			t.Errorf("RemoteMatches(%q, %q, %q) = %v", tc.remote, tc.base, tc.repo, got)
		}
	}
}

// Review finding: the reported names keep the operator's spelling.
func TestSeedsKeepTheRepositorySpelling(t *testing.T) {
	t.Parallel()
	s, err := ParseSeeds([]string{"Acme/Api=/a"})
	if err != nil || s.For("acme/api") != "/a" || s.Repositories()[0] != "Acme/Api" {
		t.Fatalf("%v %v", s, err)
	}
}

package domain

import (
	"errors"
	"slices"
	"testing"
)

// AC (KIN-495): an operator's allowlist entry becomes one canonical URL prefix (scheme, lower-case host, path segments
// without .git, a trailing slash) or is refused: anything that could carry a credential, a query or a path that walks
// up never reaches the scoped helper.
func TestGitCredentialPrefix(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"https://github.com/acme":               "https://github.com/acme/",
		"https://GitHub.com/acme/":              "https://github.com/acme/",
		"https://github.com/acme/lib.git":       "https://github.com/acme/lib/",
		"https://git.corp.example":              "https://git.corp.example/",
		"https://git.corp.example:8443/a/b":     "https://git.corp.example:8443/a/b/",
		"https://github.com:443/acme":           "https://github.com/acme/",
		"http://127.0.0.1:8080/partner":         "http://127.0.0.1:8080/partner/",
		"ssh://git@github.com/acme/":            "ssh://github.com/acme/",
		"ssh://git@github.com:22/acme":          "ssh://github.com/acme/",
		"ssh://git@git.corp.example:2222/x":     "ssh://git.corp.example:2222/x/",
		"git@github.com:acme/lib.git":           "ssh://github.com/acme/lib/",
		"github.com:acme":                       "ssh://github.com/acme/",
		"https://github.com/acme/My_Lib-2.x":    "https://github.com/acme/My_Lib-2.x/",
		"https://github.com/acme/lib.git/info/": "https://github.com/acme/lib/info/",
	} {
		got, err := GitCredentialPrefix(in)
		if err != nil || got != want {
			t.Errorf("GitCredentialPrefix(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"",
		"github.com",                          // no scheme, no path: ambiguous
		"ftp://github.com/acme",               // a scheme the helper never serves
		"file:///srv/git",                     // no credentials to scope
		"https://user:secret@github.com/acme", // a credential in the entry
		"https://token@github.com/acme",
		"https:///acme",
		"https://github.com/acme?x=1",
		"https://github.com/acme#x",
		"https://github.com/acme/../evil",
		"https://github.com/./acme",
		"https://github.com/acme//lib",
		"https://github.com/ac me",
		"https://github.com/acme/'x",
		"https://github.com/acme/$(id)",
		"https://github.com/acme/%2e%2e",
		"https://git hub.com/acme",
		"https://github.com/acme\n/x",
		"ssh://git@github.com:x/acme",
		"tok:secret@host:path",             // review: a credential before the scp host
		"git@github.com:acme/tok:secret@x", // ":" or "@" in a path segment
		"https://github.com/acme/a@b",
		"ssh://git@github.com/acme/a:b",
		"git@host:a@b:c",
	} {
		if got, err := GitCredentialPrefix(in); !errors.Is(err, ErrInvalidGitPrefix) {
			t.Errorf("GitCredentialPrefix(%q) = %q, %v; want ErrInvalidGitPrefix", in, got, err)
		}
	}
}

// AC (KIN-495): the project's repositories are scoped to themselves on the git host — over https and, for a host
// without a path prefix, over ssh — never to their owner as a whole.
func TestGitRepositoryPrefixes(t *testing.T) {
	t.Parallel()
	got, err := GitRepositoryPrefixes("https://github.com", []string{"acme/app", "acme/lib", "acme/app"})
	want := []string{"https://github.com/acme/app/", "https://github.com/acme/lib/", "ssh://github.com/acme/app/",
		"ssh://github.com/acme/lib/"}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("github: %q %v; want %q", got, err, want)
	}
	got, err = GitRepositoryPrefixes("https://ghe.corp.example/git/", []string{"acme/app"})
	if want := []string{"https://ghe.corp.example/git/acme/app/"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("a base with a path: %q %v; want %q", got, err, want)
	}
	got, err = GitRepositoryPrefixes("http://127.0.0.1:8080", []string{"acme/app"})
	if want := []string{"http://127.0.0.1:8080/acme/app/", "ssh://127.0.0.1/acme/app/"}; err != nil || !slices.Equal(got, want) {
		t.Errorf("a local base: %q %v; want %q", got, err, want)
	}
	if got, err := GitRepositoryPrefixes("https://github.com", nil); err != nil || len(got) != 0 {
		t.Errorf("no repositories: %q %v", got, err)
	}
	for _, repos := range [][]string{{"acme"}, {"acme/app/x"}, {"../app"}, {"acme/.git"}, {"acme/a b"}, {""}} {
		if _, err := GitRepositoryPrefixes("https://github.com", repos); !errors.Is(err, ErrInvalidGitPrefix) {
			t.Errorf("%q: %v; want ErrInvalidGitPrefix", repos, err)
		}
	}
	if _, err := GitRepositoryPrefixes("ftp://github.com", []string{"acme/app"}); !errors.Is(err, ErrInvalidGitPrefix) {
		t.Errorf("a bad base: %v", err)
	}
}

// AC (KIN-495): the request names the project's repositories as owner/name only.
func TestAgentRequestGitRepositories(t *testing.T) {
	t.Parallel()
	r := validRequest()
	r.GitRepositories = []string{"acme/app", "acme/lib.js"}
	if err := r.Check(); err != nil {
		t.Errorf("valid: %v", err)
	}
	for _, bad := range []string{"acme", "acme/app/x", ".x/app", "acme/..", "acme/a'b", "acme/a\nb"} {
		r.GitRepositories = []string{bad}
		if err := r.Check(); !errors.Is(err, ErrInvalidAgentRequest) {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

package domain

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"unicode"
)

// Seed repositories (KIN-167): a repository the runner's operator already has checked out on the runner machine,
// used as an object source when the repository's mirror is created, so a large repository starts fast. Seeds are
// configured only on the runner (ai-runner run --repo-seed owner/name=/abs/path); the Control Plane never sends a
// path, it only learns which repositories have a seed.

// ErrInvalidSeed: a --repo-seed value that is not "owner/name=/absolute/path".
var ErrInvalidSeed = errors.New("invalid repository seed: want owner/name=/absolute/path")

// MaxSeeds bounds the seeds of one runner (and the repository names it reports).
const MaxSeeds = 64

// Seed is one configured seed: the repository and the local checkout (or bare repository) holding it.
type Seed struct {
	Repository string
	Path       string
}

// ParseSeed parses "owner/name=/absolute/path"; the path is cleaned.
func ParseSeed(s string) (Seed, error) {
	repo, p, ok := strings.Cut(s, "=")
	if !ok {
		return Seed{}, fmt.Errorf("%w: %q", ErrInvalidSeed, s)
	}
	if _, _, err := SplitRepository(repo); err != nil {
		return Seed{}, fmt.Errorf("%w: %q: %w", ErrInvalidSeed, s, err)
	}
	if !path.IsAbs(p) || strings.ContainsFunc(p, unicode.IsControl) {
		return Seed{}, fmt.Errorf("%w: %q: the path must be absolute", ErrInvalidSeed, s)
	}
	return Seed{Repository: repo, Path: path.Clean(p)}, nil
}

// Seeds maps a repository (lower case: GitHub names are case-insensitive) to its seed path.
type Seeds map[string]string

// ParseSeeds parses every value; a repository given twice is refused.
func ParseSeeds(values []string) (Seeds, error) {
	if len(values) > MaxSeeds {
		return nil, fmt.Errorf("%w: at most %d seeds", ErrInvalidSeed, MaxSeeds)
	}
	out := Seeds{}
	for _, v := range values {
		s, err := ParseSeed(v)
		if err != nil {
			return nil, err
		}
		k := strings.ToLower(s.Repository)
		if _, dup := out[k]; dup {
			return nil, fmt.Errorf("%w: %s is given twice", ErrInvalidSeed, s.Repository)
		}
		out[k] = s.Path
	}
	return out, nil
}

// For returns the seed path of repository ("" when it has none).
func (s Seeds) For(repository string) string { return s[strings.ToLower(repository)] }

// Repositories lists the seeded repositories, sorted.
func (s Seeds) Repositories() []string {
	out := make([]string, 0, len(s))
	for r := range s {
		out = append(out, r)
	}
	slices.Sort(out)
	return out
}

// RemoteMatches reports whether remote (a seed's remote.origin.url: an http(s), ssh or file URL, scp-like
// user@host:path or a local path) names repository on the host of base (the runner's git base URL). Hosts and
// paths compare case-insensitively; a trailing ".git" or "/" is ignored.
func RemoteMatches(remote, base, repository string) bool {
	owner, name, err := SplitRepository(repository)
	if err != nil || remote == "" {
		return false
	}
	b, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil {
		return false
	}
	host, p, ok := splitRemote(remote)
	if !ok || !strings.EqualFold(host, b.Hostname()) {
		return false
	}
	p = strings.TrimSuffix(strings.TrimRight(p, "/"), ".git")
	want := "/" + owner + "/" + name
	return strings.EqualFold(p, strings.TrimRight(b.Path, "/")+want) || (host != "" && strings.EqualFold(p, want))
}

// splitRemote returns a remote's host (empty for a local path) and path.
func splitRemote(remote string) (host, p string, ok bool) {
	if strings.Contains(remote, "://") {
		u, err := url.Parse(remote)
		if err != nil {
			return "", "", false
		}
		return u.Hostname(), u.Path, true
	}
	if strings.HasPrefix(remote, "/") {
		return "", remote, true
	}
	// scp-like [user@]host:path
	hp, rest, found := strings.Cut(remote, ":")
	if !found || strings.Contains(hp, "/") {
		return "", "", false
	}
	if _, h, at := strings.Cut(hp, "@"); at {
		hp = h
	}
	return hp, "/" + strings.TrimLeft(rest, "/"), true
}

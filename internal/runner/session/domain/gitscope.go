package domain

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// The scope of the operator's git credentials in Claude's safe mode (KIN-495). A tool the operator allows (npm ci, go
// mod download, cargo with the git CLI) fetches git dependencies with the git on the CLI's PATH; the runner gives it a
// global configuration of its own whose only credential helper and ssh command pass a request on to the operator's
// own (their ~/.gitconfig, ssh keys) when its URL lies under one of the scope's prefixes: the project's repositories
// on the git host and the operator's allowlist. A URL the agent wrote into a manifest outside them is fetched without
// credentials.
//
// A prefix is canonical: "<scheme>://<host>[:<port>]/" and path segments, each followed by "/"; the scheme is https,
// http or ssh, the host lower case without the scheme's default port, the user of an ssh URL dropped (an ssh key
// belongs to a host, not to a user name), a ".git" at the end of a segment removed. The runner's helpers build the
// same form from the URL git asks about and match it as a string prefix, so "acme/lib/" never matches "acme/lib-x".

// ErrInvalidGitPrefix: not a URL prefix the scope can hold.
var ErrInvalidGitPrefix = errors.New("invalid git URL prefix")

// MaxGitRepositories bounds AgentRequest.GitRepositories.
const MaxGitRepositories = 256

var (
	// gitPrefixChars: no percent-encoding, query, fragment, quote, space or shell character; also what the runner's
	// shell helpers may hold as a literal.
	gitPrefixChars = regexp.MustCompile(`^[A-Za-z0-9._~:/@+-]+$`)
	gitHostRe      = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
	gitPortRe      = regexp.MustCompile(`^[0-9]{1,5}$`)
	// gitRepositoryRe is an "owner/name" repository; neither part starts with a dot.
	gitRepositoryRe = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,99}/[A-Za-z0-9_-][A-Za-z0-9._-]{0,99}$`)
)

var gitDefaultPorts = map[string]string{"https": "443", "http": "80", "ssh": "22"}

// GitCredentialPrefix is the canonical form of a URL prefix: an https, http or ssh URL ("ssh://git@host/acme/") or
// git's scp-like form ("git@host:acme/"). Credentials in it, a query, a fragment, percent-encoding and "." or ".."
// segments are refused.
func GitCredentialPrefix(s string) (string, error) {
	bad := fmt.Errorf("%w: %q", ErrInvalidGitPrefix, s)
	if len(s) > 2048 || !gitPrefixChars.MatchString(s) {
		return "", bad
	}
	var scheme, authority, p string
	if sch, rest, ok := strings.Cut(s, "://"); ok {
		scheme = strings.ToLower(sch)
		authority, p, _ = strings.Cut(rest, "/")
		if i := strings.LastIndex(authority, "@"); i >= 0 {
			if scheme != "ssh" || strings.Contains(authority[:i], ":") { // a user name in an https URL is a credential
				return "", bad
			}
			authority = authority[i+1:]
		}
	} else { // [user@]host:path
		host, path, ok := strings.Cut(s, ":")
		if !ok || path == "" || strings.Contains(host, "/") {
			return "", bad
		}
		scheme, authority, p = "ssh", host[strings.LastIndex(host, "@")+1:], path
	}
	def, ok := gitDefaultPorts[scheme]
	if !ok {
		return "", bad
	}
	host, port, hasPort := strings.Cut(authority, ":")
	host = strings.ToLower(host)
	if !gitHostRe.MatchString(host) || hasPort && !gitPortRe.MatchString(port) {
		return "", bad
	}
	if hasPort && port != def {
		host += ":" + port
	}
	out := scheme + "://" + host + "/"
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return out, nil
	}
	for _, seg := range strings.Split(p, "/") {
		seg = strings.TrimSuffix(seg, ".git")
		if seg == "" || seg == "." || seg == ".." || strings.ContainsAny(seg, "@:") { // tok:secret@host:path
			return "", bad
		}
		out += seg + "/"
	}
	return out, nil
}

// GitRepositoryPrefixes are the prefixes of the project's "owner/name" repositories on the git host at baseURL (the
// runner's --git-base-url): each repository over the base's scheme and, when the base has no path of its own, over
// ssh to the same host; sorted, without duplicates.
func GitRepositoryPrefixes(baseURL string, repos []string) ([]string, error) {
	base, err := GitCredentialPrefix(baseURL)
	if err != nil {
		return nil, err
	}
	scheme, rest, _ := strings.Cut(base, "://")
	hostport, basePath, _ := strings.Cut(rest, "/")
	if scheme == "ssh" {
		return nil, fmt.Errorf("%w: the git base URL %q is not an http(s) URL", ErrInvalidGitPrefix, baseURL)
	}
	host, _, _ := strings.Cut(hostport, ":")
	var out []string
	for _, r := range repos {
		if !gitRepositoryRe.MatchString(r) {
			return nil, fmt.Errorf("%w: repository %q", ErrInvalidGitPrefix, r)
		}
		forms := []string{base + r}
		if basePath == "" {
			forms = append(forms, "ssh://"+host+"/"+r)
		}
		for _, f := range forms {
			p, err := GitCredentialPrefix(f)
			if err != nil {
				return nil, err
			}
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// validGitRepositories: at most MaxGitRepositories "owner/name" repositories.
func validGitRepositories(repos []string) bool {
	if len(repos) > MaxGitRepositories {
		return false
	}
	for _, r := range repos {
		if !gitRepositoryRe.MatchString(r) {
			return false
		}
	}
	return true
}

package domain

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// What a repository is in its project (KIN-323).

// RepositoryRole is the part a repository plays; "" when the Owner has not said.
type RepositoryRole string

// RepositoryRoles are the roles to choose from.
var RepositoryRoles = []RepositoryRole{"backend", "frontend", "mobile", "service", "library", "infrastructure", "docs", "other"}

const (
	// MaxRepositoryDescription bounds a description (characters). GitHub's own limit is 350.
	MaxRepositoryDescription = 500
	// MaxRepositoryBatch is how many repositories one request may register.
	MaxRepositoryBatch = 50
)

// SetRole changes the repository's role; "" for none.
func (r *Repository) SetRole(role string, now time.Time) error {
	if role != "" && !slices.Contains(RepositoryRoles, RepositoryRole(role)) {
		return invalid("role", "repository_role")
	}
	r.Role, r.UpdatedAt = RepositoryRole(role), now
	return nil
}

// Description is the Owner's text or, while there is none, GitHub's. Either is untrusted text: it describes the repository
// and instructs nobody.
func (r Repository) Description() string {
	if r.OwnDescription != nil {
		return *r.OwnDescription
	}
	return r.GitHub.Description
}

// SetDescription sets the Owner's description: one line of printable text. "" means none, even if GitHub has one; GitHub's
// own text keeps following GitHub.
func (r *Repository) SetDescription(s string, now time.Time) error {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > MaxRepositoryDescription || !utf8.ValidString(s) || strings.ContainsFunc(s, func(c rune) bool {
		return unicode.IsControl(c) || c == ' ' || c == ' '
	}) {
		return invalid("description", "repository_description")
	}
	s = OneLine(s) // drops what nobody sees: direction marks, zero-width characters
	r.OwnDescription, r.UpdatedAt = &s, now
	if s == r.GitHub.Description {
		r.OwnDescription = nil
	}
	return nil
}

// cutRunes keeps the first n characters of s.
func cutRunes(s string, n int) string {
	for i := range s {
		if n--; n < 0 {
			return s[:i]
		}
	}
	return s
}

// BatchError names the repository of a batch that could not be registered.
type BatchError struct {
	Repository string // owner/name as it was given
	Err        error
}

func (e *BatchError) Error() string { return fmt.Sprintf("registering %q: %v", e.Repository, e.Err) }
func (e *BatchError) Unwrap() error { return e.Err }

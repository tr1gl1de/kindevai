package domain

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MCP tokens (KIN-644) let a person's own coding agent call the panel over MCP. A token acts as its owner, never with
// more than the owner may do now: it only narrows (mode, projects).

// MCPMode is what a token may do.
type MCPMode string

const (
	MCPRead MCPMode = "read" // read only
	MCPAct  MCPMode = "act"  // read and actions
)

const (
	// MCPTokenPrefix starts every token value, so a leaked one is recognised and masked.
	MCPTokenPrefix = "kmcp_"
	// MaxMCPTokens bounds one user's tokens.
	MaxMCPTokens = 20

	maxMCPTokenName     = 64
	maxMCPTokenProjects = 50
	defaultMCPTokenDays = 90
	maxMCPTokenDays     = 365
)

var mcpValueRe = regexp.MustCompile(`^kmcp_[A-Za-z0-9_-]{43}$`)

// MCPToken is a stored token: the value is shown once, only its hash is kept.
type MCPToken struct {
	ID          string
	UserID      string
	Name        string
	Mode        MCPMode
	AllProjects bool
	ProjectIDs  []string // the selected projects when not AllProjects
	Hash        []byte
	Hint        string // the last 4 characters of the value
	CreatedAt   time.Time
	LastUsedAt  *time.Time
	ExpiresAt   *time.Time // nil: never
}

// MCPTokenSpec is what the owner asks for.
type MCPTokenSpec struct {
	Name          string
	Mode          MCPMode
	AllProjects   bool
	ProjectIDs    []string
	ExpiresInDays *int // nil: 90; 0: never
}

// NewMCPToken validates the spec and returns the value (the only time it exists) and the token to store.
func NewMCPToken(random io.Reader, spec MCPTokenSpec, userID string, now time.Time) (string, MCPToken, error) {
	name := strings.TrimSpace(spec.Name)
	bad := func(field, code string) (string, MCPToken, error) {
		return "", MCPToken{}, &ValidationError{Field: field, Code: code}
	}
	switch {
	case name == "":
		return bad("name", "required")
	case utf8.RuneCountInString(name) > maxMCPTokenName:
		return bad("name", "too_long")
	case !utf8.ValidString(name) || strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }):
		return bad("name", "invalid")
	case spec.Mode != MCPRead && spec.Mode != MCPAct:
		return bad("mode", "invalid")
	case spec.AllProjects && len(spec.ProjectIDs) > 0:
		return bad("projectIds", "invalid")
	}
	ids := slices.Compact(slices.Sorted(slices.Values(spec.ProjectIDs)))
	switch {
	case !spec.AllProjects && len(ids) == 0:
		return bad("projectIds", "required")
	case len(ids) > maxMCPTokenProjects:
		return bad("projectIds", "out_of_range")
	}
	days := defaultMCPTokenDays
	if spec.ExpiresInDays != nil {
		days = *spec.ExpiresInDays
	}
	if days < 0 || days > maxMCPTokenDays {
		return bad("expiresInDays", "out_of_range")
	}
	var buf [32 + 16]byte
	if _, err := io.ReadFull(random, buf[:]); err != nil {
		return "", MCPToken{}, fmt.Errorf("generating token: %w", err)
	}
	value := MCPTokenPrefix + base64.RawURLEncoding.EncodeToString(buf[:32])
	t := MCPToken{ID: base64.RawURLEncoding.EncodeToString(buf[32:]), UserID: userID, Name: name, Mode: spec.Mode,
		AllProjects: spec.AllProjects, ProjectIDs: ids, Hash: HashMCPToken(value), Hint: value[len(value)-4:], CreatedAt: now.UTC()}
	if days > 0 {
		at := t.CreatedAt.Add(time.Duration(days) * 24 * time.Hour)
		t.ExpiresAt = &at
	}
	return value, t, nil
}

// LooksLikeMCPToken reports the shape of a token value, before any lookup.
func LooksLikeMCPToken(v string) bool { return mcpValueRe.MatchString(v) }

// HashMCPToken is what is stored. The value has 256 random bits, so a fast hash is enough (no password stretching).
func HashMCPToken(v string) []byte {
	h := sha256.Sum256([]byte(v))
	return h[:]
}

// Expired reports whether the token no longer works at now.
func (t MCPToken) Expired(now time.Time) bool { return t.ExpiresAt != nil && !now.Before(*t.ExpiresAt) }

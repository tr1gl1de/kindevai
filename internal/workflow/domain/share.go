package domain

import (
	"crypto/sha256"
	"encoding/base64"
	"time"
)

// Artifact share links (KIN-133, KB KIN-A-29 §1): an external link to one agent artifact for someone without an
// account. The link carries a random token; only its SHA-256 is stored. A link lives for its TTL (24 h by default,
// at most 7 days) and, when one-time (the default), serves the file once.

// Share link TTL bounds.
const (
	DefaultShareTTL = 24 * time.Hour
	MinShareTTL     = 5 * time.Minute
	MaxShareTTL     = 7 * 24 * time.Hour
)

// ShareTokenBytes is the token's entropy (256 bits); ShareTokenLen its unpadded base64url length.
const (
	ShareTokenBytes = 32
	ShareTokenLen   = 43
)

// ArtifactShare is one external link to an artifact.
type ArtifactShare struct {
	ID             string
	ArtifactID     string
	TaskID         string
	TokenHash      []byte // SHA-256 of the token; the token itself is never stored
	CreatedBy      string // user id
	CreatedByLogin string
	OneTime        bool
	CreatedAt      time.Time
	ExpiresAt      time.Time
	UsedAt         time.Time // last use; zero: never used
	Uses           int
}

// Active reports whether the link still serves its file at now: not expired, and not consumed when one-time.
func (s ArtifactShare) Active(now time.Time) bool {
	return now.Before(s.ExpiresAt) && (!s.OneTime || s.Uses == 0)
}

// ShareTTL turns the requested TTL in seconds into a duration: 0 is the default (24 h); anything outside
// MinShareTTL..MaxShareTTL is refused.
func ShareTTL(seconds int64) (time.Duration, error) {
	if seconds == 0 {
		return DefaultShareTTL, nil
	}
	if seconds < int64(MinShareTTL/time.Second) || seconds > int64(MaxShareTTL/time.Second) {
		return 0, invalid("ttl", "out_of_range")
	}
	return time.Duration(seconds) * time.Second, nil
}

// EncodeShareToken renders a token's random bytes as the link's path segment (unpadded base64url).
func EncodeShareToken(raw []byte) string { return base64.RawURLEncoding.EncodeToString(raw) }

// HashShareToken returns the SHA-256 a token is stored as; ok is false for anything that is not a well-formed
// token (looked up by nobody).
func HashShareToken(token string) (hash []byte, ok bool) {
	if len(token) != ShareTokenLen {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != ShareTokenBytes {
		return nil, false
	}
	sum := sha256.Sum256([]byte(token))
	return sum[:], true
}

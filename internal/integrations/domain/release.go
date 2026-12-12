package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// The release pull request (KIN-292, KB KIN-A-20): when the Owner turned it on, the platform keeps one pull request
// from a repository's integration branch into its main or master open. Opening it and writing its text is all the
// platform can do there: the transport guard refuses every merge, push and other write to main/master.

// Unreleased is what the integration branch Head has over Base (main or master).
type Unreleased struct {
	Head, Base string
	Ahead      int      // commits of Head missing in Base
	Commits    []string // their SHAs, at most MaxUnreleasedCommits
}

// MaxUnreleasedCommits bounds the commits read of a comparison.
const MaxUnreleasedCommits = 500

// releaseMarkerPrefix starts the hidden last line of a description the platform wrote; a digest of the title and the
// text above it follows.
const releaseMarkerPrefix = "<!-- kindevai:release "

func releaseMarker(title, text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(title) + "\x00" + plainText(text)))
	return releaseMarkerPrefix + hex.EncodeToString(sum[:8]) + " -->"
}

// plainText ignores the line endings and outer blank lines GitHub's editor changes.
func plainText(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }

// SignReleaseText is the description text with the marker that lets the platform rewrite it later.
func SignReleaseText(title, text string) string {
	return plainText(text) + "\n\n" + releaseMarker(title, text) + "\n"
}

// ReleaseTextIsOurs reports a title and description exactly as the platform wrote them: once a person changes either,
// the pull request's text is theirs and is left alone.
func ReleaseTextIsOurs(title, body string) bool {
	i := strings.LastIndex(body, releaseMarkerPrefix)
	return i >= 0 && strings.TrimSpace(body[i:]) == releaseMarker(title, body[:i])
}

// SameText compares descriptions regardless of line endings.
func SameText(a, b string) bool { return plainText(a) == plainText(b) }

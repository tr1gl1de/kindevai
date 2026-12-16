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

// The hidden last line of a description the platform wrote starts with a marker prefix; a digest of the title and the
// text above it follows. The prefixes are neutral (KIN-438); the release one written before is still read.
const (
	releaseMarkerPrefix       = "<!-- release-digest "
	legacyReleaseMarkerPrefix = "<!-- kindevai:release "
	pullMarkerPrefix          = "<!-- pr-digest "
)

func digestMarker(prefix, title, text string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(title) + "\x00" + plainText(text)))
	return prefix + hex.EncodeToString(sum[:8]) + " -->"
}

// signedByUs reports body ending (after trailing space) in the marker of prefix over title and the text above it.
func signedByUs(prefix, title, body string) bool {
	i := strings.LastIndex(body, prefix)
	return i >= 0 && strings.TrimSpace(body[i:]) == digestMarker(prefix, title, body[:i])
}

// plainText ignores the line endings and outer blank lines GitHub's editor changes.
func plainText(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }

// SignReleaseText is the description text with the marker that lets the platform rewrite it later.
func SignReleaseText(title, text string) string {
	return plainText(text) + "\n\n" + digestMarker(releaseMarkerPrefix, title, text) + "\n"
}

// ReleaseTextIsOurs reports a title and description exactly as the platform wrote them: once a person changes either,
// the pull request's text is theirs and is left alone.
func ReleaseTextIsOurs(title, body string) bool {
	return signedByUs(releaseMarkerPrefix, title, body) || signedByUs(legacyReleaseMarkerPrefix, title, body)
}

// SignPullText is a step pull request's description (KIN-438: the agent's text, already made inert) with the marker
// that lets the platform rewrite it while nobody edited it. Any comment in the text is dropped, so it can forge no mark.
func SignPullText(title, text string) string {
	for strings.Contains(text, "<!--") {
		text = strings.ReplaceAll(text, "<!--", "")
	}
	m := digestMarker(pullMarkerPrefix, title, text)
	if t := plainText(text); t != "" {
		return t + "\n\n" + m + "\n"
	}
	return m + "\n"
}

// PullTextIsOurs reports a step pull request's title and description (its links section aside) exactly as the
// platform wrote them.
func PullTextIsOurs(title, body string) bool {
	rest, _ := withoutSection(body)
	return signedByUs(pullMarkerPrefix, title, rest)
}

// UpdatedPullBody is the signed new description with the current body's links section kept.
func UpdatedPullBody(current, signed string) string {
	if _, sec := withoutSection(current); sec != "" {
		return strings.TrimRight(signed, " \r\n") + "\n\n" + sec + "\n"
	}
	return signed
}

// SameText compares descriptions regardless of line endings.
func SameText(a, b string) bool { return plainText(a) == plainText(b) }

package domain

import "strings"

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

// ReleaseMarker is in the description of a release pull request the platform wrote: only such a text is rewritten.
const ReleaseMarker = "<!-- kindevai:release -->"

// ReleaseTextIsOurs reports a description the platform wrote and nobody took over by removing the marker.
func ReleaseTextIsOurs(body string) bool { return strings.Contains(body, ReleaseMarker) }

// SameText compares descriptions regardless of the line endings GitHub's editor leaves.
func SameText(a, b string) bool {
	norm := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	return norm(a) == norm(b)
}

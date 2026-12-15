package domain

import (
	"bytes"
	"strings"
)

// Merging the integration branch into a work branch (KIN-389): when a step's pull request conflicts with the
// integration branch, the step's next implementer attempt starts from its work branch with the integration branch's
// head merged in (git merge, never a rebase: the published history and its review stay valid) and the conflicts left
// in the worktree for the AI CLI to resolve. Everything the merge brings in is the other side's work: untrusted data.

// Conflict is one path the merge could not merge by itself. Lines counts the lines inside its conflict regions (both
// sides and the base); Binary marks a file whose content is not text the agent can edit (or too large to read).
type Conflict struct {
	Path   string
	Lines  int
	Binary bool
}

// MaxConflictFileBytes bounds a conflicted file the runner reads to measure it; a larger one counts as binary.
const MaxConflictFileBytes = 1 << 20

// MaxConflicts bounds the conflicted paths a report lists (Total counts all of them).
const MaxConflicts = 200

// Conflict markers as git writes them (merge.conflictStyle diff3: the base section starts with "|||||||").
var (
	markerOurs      = []byte("<<<<<<< ")
	markerTheirs    = []byte(">>>>>>> ")
	markerSeparator = []byte("=======")
)

// MeasureConflict reads a conflicted file's content: the lines inside its conflict regions, and whether it is no
// text (a NUL byte in its first 8000 bytes, like git's own check).
func MeasureConflict(path string, content []byte) Conflict {
	c := Conflict{Path: path}
	if len(content) > MaxConflictFileBytes || HasNUL(content) {
		c.Binary = true
		return c
	}
	inside := false
	for line := range bytes.Lines(content) {
		switch {
		case bytes.HasPrefix(line, markerOurs):
			inside = true
			c.Lines++
		case bytes.HasPrefix(line, markerTheirs):
			if inside {
				c.Lines++
			}
			inside = false
		case inside:
			c.Lines++
		}
	}
	return c
}

// HasConflictMarkers reports content that still holds a conflict region: a line opening one, a separator line
// ("=======") and a later line closing it.
func HasConflictMarkers(content []byte) bool {
	open, separated := false, false
	for line := range bytes.Lines(content) {
		switch {
		case bytes.HasPrefix(line, markerOurs):
			open, separated = true, false
		case open && bytes.Equal(bytes.TrimRight(line, "\r\n"), markerSeparator):
			separated = true
		case open && separated && bytes.HasPrefix(line, markerTheirs):
			return true
		}
	}
	return false
}

// HasNUL reports content git treats as binary (a NUL byte in its first 8000 bytes).
func HasNUL(content []byte) bool { return bytes.IndexByte(content[:min(len(content), 8000)], 0) >= 0 }

// ParseZList splits git's NUL-terminated path list (-z), dropping empty entries.
func ParseZList(out []byte) []string {
	var paths []string
	for p := range strings.SplitSeq(string(out), "\x00") {
		if p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

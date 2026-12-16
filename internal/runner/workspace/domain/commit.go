package domain

import (
	"strings"
	"unicode"
)

// The message of the commit of work an agent left uncommitted (KIN-438): the agent writes its own commits; what it
// leaves in the worktree is committed at the attempt's end with the neutral message the assignment carries (the
// step's title), never with platform branding or a trailer.

// MaxCommitMessage bounds that message, in characters.
const MaxCommitMessage = 200

// DefaultCommitMessage is the message when the assignment carries none (an older Control Plane).
const DefaultCommitMessage = "Save the remaining changes"

// CommitMessage is the untrusted message of an assignment as one line of at most MaxCommitMessage characters, without
// control or formatting characters; DefaultCommitMessage when nothing is left.
func CommitMessage(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Cf, r):
			return -1
		case unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp):
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > MaxCommitMessage {
		s = string(r[:MaxCommitMessage-1]) + "…"
	}
	if s == "" {
		return DefaultCommitMessage
	}
	return s
}

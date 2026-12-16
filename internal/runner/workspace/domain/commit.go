package domain

import (
	"regexp"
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

const zwsp = "\u200b"

var (
	closingRe  = regexp.MustCompile(`(?i)\b(close[sd]?|fix(?:e[sd])?|resolve[sd]?)(\s*:?\s+)(https?://|[\w.-]+/[\w.-]+#\d|#\d)`)
	issueRefRe = regexp.MustCompile(`(^|[^\w&/.-])((?:[\w.-]+/[\w.-]+)?)#(\d)`)
	mentionRe  = regexp.MustCompile(`(^|[^\w])@(\w)`)
)

// hidden reports bidi controls, zero-width space, word joiner and BOM (joiners that scripts and emoji need stay).
func hidden(r rune) bool {
	return r == 0x061c || r == 0x200e || r == 0x200f || r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069 ||
		r == 0x200b || r == 0x2060 || r == 0xfeff
}

// CommitMessage is the untrusted message of an assignment as one line of at most MaxCommitMessage characters, without
// control characters or hidden text, on which GitHub links, closes or mentions nothing (a zero-width space breaks
// issue references, closing keywords and mentions); DefaultCommitMessage when nothing is left.
func CommitMessage(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case hidden(r):
			return -1
		case unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp):
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	s = closingRe.ReplaceAllString(s, "${1}"+zwsp+"${2}${3}")
	s = issueRefRe.ReplaceAllString(s, "${1}${2}#"+zwsp+"${3}")
	s = mentionRe.ReplaceAllString(s, "${1}@"+zwsp+"${2}")
	if r := []rune(s); len(r) > MaxCommitMessage {
		s = string(r[:MaxCommitMessage-1]) + "…"
	}
	if s == "" {
		return DefaultCommitMessage
	}
	return s
}

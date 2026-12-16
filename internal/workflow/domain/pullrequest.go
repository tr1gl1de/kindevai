package domain

import (
	"strings"
	"unicode"
)

// The text of a step's commits and pull request (KIN-438, KB KIN-A-20): the implementer writes it, following the
// repository's own conventions (its rules files, pull request template, language). The platform adds no branding,
// attribution or trailer: when the agent proposes nothing, the fallback is a neutral title from the step's title.
// The machine link between a pull request and its task is the work branch (feature/<task>--<step>) and the change
// set, never text in the pull request.

// Bounds of the pull request text an agent proposes, in characters.
const (
	MaxPullRequestTitle = 200
	MaxPullRequestBody  = 4000
)

// PullRequestDraft is the implementer's proposal for its step's pull request (Handoff.PullRequest): untrusted model
// output, bounded by ParseHandoff.
type PullRequestDraft struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// bound returns the draft within its bounds, nil when it has no title left.
func (d *PullRequestDraft) bound() *PullRequestDraft {
	if d == nil {
		return nil
	}
	title := oneLine(d.Title)
	if title == "" {
		return nil
	}
	return &PullRequestDraft{Title: title, Body: textBlock(d.Body, MaxPullRequestBody)}
}

// PullRequestText is the title and description of a step's pull request: the implementer's draft, or the neutral
// fallback (WorkTitle, an empty description).
func PullRequestText(t Task, stepTitle string, d *PullRequestDraft) (title, body string) {
	if d = d.bound(); d != nil {
		return d.Title, d.Body
	}
	return WorkTitle(t, stepTitle), ""
}

// WorkTitle is the neutral title of a step's work: "<issue key>: <step title>" (the task's title for a step without
// one; no key for a task without an issue), one line of at most MaxPullRequestTitle characters. It is the fallback
// title of the step's pull request and the message of the commit of work the agent left uncommitted.
func WorkTitle(t Task, stepTitle string) string {
	title := oneLine(stepTitle)
	if title == "" {
		title = oneLine(t.Title)
	}
	if r := t.Issue(); !r.IsZero() {
		title = r.Key + ": " + title
	}
	return oneLine(title)
}

// A control character or a line/paragraph separator is a break (a space in one line); a formatting character (bidi
// overrides, zero-width marks) is dropped, which also keeps the bounding idempotent (noMentions adds one).
func isBreak(r rune) bool  { return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) }
func isFormat(r rune) bool { return unicode.Is(unicode.Cf, r) }

// oneLine is untrusted text as one line of at most MaxPullRequestTitle characters with inert mentions.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case isFormat(r):
			return -1
		case isBreak(r):
			return ' '
		}
		return r
	}, s)
	return cutTo(noMentions(strings.Join(strings.Fields(s), " ")), MaxPullRequestTitle)
}

// textBlock is untrusted text of several lines (newlines and tabs kept) of at most n characters with inert mentions.
func textBlock(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && (isBreak(r) || isFormat(r)) {
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
	return cutTo(noMentions(strings.TrimSpace(s)), n)
}

// cutTo is s in at most n characters, the last one an ellipsis when it was cut.
func cutTo(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// PullRequestDraft is the newest pull request text the step's succeeded implementers proposed (a fix round that
// proposes none keeps an earlier round's), nil when none did.
func (s *Step) PullRequestDraft() *PullRequestDraft {
	for i := len(s.Attempts) - 1; i >= s.AttemptBase; i-- {
		if a := s.Attempts[i]; a.Role == StepRoleImplementer && a.State == AttemptSucceeded {
			if d := ParseHandoff(a.Report.Result).PullRequest; d != nil {
				return d
			}
		}
	}
	return nil
}

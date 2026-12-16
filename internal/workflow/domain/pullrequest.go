package domain

import (
	"regexp"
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

// invisible reports the characters dropped from untrusted text: bidi controls (they reorder what a reviewer reads),
// zero-width space, word joiner and BOM (they hide text, and inert adds the zero-width space itself, so dropping it
// first keeps the bounding idempotent). Joiners that writing systems and emoji need (U+200C, U+200D) stay.
func invisible(r rune) bool {
	switch {
	case r == '\u061c', r == '\u200e', r == '\u200f', r >= '\u202a' && r <= '\u202e', r >= '\u2066' && r <= '\u2069',
		r == '\u200b', r == '\u2060', r == '\ufeff':
		return true
	}
	return false
}

// isBreak reports a control character or a line/paragraph separator.
func isBreak(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) }

// oneLine is untrusted text as one inert line of at most MaxPullRequestTitle characters.
func oneLine(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case invisible(r):
			return -1
		case isBreak(r):
			return ' '
		}
		return r
	}, s)
	return cutTo(inert(strings.Join(strings.Fields(s), " ")), MaxPullRequestTitle)
}

// textBlock is untrusted Markdown of several lines (newlines and tabs kept), made inert, of at most n characters.
func textBlock(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if invisible(r) || r != '\n' && r != '\t' && isBreak(r) {
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
	return cutTo(inertMarkdown(strings.TrimSpace(s)), n)
}

const zwsp = "\u200b"

var (
	// closingRe: a keyword GitHub closes an issue with, before a reference or a link.
	closingRe = regexp.MustCompile(`(?i)\b(close[sd]?|fix(?:e[sd])?|resolve[sd]?)(\s*:?\s+)(https?://|[\w.-]+/[\w.-]+#\d|#\d)`)
	// refRe: #N after a non-word character, or owner/repo#N not inside a path.
	refRe     = regexp.MustCompile(`(^|[^\w&/.-])((?:[\w.-]+/[\w.-]+)?)#(\d)`)
	mentionRe = regexp.MustCompile(`(^|[^\w])@(\w)`)
	// linkRe: an inline link [text](target), refDefRe a reference definition [label]: target.
	linkRe   = regexp.MustCompile(`\[([^\[\]]*)\]\(\s*<?([^\s)>]*)>?(?:\s+"[^"]*")?\s*\)`)
	refDefRe = regexp.MustCompile(`^\s{0,3}\[[^\]]+\]:\s*<?([^\s>]*)`)
	fenceRe  = regexp.MustCompile("^\\s{0,3}(```|~~~)")
	// allowedTagRe: the only HTML kept (a collapsible section).
	allowedTagRe = regexp.MustCompile(`(?i)^(?:</?details>|<details open>|</?summary>)`)
)

// inert keeps GitHub from acting on text: closing keywords, issue references and mentions get a zero-width space.
func inert(s string) string {
	s = closingRe.ReplaceAllString(s, "${1}"+zwsp+"${2}${3}")
	s = refRe.ReplaceAllString(s, "${1}${2}#"+zwsp+"${3}")
	return mentionRe.ReplaceAllString(s, "${1}@"+zwsp+"${2}")
}

// noComments removes every "<!--": no hidden text, and no forged platform marker the platform would read back.
func noComments(s string) string {
	for strings.Contains(s, "<!--") {
		s = strings.ReplaceAll(s, "<!--", "")
	}
	return s
}

// safeURL reports a link target GitHub may follow from untrusted text: http, https and mailto only.
func safeURL(u string) bool {
	u = strings.ToLower(u)
	return strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "mailto:")
}

// inertMarkdown is untrusted Markdown that cannot act: outside code, issue references and mentions are inert (inert),
// images are not shown, HTML other than details/summary is escaped and links go only to the web or mail. Code keeps its
// text; comments are removed everywhere.
func inertMarkdown(s string) string {
	lines := strings.Split(s, "\n")
	fence := ""
	for i, l := range lines {
		l = noComments(l)
		switch m := fenceRe.FindStringSubmatch(l); {
		case m != nil && fence == "":
			fence = m[1]
		case m != nil && m[1] == fence:
			fence = ""
		case fence != "":
		case refDefRe.MatchString(l) && !safeURL(refDefRe.FindStringSubmatch(l)[1]):
			l = ""
		default:
			l = inertLine(l)
		}
		lines[i] = l
	}
	return strings.Join(lines, "\n")
}

// inertLine is one line outside a code block: its inline code spans are kept, the rest made inert.
func inertLine(l string) string {
	var b strings.Builder
	for l != "" {
		open := strings.IndexByte(l, '`')
		if open < 0 {
			b.WriteString(inertText(l))
			break
		}
		n := open
		for n < len(l) && l[n] == '`' {
			n++
		}
		ticks := l[open:n]
		end := strings.Index(l[n:], ticks)
		if end < 0 { // no closing run: not code
			b.WriteString(inertText(l))
			break
		}
		b.WriteString(inertText(l[:open]))
		b.WriteString(l[open : n+end+len(ticks)])
		l = l[n+end+len(ticks):]
	}
	return b.String()
}

// inertText is Markdown text without code.
func inertText(t string) string {
	t = linkRe.ReplaceAllStringFunc(t, func(m string) string {
		if sm := linkRe.FindStringSubmatch(m); !safeURL(sm[2]) {
			return sm[1]
		}
		return m
	})
	t = strings.ReplaceAll(t, "![", "!"+zwsp+"[")
	var b strings.Builder
	for i := 0; i < len(t); i++ {
		if t[i] != '<' {
			b.WriteByte(t[i])
			continue
		}
		if tag := allowedTagRe.FindString(t[i:]); tag != "" {
			b.WriteString(tag)
			i += len(tag) - 1
			continue
		}
		b.WriteString("&lt;")
	}
	return inert(b.String())
}

// cutTo is s in at most n characters, the last one an ellipsis when it was cut.
func cutTo(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// PullRequestDraft is the newest pull request text the step's succeeded implementers proposed, nil when none did. A
// fix round (a review's or a CI round's, which starts a new attempt window) that proposes none keeps an earlier one's:
// the reused pull request's text is never set back to the fallback.
func (s *Step) PullRequestDraft() *PullRequestDraft {
	for i := len(s.Attempts) - 1; i >= 0; i-- {
		if a := s.Attempts[i]; a.Role == StepRoleImplementer && a.State == AttemptSucceeded {
			if d := ParseHandoff(a.Report.Result).PullRequest; d != nil {
				return d
			}
		}
	}
	return nil
}

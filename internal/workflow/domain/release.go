package domain

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
)

// ReleaseEntry is a task whose merge the release pull request carries (KIN-292).
type ReleaseEntry struct {
	PullRequest int
	Issue       string // the tracker's key, "" for a task without one
	Title       string
	// Checked and Merged are set when it was merged on GitHub at another commit than the one the platform checked (KIN-611).
	Checked, Merged string
}

// maxReleaseEntries bounds the tasks listed in the description.
const maxReleaseEntries = 100

// ReleaseText is the title and the description of the pull request of head into base: the tasks it carries, newest
// first, and the number of commits; partial says that not all of them were searched for tasks. Task titles are other people's text: each goes into a code span,
// where GitHub resolves no mention, closing keyword, link or markup.
func ReleaseText(head, base string, entries []ReleaseEntry, commits int, partial bool) (title, body string) {
	title = fmt.Sprintf("Release: %s → %s", head, base)
	var b strings.Builder
	fmt.Fprintf(&b, "Everything in `%s` that is not in `%s` yet. This pull request is kept up to date automatically "+
		"and is never merged automatically: review and merge it yourself.\n\n", head, base)
	if len(entries) > 0 {
		b.WriteString("### Tasks\n\n")
		for i, e := range entries {
			if i == maxReleaseEntries {
				fmt.Fprintf(&b, "- and %d more\n", len(entries)-i)
				break
			}
			fmt.Fprintf(&b, "- #%d", e.PullRequest)
			if e.Issue != "" {
				fmt.Fprintf(&b, " %s", codeSpan(e.Issue))
			}
			fmt.Fprintf(&b, " %s\n", codeSpan(e.Title))
			if e.Merged != "" {
				fmt.Fprintf(&b, "  - Merged on GitHub at %s. Kindevai checked %s; commits after it were not checked by Kindevai.\n",
					codeSpan(e.Merged), codeSpan(e.Checked))
			}
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "Commits: %d. Some may belong to no listed task; see the Commits tab.\n", commits)
	if partial {
		b.WriteString("There are too many commits to list every task.\n")
	}
	return title, b.String()
}

// codeSpan is untrusted text as one line of inline code.
func codeSpan(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '`':
			return '\''
		case unicode.IsControl(r) || r == ' ' || r == ' ':
			return ' '
		}
		return r
	}, plaintext.Clean(s))
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > MaxTitleLen {
		s = string(r[:MaxTitleLen]) + "…"
	}
	if s == "" {
		s = "…"
	}
	return "`" + s + "`"
}

package domain

import "strings"

// The platform's section in the body of a pull request (KIN-326), between two marks GitHub does not show. The marks
// are neutral (KIN-438); the ones written before are still read, and replaced on the next write.
const (
	sectionStart       = "<!-- pr-links -->"
	sectionEnd         = "<!-- /pr-links -->"
	legacySectionStart = "<!-- kindevai:task -->"
	legacySectionEnd   = "<!-- /kindevai:task -->"
)

// section finds the last whole section of body (either marks): body[start:end] is it.
func section(body string) (start, end int, ok bool) {
	best := -1
	for _, m := range [][2]string{{sectionStart, sectionEnd}, {legacySectionStart, legacySectionEnd}} {
		// The last whole section: a start mark that lost its end stays text, with everything written after it.
		e := strings.LastIndex(body, m[1])
		if e < 0 {
			continue
		}
		if s := strings.LastIndex(body[:e], m[0]); s >= 0 && s > best {
			best, start, end = s, s, e+len(m[1])
		}
	}
	return start, end, best >= 0
}

// WithSection is body with the platform's section set to text: replaced where it stands, else added at the end. What people
// wrote around it stays. A body whose marks were damaged gets a new section at the end instead of losing anything.
func WithSection(body, text string) string {
	sec := sectionStart + "\n" + strings.TrimSpace(text) + "\n" + sectionEnd
	if start, end, ok := section(body); ok {
		return body[:start] + sec + body[end:]
	}
	if body = strings.TrimRight(body, " \r\n"); body == "" {
		return sec + "\n"
	}
	return body + "\n\n" + sec + "\n"
}

// withoutSection is body without its section, and the section ("" when there is none).
func withoutSection(body string) (rest, sec string) {
	start, end, ok := section(body)
	if !ok {
		return body, ""
	}
	return body[:start] + body[end:], body[start:end]
}

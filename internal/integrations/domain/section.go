package domain

import "strings"

// The platform's section in the body of a pull request (KIN-326), between two marks GitHub does not show.
const (
	sectionStart = "<!-- kindevai:task -->"
	sectionEnd   = "<!-- /kindevai:task -->"
)

// WithSection is body with the platform's section set to text: replaced where it stands, else added at the end. What people
// wrote around it stays. A body whose marks were damaged gets a new section at the end instead of losing anything.
func WithSection(body, text string) string {
	section := sectionStart + "\n" + strings.TrimSpace(text) + "\n" + sectionEnd
	// The last whole section: a start mark that lost its end stays text, with everything written after it.
	if end := strings.LastIndex(body, sectionEnd); end >= 0 {
		if start := strings.LastIndex(body[:end], sectionStart); start >= 0 {
			return body[:start] + section + body[end+len(sectionEnd):]
		}
	}
	if body = strings.TrimRight(body, " \r\n"); body == "" {
		return section + "\n"
	}
	return body + "\n\n" + section + "\n"
}

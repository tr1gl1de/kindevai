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
	if i := strings.Index(body, sectionStart); i >= 0 {
		if j := strings.Index(body[i:], sectionEnd); j >= 0 {
			return body[:i] + section + body[i+j+len(sectionEnd):]
		}
	}
	if body = strings.TrimRight(body, " \r\n"); body == "" {
		return section + "\n"
	}
	return body + "\n\n" + section + "\n"
}

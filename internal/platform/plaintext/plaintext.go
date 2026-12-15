// Package plaintext makes untrusted model text safe to show as plain words where a client would turn parts of it
// into links (Telegram autolinks bare domains, mentions and mailto:). It is infrastructure: no business rules.
package plaintext

import "regexp"

// Removed stands where a link was.
const Removed = "[…]"

var linkish = regexp.MustCompile(`(?i)` +
	`\b[a-z][a-z0-9+.-]*://\S+` + // scheme://…
	`|\b(?:mailto|tel|tg|sms):\S+` + // mailto:, tel:, tg:, sms:
	`|\bwww\.\S+` +
	`|\b[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*\.[a-z]{2,}\b(?:/\S*)?` + // host.tld[/path]
	`|(?:^|\s)@[a-z0-9_]{3,}`) // @mention

// Defang replaces everything a chat client could make clickable with Removed.
func Defang(s string) string {
	return linkish.ReplaceAllStringFunc(s, func(m string) string {
		if len(m) > 0 && (m[0] == ' ' || m[0] == '\n' || m[0] == '\t') { // keep the space before a mention
			return m[:1] + Removed
		}
		return Removed
	})
}

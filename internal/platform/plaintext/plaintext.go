// Package plaintext makes untrusted text safe to show as plain words: Clean drops what a person cannot see, Defang
// what a client would turn into links (Telegram autolinks bare domains, mentions and mailto:). It is infrastructure:
// no business rules.
package plaintext

import (
	"regexp"
	"unicode/utf8"
)

// Removed stands where a link was.
const Removed = "[…]"

// host is a domain name with a Unicode or punycode label and top-level domain (пример.рф, xn--e1afmkfd.xn--p1ai).
const host = `[\p{L}\p{N}](?:[\p{L}\p{N}-]*[\p{L}\p{N}])?(?:\.[\p{L}\p{N}](?:[\p{L}\p{N}-]*[\p{L}\p{N}])?)*` +
	`\.(?:xn--[a-z0-9-]+|\p{L}{2,})`

var linkish = regexp.MustCompile(`(?i)` +
	`\b[a-z][a-z0-9+.-]*://\S+` + // scheme://…
	`|\b(?:mailto|tel|tg|sms):\S+` + // mailto:, tel:, tg:, sms:
	`|\bwww\.\S+` +
	`|` + host + `(?:/\S*)?` + // host.tld[/path], also of Unicode names (no \b: it is ASCII-only)
	`|(?:^|[^\p{L}\p{N}_])@[a-z0-9_]{3,}`) // @mention after anything but a word character

// mention is a whole match that is an @mention with the character before it.
var mention = regexp.MustCompile(`(?i)^[^\p{L}\p{N}_]?@[a-z0-9_]{3,}$`)

// Defang replaces everything a chat client could make clickable with Removed.
func Defang(s string) string {
	return linkish.ReplaceAllStringFunc(s, func(m string) string {
		if r, n := utf8.DecodeRuneInString(m); r != '@' && mention.MatchString(m) {
			return m[:n] + Removed // keep the character before a mention
		}
		return Removed
	})
}

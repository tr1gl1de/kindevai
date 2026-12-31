package redact

import "regexp"

var (
	// botPathRe matches the token of a Bot API URL path: /bot<id>:<secret>/method and /file/bot<id>:<secret>/path.
	botPathRe = regexp.MustCompile(`(/bot)[0-9]+:[A-Za-z0-9_-]+`)
	// botBareRe matches a bot token standing inside other text.
	botBareRe = regexp.MustCompile(`\b[0-9]{6,12}:[A-Za-z0-9_-]{30,}`)
)

// BotToken masks Telegram bot tokens in s: the one inside a Bot API URL ("/bot<token>/getMe"), which the word-based
// Credentials does not see, and a token of the usual shape anywhere else. Use it on errors and log lines of Bot API
// calls, whose URL holds the token.
func BotToken(s string) string {
	s = botPathRe.ReplaceAllString(s, "${1}"+Placeholder)
	return botBareRe.ReplaceAllString(s, Placeholder)
}

package redact

import (
	"strings"
	"testing"
)

func TestBotToken(t *testing.T) {
	t.Parallel()
	const token = "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw_"
	cases := []struct{ name, in, want string }{
		{"request URL", `Get "https://api.telegram.org/bot` + token + `/getMe": EOF`,
			`Get "https://api.telegram.org/bot` + Placeholder + `/getMe": EOF`},
		{"file URL", "https://api.telegram.org/file/bot" + token + "/documents/a.txt",
			"https://api.telegram.org/file/bot" + Placeholder + "/documents/a.txt"},
		{"short test token", "http://127.0.0.1:4000/bot42:secret/getUpdates?timeout=20",
			"http://127.0.0.1:4000/bot" + Placeholder + "/getUpdates?timeout=20"},
		{"bare token", "token " + token + " was rejected", "token " + Placeholder + " was rejected"},
		{"twice", "/bot1:a/x /bot2:b/y", "/bot" + Placeholder + "/x /bot" + Placeholder + "/y"},
		{"not a token", "dial tcp 127.0.0.1:1080: connect: connection refused; robot 7: idle",
			"dial tcp 127.0.0.1:1080: connect: connection refused; robot 7: idle"},
		{"a word ending in bot", "the chatbot12:30 meeting", "the chatbot12:30 meeting"},
		{"empty", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			got := BotToken(c.in)
			if got != c.want {
				t.Fatalf("BotToken(%q) = %q, want %q", c.in, got, c.want)
			}
			if strings.Contains(c.in, token) && strings.Contains(got, token) {
				t.Fatal("the token survived")
			}
		})
	}
}

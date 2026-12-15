package plaintext

import "testing"

func TestDefangRemovesWhatAChatWouldLink(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"see https://evil.example/a?b=c now":  "see […] now",
		"open evil.example/login please":      "open […] please",
		"mail mailto:a@b.c or tel:+123":       "mail […] or […]",
		"ask @someone_bot here":               "ask […] here",
		"go to www.site.org":                  "go to […]",
		"на t.me/bot ссылка":                  "на […] ссылка",
		"Version 1.5 is done, e.g. the list.": "Version 1.5 is done, e.g. the list.",
		"Вход теперь проверяет почту.":        "Вход теперь проверяет почту.",
	} {
		if got := Defang(in); got != want {
			t.Errorf("Defang(%q) = %q, want %q", in, got, want)
		}
	}
}

package domain

import (
	"strings"
	"testing"
)

// KIN-618: a reported path with what a person cannot see is shown quoted, never as the path it reads like.
func TestDisplayPathQuotesHiddenCharacters(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{"internal/au\u200dth": `\u200d`, "a\ufe0f": `\ufe0f`, "a\u2028b": `\u2028`,
		"a\U000E0070": `\U000e0070`} {
		if got := DisplayPath(in); !strings.Contains(got, want) {
			t.Errorf("DisplayPath(%+q) = %+q", in, got)
		}
	}
	if got := DisplayPath("./вход/a.go"); got != "вход/a.go" {
		t.Errorf("%q", got)
	}
}

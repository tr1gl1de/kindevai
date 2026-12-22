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

// KIN-620: a changed file that reads like another one is never inside the scope and always rates highest.
func TestCheckChangesRatesADisguisedPathHighest(t *testing.T) {
	t.Parallel()
	for _, f := range []string{"internal/au\u200dth/x.go", "internal/auth\ufe0f/x.go", "internal/au\u2009th/x.go"} {
		v := CheckChanges([]string{"internal"}, RiskL2, DefaultPolicy(), "api", []string{f, "internal/a.go"})
		if len(v.Outside) != 1 || v.Outside[0] != DisplayPath(f) || !strings.HasPrefix(v.Outside[0], `"`) {
			t.Errorf("%+q outside %q", f, v.Outside)
		}
		if len(v.Sensitive) != 1 || v.Sensitive[0].Risk != RiskL3 || v.Sensitive[0].Pattern != HiddenPathPattern ||
			v.Sensitive[0].Path != DisplayPath(f) {
			t.Errorf("%+q sensitive %+v", f, v.Sensitive)
		}
	}
}

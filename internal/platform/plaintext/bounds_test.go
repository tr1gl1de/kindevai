package plaintext

import (
	"strings"
	"testing"
)

// KIN-620: a run of combining marks cannot grow, so it cannot carry much hidden data.
func TestCleanBoundsRunsOfCombiningMarks(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ in, want string }{
		"a long run":          {"a" + strings.Repeat("\u0301", 100) + "b", "a" + strings.Repeat("\u0301", 8) + "b"},
		"split by joins":      {"क" + strings.Repeat("\u094d\u200d", 100), "क" + strings.Repeat("\u094d\u200d", 7) + "\u094d"},
		"split by invisibles": {"a" + strings.Repeat("\u0301\u200b", 20), "a" + strings.Repeat("\u0301", 8)},
	} {
		got := Clean(c.in)
		if got != c.want || Clean(got) != got {
			t.Errorf("%s: %+q, want %+q", name, got, c.want)
		}
	}
	// What people write stays: decomposed Vietnamese, pointed Hebrew, a Tibetan stack.
	for _, text := range []string{"Tie\u0302\u0301ng Vie\u0323\u0302t", "בְּרֵאשִׁ֖ית", "རྒྱྲུ"} {
		if got := Clean(text); got != text {
			t.Errorf("%+q != %+q", got, text)
		}
	}
}

// Typographic spaces read as a space and become one; the spaces of real typing stay.
func TestCleanPlainsTypographicSpaces(t *testing.T) {
	t.Parallel()
	in := "a\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u205fb"
	if got := Clean(in); got != "a"+strings.Repeat(" ", 13)+"b" {
		t.Errorf("%+q", got)
	}
	if kept := "5\u00a0% 1\u202f000 中\u3000文"; Clean(kept) != kept {
		t.Errorf("%+q", Clean(kept))
	}
	if Hidden("a\u2009b") || !Hidden("a\u200bb") || !Hidden("a"+strings.Repeat("\u0301", 9)) {
		t.Error("Hidden reports what a person cannot see, not a space they can")
	}
}

// A digit or a symbol can change only by the emoji selectors, an ASCII one only as a keycap.
func TestCleanDropsSelectorsThatChangeNothingAfterSymbols(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"1\ufe00 2\ufe0f 3\ufe0e .\ufe0f )\ufe01":     "1 2 3 . )",
		"\U0001F600\ufe01 \u2764\ufe05 \u0663\ufe0f ": "\U0001F600 \u2764 \u0663 ",
		"1\ufe0f\u200b\u20e3":                         "1\u20e3",
		"1\ufe0f\u20e3 \u00a9\ufe0f \u203c\ufe0f":     "1\ufe0f\u20e3 \u00a9\ufe0f \u203c\ufe0f",
	} {
		got := Clean(in)
		if got != want || Clean(got) != got {
			t.Errorf("Clean(%+q) = %+q, want %+q", in, got, want)
		}
	}
}

func TestShownPathQuotesWhatCanReadAsAnother(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"au\u200dth/a.go", "auth\ufe0f/a.go", "a\u2009b", "a" + strings.Repeat("\u0301", 9), "a\nb", "a\xffb", "a\u202eb"} {
		got := ShownPath(p)
		if !HiddenInPath(p) && !strings.Contains(p, "\xff") {
			t.Errorf("%+q passes", p)
		}
		if !strings.HasPrefix(got, `"`) || strings.ContainsFunc(got, func(r rune) bool { return r > 126 || r < 32 }) {
			t.Errorf("ShownPath(%+q) = %+q", p, got)
		}
	}
	if got := ShownPath("internal/auth/вход 1.go"); got != "internal/auth/вход 1.go" {
		t.Errorf("%q", got)
	}
}

// The Arabic and Syriac signs that stand before a number are format characters people see: they stay, one at a time.
func TestCleanKeepsPrependedConcatenationMarks(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"\u0600\u0661\u0662", "\u06dd\u0665", "\u070f\u0710", "\U000110BD\u0967"} {
		if got := Clean(text); got != text {
			t.Errorf("%+q != %+q", got, text)
		}
	}
	for in, want := range map[string]string{
		"a" + strings.Repeat("\u0600\u0601", 50) + "b":              "a\u0600b",
		"a" + strings.Repeat("\u06dd\u200b", 50) + "b":              "a\u06ddb",
		"\u0600\u0661 \u0600\u0662":                                 "\u0600\u0661 \u0600\u0662",
		"a\u2800\u2800b":                                            "a  b", // the blank Braille pattern reads as a space and is one
		"flag \U0001F3F4\U000E0067\U000E0062\U000E007F, \U000E0100": "flag \U0001F3F4, ",
	} {
		if got := Clean(in); got != want || Clean(got) != got {
			t.Errorf("Clean(%+q) = %+q, want %+q", in, got, want)
		}
	}
}

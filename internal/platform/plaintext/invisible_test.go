package plaintext

import (
	"strings"
	"testing"
)

func TestCleanDropsEveryClassOfInvisibleCharacter(t *testing.T) {
	t.Parallel()
	for name, hidden := range map[string]string{
		"tags": "\U000E0001\U000E0070\U000E007F", "soft hyphen": "\u00ad", "interlinear": "\ufff9\ufffa\ufffb",
		"invisible math": "\u2061\u2062\u2063\u2064", "deprecated format": "\u206a\u206f", "bidi": "\u202e\u2066\u061c\u200e\u200f",
		"zero width": "\u200b\u2060\ufeff", "musical format": "\U0001D173", "selectors supplement": "\U000E0100\U000E01EF",
		"mongolian separator": "\u180e", "hangul fillers": "\u115f\u1160\u3164\uffa0", "braille blank": "\u2800",
		"grapheme joiner": "\u034f", "khmer inherent vowels": "\u17b4\u17b5",
		"unassigned default ignorable": "\u2065\ufff0\ufff8\U000E0000\U000E0FFF",
		"selectors after a letter":     "\ufe00\ufe0f\ufe0e\u180b",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := Clean("Fix" + hidden + " login"); got != "Fix login" {
				t.Errorf("%q", got)
			}
			if got := Clean("Вход" + hidden); got != "Вход" {
				t.Errorf("after Russian: %q", got)
			}
		})
	}
}

func TestCleanKeepsWhatPeopleWrite(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{
		"russian and breaks": "Починить вход: ёж, «кавычки» — 5 %\r\n\tстрока\u2028ещё\u00a0раз",
		"joined emoji":       "\U0001F468\u200d\U0001F4BB \U0001F3F3\ufe0f\u200d\U0001F308 \u2764\ufe0f\u200d\U0001F525",
		"family":             "\U0001F468\u200d\U0001F469\u200d\U0001F467\u200d\U0001F466",
		"toned couple":       "\U0001F469\U0001F3FD\u200d\u2764\ufe0f\u200d\U0001F48B\u200d\U0001F468\U0001F3FF",
		"toned and symbols":  "\U0001F44D\U0001F3FD \u2764\ufe0f \u2139\ufe0f \u00a9\ufe0f \u203c\ufe0f \u2194\ufe0f \u25b6\ufe0e",
		"keycaps":            "1\ufe0f\u20e3 #\ufe0f\u20e3 *\ufe0f\u20e3",
		"persian":            "می\u200cشود خانه\u200cها",
		"hindi":              "क्\u200dष क्\u200cष",
		"sinhala":            "ශ්\u200dරී",
		"bengali":            "র\u200d্যাব",
		"malayalam":          "അവന്\u200dറെ",
		"cjk variation":      "葛\ufe00",
		"mongolian":          "ᠠ\u180b",
		"invalid bytes":      "a\xff\xfeb",
	} {
		if got := Clean(text); got != text {
			t.Errorf("%s: %q != %q", name, got, text)
		}
	}
}

// A variation selector cannot be stacked to carry hidden data.
func TestCleanLeavesNoRunsOfSelectors(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"\U0001F600" + strings.Repeat("\ufe0f", 40): "\U0001F600\ufe0f",
		"\ufe0f start":                     " start",
		"a \ufe0f":                         "a ",
		"\u2764\ufe0f\u200b\ufe0f":         "\u2764\ufe0f",
		"a\u200d\ufe0f":                    "a",
		"\U0001F468\u200d\ufe0f\U0001F4BB": "\U0001F468\u200d\U0001F4BB",
	} {
		got := Clean(in)
		if got != want || Clean(got) != got {
			t.Errorf("Clean(%+q) = %+q, want %+q", in, got, want)
		}
	}
}

// KIN-618 review: a joiner stays only alone between two characters that can use it, so joiners carry no hidden data.
func TestCleanDropsJoinersThatJoinNothing(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ in, want string }{
		"a long run":          {"Fix" + strings.Repeat("\u200c\u200d", 500) + " login", "Fix login"},
		"between emoji":       {"\U0001F468" + strings.Repeat("\u200d", 1000) + "\U0001F4BB", "\U0001F468\U0001F4BB"},
		"split by invisibles": {"م\u200c\u200b\u200cن", "من"},
		"latin":               {"au\u200dth", "auth"},
		"cyrillic and greek":  {"вх\u200cод α\u200dβ", "вход αβ"},
		"beside spaces":       {"م \u200c \u200dن م\u200c \u200cن", "م  ن م ن"},
		"at the ends":         {"\u200dمن\u200c", "من"},
		"digits and points":   {"1\u200c2.\u200d3", "12.3"},
		"one side only":       {"م\u200ca a\u200cم", "مa aم"},
	} {
		got := Clean(c.in)
		if got != c.want || Clean(got) != got {
			t.Errorf("%s: %+q, want %+q", name, got, c.want)
		}
	}
}

// A path is compared, not read: nothing Clean drops, and no joiner, selector or line separator at all.
func TestHiddenInPath(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"au\u200dth", "au\u200cth", "a\ufe0f", "葛\ufe00", "a\u2028b", "a\u2029b", "a\u200bb", "a\u00adb", "\U000E0070"} {
		if !HiddenInPath(p) {
			t.Errorf("%+q passes", p)
		}
	}
	if HiddenInPath("internal/auth/вход 1.go") {
		t.Error("a plain path is refused")
	}
}

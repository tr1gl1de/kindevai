package domain

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Task keys as people type and dictate them: "ABC-1", "abc 1", "абц 1", "абц двадцать один".

var (
	latinKey = regexp.MustCompile(`^([a-z][a-z0-9_]{0,31})-([0-9]{1,9})$`)
	cyrKey   = regexp.MustCompile(`^([а-я]{1,32})-([0-9]{1,9})$`)
	number   = regexp.MustCompile(`^[0-9]{1,9}$`)
	chunk    = regexp.MustCompile(`[,;，；]|[^\s,;，；]+`)
)

const (
	leadPunct  = "([{«»‹›「」『』\"“”„‘’'`—–-!*"
	trailPunct = ")]}«»‹›「」『』\"“”„‘’'`—–-!*.:?…"
)

// token is a word of a line, a task key ("" for any other word) or a comma (sep), with its place in the line.
type token struct {
	word, key  string
	sep        bool
	start, end int
}

// tokens cuts a line into words, keys and commas. A key is one only when it stands by itself: inside an address, a path or
// a file name it is a part of that. refs are other names a task may be said by, as written.
func tokens(line string, prefixes map[string]bool, refs ...string) []token {
	var out []token
	at := chunk.FindAllStringIndex(line, -1)
	text := func(i int) string { return line[at[i][0]:at[i][1]] }
	for i := 0; i < len(at); i++ {
		t := token{start: at[i][0], end: at[i][1]}
		if strings.ContainsAny(text(i), ",;，；") {
			t.sep = true
			out = append(out, t)
			continue
		}
		raw := strings.TrimRight(strings.TrimLeft(text(i), leadPunct), trailPunct)
		t.word = fold(raw)
		if t.word == "" {
			continue
		}
		if m := latinKey.FindStringSubmatch(t.word); m != nil {
			t.key = strings.ToUpper(t.word)
		} else if slices.Contains(refs, raw) {
			t.key = raw
		} else if m := cyrKey.FindStringSubmatch(t.word); m != nil {
			if p := spokenPrefix(m[1], prefixes); p != "" {
				t.key = p + "-" + m[2]
			}
		} else if p := spokenPrefix(t.word, prefixes); p != "" && strings.HasSuffix(text(i), raw) {
			var rest []string
			for j := i + 1; j < len(at); j++ {
				c := strings.TrimRight(text(j), trailPunct)
				rest = append(rest, fold(c))
				if c != text(j) {
					break // the number does not go on past a full stop
				}
			}
			if n, used := spokenNumber(rest); used > 0 {
				t.key, t.end = p+"-"+n, at[i+used][1]
				i += used
			}
		}
		out = append(out, t)
	}
	return out
}

var translit = map[rune]string{'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'з': "z", 'и': "i", 'й': "y",
	'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ф': "f", 'х': "h",
	'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "sch", 'ы': "y", 'э': "e", 'ю': "yu", 'я': "ya", 'ж': "zh"}

// spokenPrefix is the key prefix of the board a word says, in Latin or as dictated in Cyrillic ("даб" for DAB); "" when
// it says none. A word of mixed alphabets says none.
func spokenPrefix(w string, prefixes map[string]bool) string {
	if p := strings.ToUpper(w); prefixes[p] {
		return p
	}
	for _, k := range []string{"k", "c"} {
		var b strings.Builder
		for _, r := range w {
			t, ok := translit[r]
			if !ok {
				return ""
			}
			if r == 'к' {
				t = k
			}
			b.WriteString(t)
		}
		if p := strings.ToUpper(b.String()); prefixes[p] {
			return p
		}
	}
	return ""
}

var (
	unitWords = map[string]int{"один": 1, "одна": 1, "два": 2, "две": 2, "три": 3, "четыре": 4, "пять": 5, "шесть": 6, "семь": 7,
		"восемь": 8, "девять": 9}
	teenWords = map[string]int{"десять": 10, "одиннадцать": 11, "двенадцать": 12, "тринадцать": 13, "четырнадцать": 14,
		"пятнадцать": 15, "шестнадцать": 16, "семнадцать": 17, "восемнадцать": 18, "девятнадцать": 19}
	tenWords = map[string]int{"двадцать": 20, "тридцать": 30, "сорок": 40, "пятьдесят": 50, "шестьдесят": 60, "семьдесят": 70,
		"восемьдесят": 80, "девяносто": 90}
	hundredWords = map[string]int{"сто": 100, "двести": 200, "триста": 300, "четыреста": 400, "пятьсот": 500, "шестьсот": 600,
		"семьсот": 700, "восемьсот": 800, "девятьсот": 900}
)

// spokenNumber is the number the words begin with, written in digits or said as one number up to 999, and how many words
// it takes. A said number that goes on ("восемь пять", "пять раз", "один из") names no task for sure: 0 words.
func spokenNumber(ws []string) (string, int) {
	if len(ws) == 0 {
		return "", 0
	}
	if number.MatchString(ws[0]) {
		return ws[0], 1
	}
	n, used := 0, 0
	take := func(m map[string]int) bool {
		if used < len(ws) && m[ws[used]] > 0 {
			n += m[ws[used]]
			used++
			return true
		}
		return false
	}
	take(hundredWords)
	if !take(teenWords) {
		take(tenWords)
		take(unitWords)
	}
	if used < len(ws) {
		w := ws[used]
		if w == "раз" || w == "из" || number.MatchString(w) || unitWords[w]+teenWords[w]+tenWords[w]+hundredWords[w] > 0 {
			return "", 0
		}
	}
	if used == 0 {
		return "", 0
	}
	return strconv.Itoa(n), used
}

func prefixesOf(keys []string) map[string]bool {
	prefixes := map[string]bool{}
	for _, k := range keys {
		if p, _, ok := strings.Cut(k, "-"); ok && issueKey.MatchString(strings.ToUpper(k)) {
			prefixes[strings.ToUpper(p)] = true
		}
	}
	return prefixes
}

func (b TrackerBoard) keys() []string {
	out := make([]string, len(b.Tasks))
	for i, t := range b.Tasks {
		out[i] = t.Key
	}
	return out
}

// keysIn are the task keys the text mentions anywhere. It finds what to read; what an action may be about is stricter
// (Gate).
func keysIn(text string, board TrackerBoard) []string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		for _, t := range tokens(line, prefixesOf(board.keys())) {
			if t.key != "" && !slices.Contains(out, t.key) {
				out = append(out, t.key)
			}
		}
	}
	return out
}

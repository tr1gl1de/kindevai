package domain

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Words, as the gate and the search of a task by its title compare them. Nothing here says what a word asks for: that is
// the model's to understand (KIN-670).

var (
	wordAt    = regexp.MustCompile(`[\p{L}\p{N}'’]+`)
	taskNoun  = regexp.MustCompile(`^(?:задач[ауи]?|тикет\p{L}*|карточк\p{L}*|баг[ау]?|task|ticket|issue|card|bug)$`)
	stopWords = wordSet(`задача задачу задачи задаче тикет тикета карточку task ticket issue the and for про для это эту
		пожалуйста please мне надо нужно сразу потом затем her into with can you что чтобы как так его она ну давай давайте`)
	// thisOne before "task" says it is one there is.
	thisOne = wordSet(`эта эту этой этот эти та ту той that this these those`)
	// joining words after "task" start another thought: "close the task and check the tests" names no task by its title.
	joining  = wordSet(`и а но или да and or but then also`)
	negators = wordSet(`not no never cannot cant dont wont не ни нет нельзя никогда незачем нечего
		перестань перестаньте без`)
	// about joins "task" to what it is called: "the task about the export".
	about = wordSet(`про по о об обо about`)
	// polite words may be left out of a text.
	polite = wordSet(`пожалуйста плиз спасибо please thanks`)
)

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

func fold(s string) string { return strings.ReplaceAll(strings.ToLower(s), "ё", "е") }

func words(s string) []string { return wordAt.FindAllString(fold(s), -1) }

// same reports two words as forms of one: equal, or sharing all but the ending.
func same(a, b string) bool {
	if a == b {
		return true
	}
	x, y := []rune(a), []rune(b)
	n := 0
	for n < len(x) && n < len(y) && x[n] == y[n] {
		n++
	}
	return n >= max(4, min(len(x), len(y))-2)
}

func has(list []string, w string) bool {
	return slices.ContainsFunc(list, func(x string) bool { return same(x, w) })
}

func telling(w string) bool { return len([]rune(w)) >= 3 && !stopWords[w] }

func significant(ws []string) []string {
	var out []string
	for _, w := range ws {
		if telling(w) && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

func negates(w string) bool {
	return negators[w] || strings.HasSuffix(w, "n't") || strings.HasSuffix(w, "n’t")
}

// formOf is same for a text that will be written: nothing of any length may ride on the end of a word that was said, and a
// number is only itself.
func formOf(a, b string) bool {
	return a == b || !strings.ContainsFunc(a+b, unicode.IsDigit) && same(a, b) && max(len([]rune(a)), len([]rune(b)))-min(len([]rune(a)), len([]rune(b))) <= 3
}

// tail is what the author says after naming a task, to the end of the line, and where its words are.
type tail struct {
	said string
	at   [][]int
}

func tailOf(said string) tail { return tail{said: said, at: wordAt.FindAllStringIndex(said, -1)} }

func (t tail) word(i int) string { return fold(t.said[t.at[i][0]:t.at[i][1]]) }

// between is what stands before word i, after the one before it.
func (t tail) between(i int) string {
	from := 0
	if i > 0 {
		from = t.at[i-1][1]
	}
	return t.said[from:t.at[i][0]]
}

// clauseMark ends a clause.
const clauseMark = ",;:.!?，；：。！？"

// takenBack: the last clause is nothing but a "not" ("…, no, do not").
func (t tail) takenBack() bool {
	for i := len(t.at) - 1; i > 0 && i >= len(t.at)-2; i-- {
		if strings.ContainsAny(t.between(i), clauseMark) {
			return negates(t.word(i))
		}
	}
	return false
}

// match reports that the text is what the author said from word i on, and returns it in their spelling, up to the end.
// Only politeness may be left out there, and with brief also "and" with a word or two ("and start it"), as part. The forms
// of words may differ, as it is the author's that are written.
func (t tail) match(text string, i int, brief bool) (own string, part, ok bool) {
	want := words(text)
	if len(want) == 0 || i+len(want) > len(t.at) || t.takenBack() {
		return "", false, false
	}
	for n, w := range want {
		if !formOf(t.word(i+n), w) {
			return "", false, false
		}
	}
	end := i + len(want)
	if end == len(t.at) {
		own = t.said[t.at[i][0]:]
	} else {
		own = t.said[t.at[i][0]:t.at[end-1][1]]
		for end < len(t.at) && polite[t.word(end)] {
			end++
		}
		if left := len(t.at) - end; left > 0 {
			part = true
			if !brief || left > 3 || t.word(end) != "и" && t.word(end) != "and" {
				return "", false, false
			}
			for ; end < len(t.at); end++ {
				if negates(t.word(end)) {
					return "", false, false
				}
			}
		}
	}
	own = strings.TrimRight(own, " \t.!…,;")
	if strings.EqualFold(own, text) {
		own = text // only capitals differ
	}
	return own, part, true
}

// whole matches a text with all that is said after naming the task, or with all that follows the first "that" there.
func (t tail) whole(text string) (string, bool) {
	if own, _, ok := t.match(text, 0, false); ok {
		return own, true
	}
	for i := range t.at {
		w := t.word(i)
		if w == "что" || w == "that" {
			own, _, ok := t.match(text, i+1, false)
			return own, ok
		}
		if negates(w) {
			return "", false
		}
	}
	return "", false
}

// title matches the title of a new task: it stands right after "task", with only small words before it.
func (t tail) title(text string) (own string, part, ok bool) {
	for i := range t.at {
		if strings.ContainsAny(t.between(i), ",;.!?，；。！？") {
			return "", false, false
		}
		if own, part, ok := t.match(text, i, true); ok {
			return own, part, true
		}
		if telling(t.word(i)) || negates(t.word(i)) {
			return "", false, false
		}
	}
	return "", false, false
}

// BodyFence quotes the owner's own message as the body of a task created on its own. The fence is longer than any
// backtick run inside, so the message cannot close it early.
func BodyFence(owner string) string {
	run, longest := 0, 0
	for _, r := range owner {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fence + "owner\n" + strings.TrimSpace(owner) + "\n" + fence
}

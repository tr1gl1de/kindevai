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
	negators = wordSet(`not no never cannot cant dont wont не ни нет нельзя никогда`)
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

// quoteOf finds text in what the author said as one unbroken run of their words, with no "not" of the same clause left out
// before or after it. It returns the author's own spelling of that part, and where it begins.
func quoteOf(said, text string) (own string, start int, ok bool) {
	want := words(text)
	at := wordAt.FindAllStringIndex(said, -1)
	if len(want) == 0 {
		return "", 0, false
	}
	word := func(i int) string { return fold(said[at[i][0]:at[i][1]]) }
	// apart: a mark ends the clause between word i and the next one.
	apart := func(i int) bool { return strings.ContainsAny(said[at[i][1]:at[i+1][0]], ",;:.!?，；：。！？\n") }
	for i := 0; i+len(want) <= len(at); i++ {
		last := i + len(want) - 1
		fits := true
		for n, w := range want {
			fits = fits && formOf(word(i+n), w)
		}
		for j := i - 1; fits && j >= 0 && !apart(j); j-- {
			fits = !negates(word(j))
		}
		for j := last + 1; fits && j < len(at) && !apart(j-1); j++ {
			fits = !negates(word(j))
		}
		if fits {
			return said[at[i][0]:at[last][1]], at[i][0], true
		}
	}
	return "", 0, false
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

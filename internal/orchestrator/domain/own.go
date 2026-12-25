package domain

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Whose words they are (KIN-670). A message may carry other people's text: a pasted log, a quote, somebody's words retold.
// Only the author's own words name what an action may touch without a tap, and they are told apart by where they stand,
// never by what they ask for: the first line of a message, outside code and quotes, up to a colon or to the words that
// introduce somebody else's, and not in a question.

// MessageBreak separates the messages one run answers, so that each has its own first line.
const MessageBreak = "\u2063"

// maxOwnLine is how long (in characters) a line can be and still be somebody's request rather than a paste.
const maxOwnLine = 600

var (
	// citing are the words after which a line goes on with what somebody else said or a program wrote. These are no
	// commands: the list tells where the text comes from, and a missing one is no reason to ask the author anything.
	citing = wordSet(`пишет пишут написал написала написали написано пришло прислал прислала прислали говорит говорят сказал
		сказала сказали просит просил просила просят спрашивает спросил спросила предлагает советует says said wrote writes written
		asks asked told tells reads suggests according forwarded словам мнению цитирую`)
	// logged name a program's output; the key right after one says whose output it is ("лог DAB-85").
	logged = wordSet(`лог лога логе логи логов log logs output readme failed`)
	// asking open a question that dictation leaves without its mark.
	asking = wordSet(`что че чо почему зачем как кто кого кому какой какая какое какие сколько где куда когда чем
		what why how who which where when`)
	sentenceStop = regexp.MustCompile(`[.!?？！。…]+(?:\s+|$)`)
)

// ownLines drops what is no line of the author's: fenced and indented code, and quoted lines (">").
func ownLines(text string) []string {
	var out []string
	fenced := false
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced || t == "" || strings.HasPrefix(t, ">") || strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t") {
			continue
		}
		out = append(out, line)
	}
	return out
}

// firstLine is the first line of the author's own of a message; alone, when the message has nothing else.
type firstLine struct {
	text  string
	alone bool
}

// firstLines are the first line of the author's own of each message.
func firstLines(owner string) []firstLine {
	var out []firstLine
	for _, msg := range strings.Split(owner, MessageBreak) {
		if lines := ownLines(msg); len(lines) > 0 {
			out = append(out, firstLine{lines[0], strings.TrimSpace(msg) == strings.TrimSpace(lines[0])})
		}
	}
	return out
}

var quotePairs = map[rune]rune{'«': '»', '„': '“', '“': '”', '"': '"', '`': '`',
	'»': '«', '‹': '›', '「': '」', '『': '』', '‘': '’', '\'': '\''}

// quotes are the quoted parts of a line (quotes and inline code), marks included; an open one goes on to the end.
func quotes(line string) [][2]int {
	line = strings.NewReplacer("<<", "«", ">>", "»").Replace(line) // as many bytes
	var out [][2]int
	letter := func(at int, before bool) bool {
		r, _ := utf8.DecodeRuneInString(line[at:])
		if before {
			r, _ = utf8.DecodeLastRuneInString(line[:at])
		}
		return unicode.IsLetter(r)
	}
	for i := 0; i < len(line); {
		open, n := utf8.DecodeRuneInString(line[i:])
		closing, ok := quotePairs[open]
		apostrophe := open == '\'' || open == '‘'
		if !ok || apostrophe && letter(i, true) { // an apostrophe inside a word opens nothing
			i += n
			continue
		}
		end := len(line)
		for j, r := range line[i+n:] {
			at := i + n + j
			if (r == closing || open == '„' && r == '”') && (!apostrophe || !letter(at+utf8.RuneLen(r), false)) {
				end = at + utf8.RuneLen(r)
				break
			}
		}
		out = append(out, [2]int{i, end})
		i = end
	}
	return out
}

// sentence is what of one sentence of the author's own words may name a target.
type sentence struct {
	line  string
	alone bool    // the message has nothing but this line
	all   []token // of the whole line, own or not
	toks  []token
}

// reader finds the author's own words. names tells a quoted part that is only the name of a task.
type reader struct {
	prefixes map[string]bool
	refs     []string
	names    func(quoted string) bool
}

func (r reader) sentences(owner string) []sentence {
	var out []sentence
	for _, first := range firstLines(owner) {
		line := first.text
		if utf8.RuneCountInString(line) > maxOwnLine {
			continue
		}
		toks := tokens(line, r.prefixes, r.refs...)
		own := r.own(line, toks)
		from := 0
		for _, stop := range append(sentenceStop.FindAllStringIndex(line, -1), []int{len(line), len(line)}) {
			if !strings.ContainsAny(line[stop[0]:stop[1]], "?？") {
				s := sentence{line: line, alone: first.alone, all: toks}
				for i, t := range toks {
					if own[i] && t.start >= from && t.start < stop[1] {
						s.toks = append(s.toks, t)
					}
				}
				if len(s.toks) > 0 {
					out = append(out, s)
				}
			}
			from = stop[1]
		}
	}
	return out
}

// own marks the tokens of a line that are the author's own words.
func (r reader) own(line string, toks []token) []bool {
	quoted := quotes(line)
	inside := func(at int) bool {
		return slices.ContainsFunc(quoted, func(q [2]int) bool { return at >= q[0] && at < q[1] })
	}
	name := func(at int) bool { // the quoted part is only a task's name
		return slices.ContainsFunc(quoted, func(q [2]int) bool {
			return at >= q[0] && at < q[1] && r.names(unquote(line[q[0]:q[1]]))
		})
	}
	colon := r.colon(line, toks, inside)
	out := make([]bool, len(toks))
	clause, question, cited := true, false, false
	for i, t := range toks {
		if t.start >= colon {
			break
		}
		if i > 0 && sentenceStop.MatchString(line[toks[i-1].start:t.start]) {
			clause = true
		}
		if t.sep {
			clause, out[i] = true, !cited
			continue
		}
		if clause && t.word != "а" && t.word != "и" && t.word != "and" {
			opener, _, _ := strings.Cut(strings.ReplaceAll(t.word, "’", "'"), "'")
			clause, question = false, asking[opener]
		}
		isQuoted := inside(t.start)
		out[i] = !cited && !question && (!isQuoted || name(t.start))
		if isQuoted {
			continue
		}
		if logged[t.word] && !cited && !question && i+1 < len(toks) && toks[i+1].key != "" && toks[i+1].start < colon {
			out[i+1] = true
			return out
		}
		cited = cited || citing[t.word] || logged[t.word]
	}
	return out
}

// colon is where a line stops being the author's own because of a colon: what follows it is cited, unless it is nothing
// but a list of tasks. A colon with nothing before it, in a time or in an address introduces nothing.
func (r reader) colon(line string, toks []token, quoted func(int) bool) int {
	for i, c := range line {
		if c != ':' && c != '：' || quoted(i) {
			continue
		}
		rest := line[i+utf8.RuneLen(c):]
		next, _ := utf8.DecodeRuneInString(rest)
		if unicode.IsDigit(next) || strings.HasPrefix(rest, "//") || !wordAt.MatchString(line[:i]) {
			continue
		}
		if slices.ContainsFunc(toks, func(t token) bool {
			return t.end > i+utf8.RuneLen(c) && t.key == "" && !t.sep && t.word != "и" && t.word != "and"
		}) {
			return i
		}
	}
	return len(line)
}

// quotes reports that the author's own words have the title in quotes.
func (s sentence) quotes(title string) bool {
	return slices.ContainsFunc(quotes(s.line), func(q [2]int) bool {
		return fold(unquote(s.line[q[0]:q[1]])) == fold(title) &&
			slices.ContainsFunc(s.toks, func(t token) bool { return t.start >= q[0] && t.start < q[1] })
	})
}

func unquote(s string) string { return strings.Trim(s, "«»\"“”„‘’'`‹›「」『』<> ") }

// after is what the author says about a task once they have spoken of it: the rest of the line. It is "" when that is not
// all theirs or not all about this task, as a part of it may say something else than the whole: when it has a citing word, a
// quote (inline code of one word is a name), another task's key, or a colon further on (right after the mention, one
// introduces the author's own text). So it is when the clause denies what it is about to say ("do not write in ABC-1 that …").
func (r reader) after(s sentence, start, end int, key string) string {
	if denied(s, start) {
		return ""
	}
	said := s.line[end:]
	for _, q := range quotes(s.line) {
		inside := unquote(s.line[q[0]:q[1]])
		code := s.line[q[0]] == '`' && !strings.ContainsAny(inside, " \t")
		if q[0] >= end && !code && !r.names(inside) {
			return ""
		}
	}
	for _, t := range s.all {
		if t.start >= end && (key != "" && t.key != "" && t.key != key ||
			slices.ContainsFunc(words(t.word), func(w string) bool { return citing[w] || logged[w] })) {
			return ""
		}
	}
	for i, c := range said {
		if c != ':' && c != '：' {
			continue
		}
		rest := said[i+utf8.RuneLen(c):]
		next, _ := utf8.DecodeRuneInString(rest)
		if !unicode.IsDigit(next) && !strings.HasPrefix(rest, "//") && wordAt.MatchString(said[:i]) {
			return ""
		}
	}
	return said
}

// denied reports a "not" said before the place, in its clause; clauses that say nothing ("please") are passed over.
func denied(s sentence, start int) bool {
	said := false
	for i := len(s.all) - 1; i >= 0; i-- {
		t := s.all[i]
		if t.start >= start {
			continue
		}
		if t.sep {
			if said {
				return false
			}
			continue
		}
		if sentenceStop.MatchString(s.line[t.start:start]) {
			return false
		}
		for _, w := range words(t.word) {
			if negates(w) {
				return true
			}
			said = said || telling(w)
		}
	}
	return false
}

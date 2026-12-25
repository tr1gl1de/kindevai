package domain

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// Reading what the owner asks for (KIN-650, tightened by KIN-665). The words are dictated, often without punctuation, and
// may carry other people's text: a quote, a pasted log, somebody's message retold. So a request counts only when it
// reads as a plain one: on the first line of a message, outside quotes, with its verb and its target together and no
// word between them that is not known to belong there. Anything else is left to a card: an extra tap costs less than an
// action nobody asked for.

// MessageBreak separates the messages one run answers, so that each has its own first line.
const MessageBreak = "\u2063"

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var (
	// leadWords may stand before a verb or among its targets without changing what is asked.
	leadWords = wordSet(`а и ну так тогда теперь сейчас потом затем сразу давай давайте пожалуйста плиз плз please pls plz
		можешь можете мне еще тоже кстати ок окей ok okay хорошо да привет hey hi слушай надо нужно хочу and then also now
		just but но э эм ээ эээ can could you the a an it ее его их это эту этот them me срочно быстро быстренько эй ка прямо спасибо thanks`)
	connectors = wordSet(`а и потом затем но also and then`)
	// questionWords make a sentence a question, whatever its punctuation.
	questionWords = wordSet(`что че чё почему зачем как кто кого кому какой какая какое какие сколько где куда когда ли стоит разве неужели
		what why how who which where should shall would does did whether`)
	conditionWords = wordSet(`если когда if when unless once until after пока вдруг после`)
	// speechWords retell what somebody else said or what is written somewhere: the rest of the message is theirs.
	speechWords = wordSet(`пишет пишут пишешь написал написала написали написано пришло прислал прислала прислали говорит говорят сказал
		сказала сказали просит просил просила просят спрашивает спросил спросила предлагает советует says said wrote writes written
		asks asked told tells reads suggests`)
	freshWords = wordSet(`новую новый новая новое new`)
	// Words that belong between a verb and its target, by verb.
	objectWords = map[string]map[string]bool{
		verbStart:   wordSet(`в во на по про под for to off on работу работа агента агенту выполнение задача задачу задачи тикет тикета карточку баг task ticket issue card bug`),
		verbMove:    wordSet(`в во на из с со к to into from in статус статуса колонку колонка колонки стадию стадия этап column stage status state задача задачу задачи тикет карточку баг task ticket issue card bug`),
		verbComment: wordSet(`в во к ко под по on to in at комментарий комментарии комментариях коммент комментом comment задача задачу задаче задачи тикет тикете тикету карточку карточке баг баге task ticket issue card bug`),
		verbCreate:  wordSet(`одну еще another one new новую новый новая новое трекере tracker`),
	}
)

// token is a word, a task key, or what is neither (junk); sep is a comma or a semicolon, colon a colon.
type token struct {
	word             string
	key              string
	junk, sep, colon bool
}

// request is one thing the owner asks for.
type request struct {
	verb string
	keys []string
	// text are the words of the request, target those that may name its task by a title.
	text, target []string
	noun         bool
}

var quotePairs = map[rune]rune{'«': '»', '„': '“', '“': '”', '"': '"', '`': '`', '‘': '’', '\'': '\''}

// unquoted drops every quoted part (quotes and inline code) that holds a verb: a request inside quotes is somebody's
// text, not the owner's. A quoted title or stage stays.
func unquoted(line string) string {
	rs := []rune(line)
	var b strings.Builder
	for i := 0; i < len(rs); i++ {
		closing, ok := quotePairs[rs[i]]
		// An apostrophe inside a word opens nothing.
		if ok && (rs[i] == '\'' || rs[i] == '‘') && i > 0 && unicode.IsLetter(rs[i-1]) {
			ok = false
		}
		if !ok {
			b.WriteRune(rs[i])
			continue
		}
		end := len(rs)
		for j := i + 1; j < len(rs); j++ {
			if (rs[j] == closing || rs[i] == '„' && rs[j] == '”') && (closing != '\'' && closing != '’' || j+1 >= len(rs) || !unicode.IsLetter(rs[j+1])) {
				end = j
				break
			}
		}
		inside := string(rs[i+1 : end])
		if slices.ContainsFunc(words(inside), func(w string) bool { return verbOf(w) != "" }) || takeInWork.MatchString(strings.ToLower(inside)) {
			b.WriteString(" . ")
		} else {
			b.WriteString(" " + inside + " ")
		}
		i = end
	}
	return b.String()
}

// firstLines are the line of each message that may ask for something: its first one of the owner's own.
func firstLines(owner string) []string {
	var out []string
	for _, msg := range strings.Split(owner, MessageBreak) {
		for _, line := range strings.Split(OwnLines(msg), "\n") {
			if strings.TrimSpace(line) != "" {
				out = append(out, line)
				break
			}
		}
	}
	return out
}

var sentenceStop = regexp.MustCompile(`[.!?？！。…]+(?:\s+|$)`)

// sentences are the statements of a line; the ones that end as a question are left out.
func sentences(line string) []string {
	line = PoliteComma.ReplaceAllString(unquoted(line), "$1 ")
	var out []string
	start := 0
	for _, loc := range append(sentenceStop.FindAllStringIndex(line, -1), []int{len(line), len(line)}) {
		s, end := strings.TrimSpace(line[start:loc[0]]), line[loc[0]:loc[1]]
		start = loc[1]
		if s != "" && !strings.ContainsAny(end, "?？") {
			out = append(out, s)
		}
	}
	return out
}

var (
	latinKey = regexp.MustCompile(`^([a-z][a-z0-9_]{0,31})-([0-9]{1,9})$`)
	cyrKey   = regexp.MustCompile(`^([а-я]{1,32})-([0-9]{1,9})$`)
	number   = regexp.MustCompile(`^[0-9]{1,9}$`)
)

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

const (
	leadPunct  = "([{«»\"“”„‘’'`—–-!*"
	trailPunct = ")]}«»\"“”„‘’'`—–-!*."
)

var splitMarks = regexp.MustCompile(`[,;，；]|[:：](?:\s|$)`)

// tokens cuts a sentence into words, keys and marks. A key is one only when it stands by itself: inside an address, a
// path or a file name it is junk.
func tokens(sentence string, prefixes map[string]bool) []token {
	sentence = splitMarks.ReplaceAllStringFunc(sentence, func(m string) string {
		if strings.HasPrefix(m, ":") || strings.HasPrefix(m, "：") {
			return " : "
		}
		return " , "
	})
	var out []token
	chunks := strings.Fields(strings.ReplaceAll(strings.ToLower(sentence), "ё", "е"))
	for i := 0; i < len(chunks); i++ {
		switch chunks[i] {
		case ",":
			out = append(out, token{sep: true})
			continue
		case ":":
			out = append(out, token{colon: true})
			continue
		}
		// "запусти-ка" is "запусти".
		w := strings.TrimSuffix(strings.TrimRight(strings.TrimLeft(chunks[i], leadPunct), trailPunct), "-ка")
		if w == "" {
			continue
		}
		if m := latinKey.FindStringSubmatch(w); m != nil {
			out = append(out, token{word: w, key: strings.ToUpper(m[1]) + "-" + m[2]})
			continue
		}
		if m := cyrKey.FindStringSubmatch(w); m != nil {
			if p := spokenPrefix(m[1], prefixes); p != "" {
				out = append(out, token{word: w, key: p + "-" + m[2]})
				continue
			}
		}
		if p := spokenPrefix(w, prefixes); p != "" && i+1 < len(chunks) {
			if n := strings.TrimRight(chunks[i+1], trailPunct); number.MatchString(n) {
				out = append(out, token{word: w + " " + n, key: p + "-" + n})
				i++
				continue
			}
		}
		junk := strings.ContainsFunc(w, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' && r != '’' && r != '-'
		})
		out = append(out, token{word: w, junk: junk})
	}
	return out
}

func boardPrefixes(board TrackerBoard) map[string]bool {
	prefixes := map[string]bool{}
	for _, t := range board.Tasks {
		p, _, _ := strings.Cut(t.Key, "-")
		prefixes[strings.ToUpper(p)] = true
	}
	return prefixes
}

// part is the words around one verb of a sentence ("" for a part without one).
type part struct {
	verb        string
	at          int // the verb's place in toks
	toks        []token
	colon, join bool // it follows a colon; it follows a comma or a connector, so it may be a request of its own
}

// parts cuts a sentence at its commas and before every verb but the first of a clause.
func parts(toks []token) []part {
	takeAt := -1
	for i, t := range toks {
		if t.word == "возьми" || t.word == "возьмите" || t.word == "бери" || t.word == "берите" {
			if slices.ContainsFunc(toks[i:], func(x token) bool { return x.word == "работу" }) {
				takeAt = i
			}
		}
	}
	var out []part
	cur := part{join: true}
	flush := func(next part) {
		if len(cur.toks) > 0 {
			out = append(out, cur)
		}
		cur = next
	}
	for i, t := range toks {
		if t.sep || t.colon {
			flush(part{colon: t.colon, join: true})
			continue
		}
		v := verbOf(t.word)
		if i == takeAt {
			v = verbStart
		}
		if v != "" && cur.verb != "" {
			// A negator in front of the verb goes with it.
			var carry []token
			if n := len(cur.toks); n > 0 && negators[cur.toks[n-1].word] {
				carry, cur.toks = []token{cur.toks[n-1]}, cur.toks[:n-1]
			}
			join := joined(cur.toks)
			flush(part{join: join, toks: carry})
		}
		if v != "" {
			cur.verb, cur.at = v, len(cur.toks)
		}
		cur.toks = append(cur.toks, t)
	}
	flush(part{})
	return out
}

// joined reports that what was said last joins another request on: a connector, maybe with "right away" after it.
func joined(toks []token) bool {
	for i := len(toks) - 1; i >= 0 && leadWords[toks[i].word]; i-- {
		if connectors[toks[i].word] {
			return true
		}
	}
	return false
}

type judgement int

const (
	fits         judgement = iota // the part reads as asked
	dirty                         // words that do not belong: it asks for nothing
	poisoned                      // a question or a condition: its sentence asks for nothing
	somebodyElse                  // retold words: the rest of the message asks for nothing
)

// reading judges the parts of one message.
type reading struct {
	board TrackerBoard
}

// titleWords are the words that may name a task: of the tasks the part's keys name, else of any task.
func (r reading) titleWords(toks []token) []string {
	var keys, out []string
	for _, t := range toks {
		if t.key != "" {
			keys = append(keys, t.key)
		}
	}
	for _, t := range r.board.Tasks {
		if !t.Restricted && (len(keys) == 0 || slices.Contains(keys, t.Key)) {
			out = append(out, significant(words(t.Title))...)
		}
	}
	return out
}

func flag(w string) judgement {
	switch {
	case speechWords[w]:
		return somebodyElse
	case questionWords[w] || conditionWords[w]:
		return poisoned
	}
	return dirty
}

// read takes one part as a request of verb. free is the verb whose own text follows (a comment's or a new task's); "" when
// the part ends with the request.
func (r reading) read(verb string, p part, create bool) (q request, free string, j judgement) {
	q.verb = verb
	titles := r.titleWords(p.toks)
	titleWord := func(w string) bool { return len([]rune(w)) >= 3 && !stopWords[w] && has(titles, w) }
	accept := func(t token) {
		q.text = append(q.text, t.word)
		q.target = append(q.target, t.word)
		if t.key != "" {
			q.keys = append(q.keys, t.key)
		}
		q.noun = q.noun || taskNoun.MatchString(t.word)
	}
	named := func() bool { return len(q.keys) > 0 || q.noun || slices.ContainsFunc(q.target, titleWord) }
	start := 0
	if p.verb != "" {
		for _, t := range p.toks[:p.at] {
			w := t.word
			switch {
			case t.junk:
				return q, "", dirty
			case t.key != "" || leadWords[w] || negators[w] || taskNoun.MatchString(w) || objectWords[verb][w] || titleWord(w) ||
				verb == verbMove && stageWord(w, r.board.Stages) || spokenPrefix(w, boardPrefixes(r.board)) != "":
				accept(t)
			default:
				return q, "", flag(w)
			}
		}
		accept(p.toks[p.at])
		start = p.at + 1
	}
	rest := p.toks[start:]
	if create {
		fresh := false
		for i, t := range rest {
			switch {
			case taskNoun.MatchString(t.word):
				// "открой задачу" asks to show one; a new one is said to be new. A key after the noun is a task there is.
				if (p.toks[p.at].word == "открой" || p.toks[p.at].word == "откройте" || p.toks[p.at].word == "open") && !fresh ||
					i+1 < len(rest) && rest[i+1].key != "" {
					return q, "", dirty
				}
				q.noun = true
				q.text = append(q.text, t.word)
				return q, verbCreate, fits
			case freshWords[t.word]:
				fresh = true
			case !leadWords[t.word] && !objectWords[verbCreate][t.word]:
				return q, "", flag(t.word)
			}
		}
		return q, "", dirty
	}
	for i, t := range rest {
		w := t.word
		target := len(q.keys) > 0 || slices.ContainsFunc(q.target, titleWord)
		if verb == verbComment {
			// The text of a comment starts after its task: what stands before it is only how one addresses it.
			switch {
			case !t.junk && (t.key != "" && len(q.keys) == 0 || titleWord(w) && len(q.keys) == 0 || objectWords[verb][w] ||
				w == "про" && i > 0 && taskNoun.MatchString(rest[i-1].word) ||
				leadWords[w] && w != "мне" && w != "me" && (!target || !connectors[w])):
				accept(t)
			case target && verbOf(w) == "":
				return q, verbComment, fits
			case t.junk:
				return q, "", dirty
			default:
				return q, "", flag(w)
			}
			continue
		}
		ok := !t.junk && (t.key != "" || leadWords[w] || negators[w] || objectWords[verb][w] || titleWord(w) ||
			verb == verbMove && stageWord(w, r.board.Stages) || spokenPrefix(w, boardPrefixes(r.board)) != "" || verbOf(w) == verb)
		if ok {
			accept(t)
			continue
		}
		f := flag(w)
		if f == somebodyElse || conditionWords[w] {
			return q, "", f
		}
		// What follows "and" is another matter: what was asked before it stands.
		if i > 0 && connectors[rest[i-1].word] && named() {
			return q, "", fits
		}
		return q, "", f
	}
	if verb == verbComment && (len(q.keys) > 0 || slices.ContainsFunc(q.target, titleWord)) {
		return q, verbComment, fits
	}
	return q, "", fits
}

// requests are what the owner's words ask for.
func requests(owner string, board TrackerBoard) []request {
	r := reading{board}
	var out []request
	for _, line := range firstLines(owner) {
		out = append(out, r.message(line)...)
	}
	return out
}

func (r reading) message(line string) []request {
	var out []request
	cited := false // something before may introduce somebody else's words: no verb after a colon counts
	for _, sentence := range sentences(line) {
		var (
			found   []request
			pending []token // targets said before their verb
			last    = -1    // the request in force
			free    string  // whose text the rest is
		)
		for _, p := range parts(tokens(sentence, boardPrefixes(r.board))) {
			if free == verbComment {
				continue
			}
			if free == verbCreate && (p.verb == "" || !p.join) {
				continue
			}
			if p.colon && p.verb != "" && cited {
				return append(out, found...)
			}
			verb := p.verb
			if verb == "" && last >= 0 {
				verb = found[last].verb
			}
			head := p.toks
			if p.verb != "" {
				head = p.toks[:p.at+1]
			}
			var said []string
			for _, t := range head {
				said = append(said, t.word)
			}
			// A negator before the request takes it back; inside a comment's or a new task's text it is that text's.
			if Negated(strings.Join(said, " ")) || verb != verbComment && verb != verbCreate && slices.ContainsFunc(p.toks, func(t token) bool {
				return Negated(t.word)
			}) {
				if p.verb == "" && !slices.ContainsFunc(p.toks, func(t token) bool { return t.key != "" }) {
					out, found = nil, nil // "no, don't": all that was asked
				}
				last, pending, cited = -1, nil, true
				continue
			}
			var (
				q    request
				next string
				j    judgement
			)
			switch {
			case p.verb != "":
				p2 := p
				p2.toks = append(slices.Clone(pending), p.toks...)
				p2.at += len(pending)
				q, next, j = r.read(p.verb, p2, p.verb == verbCreate)
				pending, cited = nil, true
			case last >= 0 && verb != verbCreate:
				q, next, j = r.read(verb, p, false)
				if j == fits && len(q.keys) == 0 && !q.noun && len(significant(q.target)) == 0 {
					continue // "please", "right now"
				}
			default:
				q, _, j = r.read(verbStart, p, false)
				if j == fits {
					pending = append(pending, p.toks...)
					continue
				}
			}
			switch j {
			case somebodyElse:
				return append(out, found...)
			case poisoned:
				cited = true
				if last < 0 || slices.ContainsFunc(p.toks, func(t token) bool { return conditionWords[t.word] || t.word == "ли" }) {
					found = nil
				}
				last, pending = -1, nil
			case dirty:
				if p.colon {
					found = nil // what follows the colon shows the words before it for a heading of somebody's text
				}
				last, pending, cited = -1, nil, true
			case fits:
				if p.verb != "" {
					found = append(found, q)
					last = len(found) - 1
				} else {
					x := &found[last]
					x.keys = append(x.keys, q.keys...)
					x.text = append(x.text, q.text...)
					x.target = append(x.target, q.target...)
					x.noun = x.noun || q.noun
				}
				if next != "" {
					free = next
				}
				continue
			}
			if j == poisoned && found == nil {
				break
			}
		}
		out = append(out, found...)
	}
	return out
}

// Addressed is what of the owner's words may name the task of an action: the first line of each message without quoted
// requests, questions and retold words.
func Addressed(owner string) string {
	var out []string
	for _, line := range firstLines(owner) {
		for _, s := range sentences(line) {
			var said []string
			for _, f := range strings.Fields(s) {
				w := strings.Join(words(f), "")
				if speechWords[w] {
					break
				}
				if len(said) == 0 && (questionWords[w] || w == "а" || w == "и" || w == "ну") {
					if questionWords[w] {
						break
					}
					continue
				}
				if w == "ли" || w == "стоит" {
					said = nil
					break
				}
				said = append(said, f)
			}
			out = append(out, strings.Join(said, " "))
		}
	}
	return strings.Join(out, "\n")
}

// DictatesKey reports that the text says the key as dictation writes it: "abc 1" or "абц 1".
func DictatesKey(text, key string) bool {
	prefix, _, ok := strings.Cut(strings.ToUpper(key), "-")
	if !ok {
		return false
	}
	return slices.ContainsFunc(tokens(text, map[string]bool{prefix: true}), func(t token) bool {
		return t.key == strings.ToUpper(key) && t.word != strings.ToLower(key)
	})
}

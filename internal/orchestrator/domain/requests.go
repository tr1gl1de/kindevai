package domain

import (
	"regexp"
	"slices"
	"strconv"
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
		just but но э эм ээ эээ can could you the a an it ее его их это эту этот them me срочно быстро быстренько эй ка прямо спасибо thanks щас уже же вот короче значит блин го погнали поехали бегом сегодня
		заново опять снова again по-быстрому быстрее все`)
	connectors = wordSet(`а и потом затем но also and then`)
	// questionWords make a sentence a question, whatever its punctuation.
	questionWords = wordSet(`что че чё почему зачем как кто кого кому какой какая какое какие сколько где куда когда ли стоит разве неужели
		what why how who which where should shall would does did whether`)
	conditionWords = wordSet(`если когда if when unless once until after пока вдруг после`)
	// speechWords retell what somebody else said or what is written somewhere: the rest of the message is theirs.
	reasonWords = wordSet(`нужна нужен нужны актуальна актуален актуально needed`)
	speechWords = wordSet(`пишет пишут пишешь написал написала написали написано пришло прислал прислала прислали говорит говорят сказал
		сказала сказали просит просил просила просят спрашивает спросил спросила предлагает советует says said wrote writes written
		asks asked told tells reads suggests`)
	textWords  = wordSet(`спасибо привет ок окей ok okay хорошо да thanks`) // a comment may be just that
	freshWords = wordSet(`новую новый новая новое new`)
	// Words that belong between a verb and its target, by verb.
	objectWords = map[string]map[string]bool{
		verbStop:    wordSet(`задача задачу задачи task агента агент выполнение работу на паузу`),
		verbCancel:  wordSet(`задача задачу задачи task агента агент выполнение работу`),
		verbResume:  wordSet(`задача задачу задачи task агента агент выполнение работу работать над`),
		verbRaise:   wordSet(`задача задачу задачи task наверх вверх в начало приоритет очереди очередь первым первой up top to priority`),
		verbStart:   wordSet(`в во на по про под for to off on работу работа агента агенту выполнение задача задачу задачи тикет тикета карточку баг task ticket issue card bug`),
		verbMove:    wordSet(`в во на из с со к to into from in статус статуса колонку колонка колонки стадию стадия этап column stage status state задача задачу задачи тикет карточку баг task ticket issue card bug`),
		verbComment: wordSet(`в во к ко под по on to in at комментарий комментарии комментариях коммент комментом комменты комментах comment задача задачу задаче задачи тикет тикете тикету карточку карточке баг баге task ticket issue card bug`),
		verbCreate:  wordSet(`одну еще another one new новую новый новая новое трекере tracker`),
	}
)

// token is a word, a task key, or what is neither (junk); sep is a comma or a semicolon, colon a colon.
type token struct {
	word, raw        string // lower case, and as written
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
	said         bool // a comment's own text follows its task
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
// path or a file name it is junk. refs are other names a task may be said by, as written.
func tokens(sentence string, prefixes map[string]bool, refs ...string) []token {
	sentence = splitMarks.ReplaceAllStringFunc(sentence, func(m string) string {
		if strings.HasPrefix(m, ":") || strings.HasPrefix(m, "：") {
			return " : "
		}
		return " , "
	})
	var out []token
	chunks := strings.Fields(sentence)
	lower := func(s string) string { return strings.ReplaceAll(strings.ToLower(s), "ё", "е") }
	for i := 0; i < len(chunks); i++ {
		switch chunks[i] {
		case ",":
			out = append(out, token{sep: true})
			continue
		case ":":
			out = append(out, token{colon: true})
			continue
		}
		raw := strings.TrimRight(strings.TrimLeft(chunks[i], leadPunct), trailPunct)
		// "запусти-ка" is "запусти".
		w := strings.TrimSuffix(lower(raw), "-ка")
		if w == "" {
			continue
		}
		if slices.Contains(refs, raw) && !latinKey.MatchString(w) {
			out = append(out, token{word: w, raw: raw, key: raw})
			continue
		}
		if m := latinKey.FindStringSubmatch(w); m != nil {
			out = append(out, token{word: w, raw: raw, key: strings.ToUpper(m[1]) + "-" + m[2]})
			continue
		}
		if m := cyrKey.FindStringSubmatch(w); m != nil {
			if p := spokenPrefix(m[1], prefixes); p != "" {
				out = append(out, token{word: w, raw: raw, key: p + "-" + m[2]})
				continue
			}
		}
		if p := spokenPrefix(w, prefixes); p != "" && i+1 < len(chunks) {
			var rest []string
			for _, c := range chunks[i+1:] {
				t := strings.TrimRight(c, trailPunct)
				rest = append(rest, lower(t))
				if t != c {
					break // the number does not go on past a full stop
				}
			}
			if n, used := spokenNumber(rest); used > 0 {
				said := raw + " " + strings.Join(rest[:used], " ")
				out = append(out, token{word: lower(said), raw: said, key: p + "-" + n})
				i += used
				continue
			}
		}
		junk := strings.ContainsFunc(w, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' && r != '’' && r != '-'
		})
		out = append(out, token{word: w, raw: raw, junk: junk})
	}
	return withoutFillers(out)
}

// fillerPairs are said for nothing; the second word of each is dropped, or both.
var fillerPairs = map[[2]string]int{{"еще", "раз"}: 2, {"будь", "добр"}: 2, {"будь", "добра"}: 2, {"будьте", "добры"}: 2}

func withoutFillers(in []token) []token {
	var out []token
	for i := 0; i < len(in); i++ {
		if i+1 < len(in) && fillerPairs[[2]string{in[i].word, in[i+1].word}] == 2 {
			i++
			continue
		}
		// "ну что, поехали" asks nothing; "ну что там" does.
		if in[i].word == "что" && i > 0 && in[i-1].word == "ну" &&
			(i+1 == len(in) || in[i+1].sep || in[i+1].word == "поехали" || in[i+1].word == "давай" || in[i+1].word == "погнали") {
			continue
		}
		out = append(out, in[i])
	}
	return out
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

// spokenNumber is the number the words begin with, written in digits or said as one number up to 999, and how many
// words it takes. Digits said one by one are not put together: what is left over makes the request a card.
func spokenNumber(ws []string) (string, int) {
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
	if used == 0 {
		return "", 0
	}
	return strconv.Itoa(n), used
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

// verbAt is the verb the i-th word asks with: some take it from what follows them.
func verbAt(toks []token, i int) string {
	w := toks[i].word
	switch w {
	case "оставь", "оставьте", "добавь", "добавьте", "кинь", "киньте", "закинь", "add", "leave":
		for _, t := range toks[i+1:] {
			switch {
			case t.word == "комментарий" || t.word == "коммент" || t.word == "comment":
				return verbComment
			case !leadWords[t.word]:
				return verbOf(w)
			}
		}
	case "поставь", "поставьте":
		for j, t := range toks[i+1:] {
			if t.word == "паузу" && toks[i+j].word == "на" {
				return verbStop
			}
		}
	}
	return verbOf(w)
}

// retractions take back what was said.
var retractions = wordSet(`отбой шутка шучу отставить отмена передумал передумала забудь стой стоп нет stop wait nevermind kidding`)

var retractionPhrases = []string{"never mind", "cancel that", "scratch that", "нет стой", "стой нет", "стой стой"}

// retracted reports that the words are nothing but a taking back.
func retracted(toks []token) bool {
	var said []string
	for _, t := range toks {
		if t.key != "" {
			return false
		}
		if t.word != "" && (retractions[t.word] || !leadWords[t.word] && t.word != "я") {
			said = append(said, t.word)
		}
	}
	s := strings.Join(said, " ")
	return len(said) == 1 && retractions[s] || slices.Contains(retractionPhrases, s)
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
		v := verbAt(toks, i)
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
	refs  []string // other names the tasks may be said by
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
		q.text = append(q.text, t.raw)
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
				q.text = append(q.text, t.raw)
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
			case !t.junk && (!target || !textWords[w]) && (t.key != "" && len(q.keys) == 0 || titleWord(w) && len(q.keys) == 0 || objectWords[verb][w] ||
				w == "про" && i > 0 && taskNoun.MatchString(rest[i-1].word) ||
				leadWords[w] && w != "мне" && w != "me" && (!target || !connectors[w])):
				accept(t)
			case target && verbOf(w) == "":
				q.said = true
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
		// "run it later" is not now.
		if w == "потом" && i == len(rest)-1 {
			return q, "", dirty
		}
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
func requests(owner string, board TrackerBoard, refs ...string) []request {
	r := reading{board, refs}
	var out []request
	for _, line := range firstLines(owner) {
		found, takenBack := r.message(line)
		if takenBack {
			out = nil
		}
		out = append(out, found...)
	}
	return out
}

// message reads one line; takenBack: it takes back what was said before it.
func (r reading) message(line string) (out []request, takenBack bool) {
	cited := false // something before may introduce somebody else's words: no verb after a colon counts
	for _, sentence := range sentences(line) {
		var (
			found   []request
			pending []token // targets said before their verb
			last    = -1    // the request in force
			free    string  // whose text the rest is
		)
		for _, p := range parts(tokens(sentence, boardPrefixes(r.board), r.refs...)) {
			if free == verbComment {
				found[last].said = found[last].said || len(p.toks) > 0
				continue
			}
			if retracted(p.toks) {
				// What was asked before is taken back; what follows is judged by itself.
				out, found, pending, last, takenBack = nil, nil, nil, -1, true
				continue
			}
			if free == verbCreate && (p.verb == "" || !p.join) {
				continue
			}
			if p.colon && p.verb != "" && cited {
				return append(out, found...), takenBack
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
				// "cancel it, it is not needed" gives the reason; a bare "no, don't" takes back.
				reason := last >= 0 && (found[last].verb == verbStop || found[last].verb == verbCancel) &&
					slices.ContainsFunc(p.toks, func(t token) bool { return reasonWords[t.word] })
				if p.verb == "" && !reason && !slices.ContainsFunc(p.toks, func(t token) bool { return t.key != "" }) {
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
				return append(out, found...), takenBack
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
					x.said = x.said || q.said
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
	return out, takenBack
}

// controlVerbs are the verbs that ask for each task control.
var controlVerbs = map[ActionType][]string{
	ActionPauseTask: {verbStop, verbCancel}, ActionInterruptTask: {verbStop, verbCancel}, ActionCancelTask: {verbCancel},
	ActionResumeTask: {verbResume, verbStart}, ActionReorder: {verbRaise},
}

// AskedFor is what of the owner's words asks for the control: the requests with its verb, read as any request is. refs
// are the ids and keys the tasks may be said by.
func AskedFor(owner string, t ActionType, refs []string) string {
	var board TrackerBoard
	for _, ref := range refs {
		if strings.Contains(ref, "-") {
			board.Tasks = append(board.Tasks, TrackerTask{Key: ref})
		}
	}
	var out []string
	for _, r := range requests(owner, board, refs...) {
		if slices.Contains(controlVerbs[t], r.verb) {
			out = append(out, strings.Join(r.text, " "))
		}
	}
	return strings.Join(out, "\n")
}

// FirstLines are the line of each message a request may be read from.
func FirstLines(owner string) []string { return firstLines(owner) }

// Retold reports that the words retell somebody else's: what follows is not the owner's.
func Retold(clause string) bool {
	return slices.ContainsFunc(words(clause), func(w string) bool { return speechWords[w] })
}

// LeadsOn reports that a clause may stand before a request in its sentence: it is filler, or a request itself.
func LeadsOn(clause string) bool {
	ws := words(clause)
	if slices.ContainsFunc(ws, func(w string) bool { return questionWords[w] || conditionWords[w] || speechWords[w] }) {
		return false
	}
	return slices.ContainsFunc(ws, func(w string) bool { return verbOf(w) != "" }) ||
		!slices.ContainsFunc(ws, func(w string) bool { return !leadWords[w] })
}

// TakesBack reports that something said on the line is taken back further on.
func TakesBack(line string) bool {
	n := 0
	for _, s := range sentences(line) {
		for _, p := range parts(tokens(s, nil)) {
			if n++; n > 1 && retracted(p.toks) {
				return true
			}
		}
	}
	return false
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

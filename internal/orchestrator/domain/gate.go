package domain

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// The gate of the tracker actions (KIN-650, owner's decisions 2026-12-25). An action runs on its own only when the
// owner's own words ask for it and name its target without doubt: by key, or by a title that fits one task. Several fits
// are a card to choose from; everything else (a target the words do not name, a text the owner did not say, more than a
// few at once) is a card to confirm. Nothing read from the tracker takes part in that judgement, only the titles used to
// find which task a name means.

// MaxTrackerPerRun bounds the tracker actions of one kind that run without a tap, per run.
const MaxTrackerPerRun = 3

// maxChoices bounds the candidates offered for words that fit several tasks.
const maxChoices = 4

const (
	verbStart   = "start"
	verbMove    = "move"
	verbComment = "comment"
	verbCreate  = "create"
)

var verbs = map[string]*regexp.Regexp{
	verbStart:   regexp.MustCompile(`^(?:запусти(?:те|ть)?|стартуй(?:те)?|стартани(?:те)?|стартануть|начни(?:те)?|начинай(?:те)?|start|run|launch|kick)$`),
	verbMove:    regexp.MustCompile(`^(?:перенеси(?:те)?|перенести|переведи(?:те)?|перевести|передвинь(?:те)?|передвинуть|перемести(?:те)?|переместить|перекинь(?:те)?|перекинуть|верни(?:те)?|поставь(?:те)?|отправь(?:те)?|move|set|mark)$`),
	verbComment: regexp.MustCompile(`^(?:прокомментируй(?:те)?|прокомментировать|комментарий|комментом|коммент|напиши(?:те)?|написать|отпиши(?:те)?|отписать|comment)$`),
	verbCreate:  regexp.MustCompile(`^(?:созда(?:й|йте|ть)|заведи(?:те)?|завести|сделай(?:те)?|добавь(?:те)?|добавить|открой(?:те)?|create|make|add|open|file)$`),
}

var (
	taskNoun = regexp.MustCompile(`^(?:задач[ауи]?|тикет\p{L}*|карточк\p{L}*|баг[ау]?|task|ticket|issue|card|bug)$`)
	// takeInWork is "возьми … в работу": a start said without its verb.
	takeInWork = regexp.MustCompile(`(?:возьми|возьмите|бери|берите)(?:\s+\S+){0,4}?\s+в\s+работу`)
	questions  = map[string]bool{"что": true, "чё": true, "че": true, "как": true, "почему": true, "зачем": true, "какой": true, "какая": true,
		"какие": true, "сколько": true, "где": true, "what": true, "how": true, "why": true, "which": true, "where": true, "статус": true, "status": true}
	stopWords = map[string]bool{"задача": true, "задачу": true, "задачи": true, "задаче": true, "тикет": true, "тикета": true, "карточку": true,
		"task": true, "ticket": true, "issue": true, "the": true, "and": true, "for": true, "про": true, "для": true, "это": true, "эту": true,
		"пожалуйста": true, "please": true, "мне": true, "надо": true, "нужно": true, "сразу": true, "потом": true, "затем": true, "her": true,
		"into": true, "with": true, "can": true, "you": true, "что": true, "чтобы": true, "как": true, "так": true, "его": true, "она": true}
)

// stageGroups join the words people say for a stage with the names boards give it.
var stageGroups = [][]string{
	{"review", "ревью", "провер"},
	{"progress", "develop", "doing", "работ", "разработ", "dev"},
	{"backlog", "бэклог", "беклог"},
	{"test", "тест", "verif", "qa"},
	{"open", "todo", "открыт", "туду", "запланир"},
	{"done", "fixed", "готов", "сделан", "закры"},
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ReplaceAll(strings.ToLower(s), "ё", "е"), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' && r != '’'
	})
}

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

func significant(ws []string) []string {
	var out []string
	for _, w := range ws {
		if len([]rune(w)) >= 3 && !stopWords[w] && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// segment is a part of the owner's words with the verb it asks with ("" for none).
type segment struct{ verb, text string }

func verbOf(w string) string {
	for v, re := range verbs {
		if re.MatchString(w) {
			return v
		}
	}
	return ""
}

var wordAt = regexp.MustCompile(`[\p{L}\p{N}'’]+`)

// segments cuts the owner's own words into requests. A question and a negated part ask for nothing. A part without a verb
// belongs to the request before it in its sentence ("start A-1, A-2"), or to the first one after it ("A-1, move to review").
func segments(owner string) []segment {
	text := strings.ReplaceAll(PoliteComma.ReplaceAllString(OwnLines(owner), "$1 "), "ё", "е")
	var out []segment
	start := 0
	for _, loc := range append(SentenceEnd.FindAllStringIndex(text, -1), []int{len(text), len(text)}) {
		sentence, end := strings.ToLower(text[start:loc[0]]), text[loc[0]:loc[1]]
		start = loc[1]
		if strings.ContainsAny(end, "?？") {
			continue
		}
		var pending []string // verbless parts before the first verb
		last := ""           // the verb in force
		for _, clause := range ClauseSplit.Split(sentence, -1) {
			for _, part := range cutAtVerbs(clause) {
				switch {
				case Negated(part.text):
					last, pending = "", nil
				case part.verb != "":
					last = part.verb
					out = append(out, segment{part.verb, strings.Join(append(pending, part.text), " ")})
					pending = nil
				case slices.ContainsFunc(words(part.text), func(w string) bool { return questions[w] }) && !strings.Contains(part.text, "чтобы"):
					last, pending = "", nil
				case last != "":
					out = append(out, segment{last, part.text})
				default:
					pending = append(pending, part.text)
				}
			}
		}
	}
	return out
}

// cutAtVerbs splits a clause before every verb (and the negator in front of it).
func cutAtVerbs(clause string) []segment {
	if takeInWork.MatchString(clause) && !Negated(clause) {
		return []segment{{verbStart, clause}}
	}
	locs := wordAt.FindAllStringIndex(clause, -1)
	var cuts []int
	var found []string
	for i, l := range locs {
		v := verbOf(clause[l[0]:l[1]])
		if v == "" {
			continue
		}
		at := l[0]
		if i > 0 && negators[clause[locs[i-1][0]:locs[i-1][1]]] {
			at = locs[i-1][0]
		}
		cuts, found = append(cuts, at), append(found, v)
	}
	if len(cuts) == 0 {
		return []segment{{"", clause}}
	}
	cuts[0] = 0 // what stands before the first verb is its
	out := make([]segment, 0, len(cuts))
	for i, v := range found {
		end := len(clause)
		if i+1 < len(cuts) {
			end = cuts[i+1]
		}
		out = append(out, segment{v, clause[cuts[i]:end]})
	}
	return out
}

var spokenKey = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_-])([a-z][a-z0-9_]{0,31})(-| )([0-9]{1,9})(?:$|[^\p{L}\p{N}_-])`)

// keysIn are the task keys the text names: "ABC-1", or as dictated, "abc 1", when the board's keys start so.
func keysIn(text string, board TrackerBoard) []string {
	prefixes := map[string]bool{}
	for _, t := range board.Tasks {
		p, _, _ := strings.Cut(t.Key, "-")
		prefixes[strings.ToUpper(p)] = true
	}
	var out []string
	for rest := text; ; {
		m := spokenKey.FindStringSubmatchIndex(rest)
		if m == nil {
			return out
		}
		prefix, sep := strings.ToUpper(rest[m[2]:m[3]]), rest[m[4]:m[5]]
		if sep == "-" || prefixes[prefix] {
			if key := prefix + "-" + rest[m[6]:m[7]]; !slices.Contains(out, key) {
				out = append(out, key)
			}
			rest = rest[m[7]:]
			continue
		}
		rest = rest[m[3]:]
	}
}

// titled are the tasks whose titles the words fit best; several when nothing tells them apart.
func titled(text string, board TrackerBoard) []string {
	var said []string
	for _, w := range significant(words(text)) {
		if verbOf(w) == "" && !stageWord(w, board.Stages) && !takeInWork.MatchString(w) && w != "работу" && w != "возьми" {
			said = append(said, w)
		}
	}
	if len(said) == 0 {
		return nil
	}
	best := 0.0
	var open, done []string
	for _, t := range board.Tasks {
		title := significant(words(t.Title))
		if t.Restricted || len(title) == 0 {
			continue
		}
		hit := 0
		for _, w := range title {
			if has(said, w) {
				hit++
			}
		}
		spoken := 0
		for _, w := range said {
			if has(title, w) {
				spoken++
			}
		}
		cover := float64(hit) / float64(len(title))
		fits := hit >= 2 && cover >= 0.6 || hit >= 3 || len(title) == 1 && hit == 1 && len([]rune(title[0])) >= 5 ||
			// "the task about login": everything said is in the title.
			spoken == len(said) && slices.ContainsFunc(said, func(w string) bool { return len([]rune(w)) >= 4 })
		if !fits {
			continue
		}
		score := float64(spoken)/float64(len(said)) + cover/100
		if spoken == len(said) {
			score = 1 // all that was said: the longer title is no less meant
		}
		if score > best+1e-9 {
			best, open, done = score, nil, nil
		}
		if score >= best-1e-9 {
			if t.Resolved {
				done = append(done, t.Key)
			} else {
				open = append(open, t.Key)
			}
		}
	}
	if len(open) == 0 {
		open = done
	}
	return open
}

func stageWord(w string, stages []string) bool {
	for _, s := range stages {
		if has(words(s), w) {
			return true
		}
	}
	return slices.ContainsFunc(stageGroups, func(g []string) bool {
		return slices.ContainsFunc(g, func(x string) bool { return strings.HasPrefix(w, x) })
	})
}

// stageSaid reports that the words name the stage.
func stageSaid(text, stage string) bool {
	said, name := words(text), words(stage)
	all := len(name) > 0
	for _, w := range name {
		all = all && has(said, w)
	}
	if all {
		return true
	}
	in := func(ws []string, g []string) bool {
		return slices.ContainsFunc(ws, func(w string) bool {
			return slices.ContainsFunc(g, func(x string) bool { return strings.HasPrefix(w, x) })
		})
	}
	return slices.ContainsFunc(stageGroups, func(g []string) bool { return in(name, g) && in(said, g) })
}

// Named are the tasks the owner's words mention at all, by key or by a title, whatever they ask about them; choices are
// the groups of tasks one mention fits.
func Named(owner string, board TrackerBoard) (keys []string, choices [][]string) {
	keys = keysIn(owner, board)
	if len(keys) > 0 {
		return keys, nil
	}
	for _, part := range SentenceEnd.Split(OwnLines(owner), -1) {
		switch t := titled(part, board); {
		case len(t) == 1 && !slices.Contains(keys, t[0]):
			keys = append(keys, t[0])
		case len(t) > 1:
			choices = append(choices, t[:min(len(t), maxChoices)])
		}
	}
	return keys, choices
}

type target struct{ verb, key string }

// Gate judges one run's tracker actions against the owner's words. Not safe for concurrent use.
type Gate struct {
	owner   string
	said    []string
	sure    map[target]string   // -> the words that ask for it
	choice  map[target][]string // -> all candidates of the words that fit the key
	asked   map[string]int      // verb -> how often it is asked
	creates int
	done    map[string]int
}

// NewGate reads the requests in the owner's words; board finds the tasks a name means.
func NewGate(owner string, board TrackerBoard) *Gate {
	g := &Gate{owner: owner, said: words(owner), sure: map[target]string{}, choice: map[target][]string{}, asked: map[string]int{}, done: map[string]int{}}
	for _, s := range segments(owner) {
		if s.verb == verbCreate && !slices.ContainsFunc(words(s.text), taskNoun.MatchString) {
			continue
		}
		g.asked[s.verb]++
		keys := keysIn(s.text, board)
		if len(keys) == 0 && s.verb != verbCreate {
			switch t := titled(s.text, board); {
			case len(t) == 1:
				keys = t
			case len(t) > 1:
				for _, k := range t[:min(len(t), maxChoices)] {
					g.choice[target{s.verb, k}] = t[:min(len(t), maxChoices)]
				}
			}
		}
		for _, k := range keys {
			g.sure[target{s.verb, k}] += " " + s.text
		}
	}
	return g
}

var actionVerb = map[ActionType]string{ActionStartTask: verbStart, ActionSetStage: verbMove, ActionCommentIssue: verbComment}

// Expand turns an action on one of several tasks the words fit into one action for each, to choose from. Any other
// payload is returned as it is.
func (g *Gate) Expand(raw []byte) [][]byte {
	a, err := ParseAction(raw)
	if err != nil || actionVerb[a.Type] == "" {
		return [][]byte{raw}
	}
	t := target{actionVerb[a.Type], a.Key}
	keys := g.choice[t]
	if _, sure := g.sure[t]; sure || len(keys) == 0 {
		return [][]byte{raw}
	}
	var out [][]byte
	for _, k := range keys {
		m := map[string]any{"type": string(a.Type), "key": k, "choice": true}
		if a.Text != "" {
			m["text"] = a.Text
		}
		if a.Stage != "" {
			m["stage"] = a.Stage
		}
		b, _ := json.Marshal(m)
		out = append(out, b)
		delete(g.choice, target{t.verb, k}) // the model may send one for each of them
	}
	return out
}

// fromOwner reports that at least share of the text's words are the owner's, and every word with a digit in it.
func (g *Gate) fromOwner(text string, share float64) bool {
	all := significant(words(text))
	hit := 0
	for _, w := range words(text) {
		if strings.ContainsFunc(w, unicode.IsDigit) && !slices.Contains(g.said, w) {
			return false
		}
	}
	for _, w := range all {
		if has(g.said, w) {
			hit++
		}
	}
	if len(all) == 0 {
		return strings.Contains(strings.Join(g.said, " "), strings.Join(words(text), " "))
	}
	return float64(hit) >= share*float64(len(all))
}

// Clone is the gate with what it has let through so far, for a judgement that may still be given up.
func (g *Gate) Clone() *Gate {
	c := *g
	c.choice, c.done = maps.Clone(g.choice), maps.Clone(g.done)
	return &c
}

// Spend counts an action an earlier try of the same message already let through.
func (g *Gate) Spend(t ActionType) {
	if t == ActionCreateIssue {
		g.creates++
	} else if v := actionVerb[t]; v != "" {
		g.done[v]++
	}
}

// AllowCreatedStart reports whether the task this message has just added may be started without a tap: the owner asked
// to start, and its key, which they could not have known, is new.
func (g *Gate) AllowCreatedStart() bool {
	if g.asked[verbStart] == 0 || g.done[verbStart] >= MaxTrackerPerRun {
		return false
	}
	g.done[verbStart]++
	return true
}

// Said reports that the text is mostly the owner's own words: at least share of them, and every number.
func (g *Gate) Said(text string, share float64) bool { return g.fromOwner(text, share) }

// Allow reports whether a tracker action runs without a tap. It may rewrite a new task's description and its start to what
// the owner said.
func (g *Gate) Allow(a *Action) bool {
	if a.Choice || !a.Type.Tracker() {
		return false
	}
	if a.Type == ActionCreateIssue {
		if g.creates >= min(g.asked[verbCreate], MaxTrackerPerRun) || !g.fromOwner(a.Title, 0.5) {
			return false
		}
		g.creates++
		if a.Text != "" && !g.fromOwner(a.Text, 0.8) {
			a.Text = BodyFence(g.owner)
			if len(a.Text) > MaxTextLen {
				a.Text = ""
			}
		}
		a.Start = a.Start && g.asked[verbStart] > 0
		return true
	}
	verb := actionVerb[a.Type]
	words, ok := g.sure[target{verb, a.Key}]
	if !ok || g.done[verb] >= MaxTrackerPerRun {
		return false
	}
	switch a.Type {
	case ActionSetStage:
		ok = stageSaid(words, a.Stage)
	case ActionCommentIssue:
		ok = g.fromOwner(a.Text, 0.7)
	}
	if ok {
		g.done[verb]++
	}
	return ok
}

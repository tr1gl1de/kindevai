package domain

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// The gate (KIN-650, turned round by KIN-670). What the owner asks for is the model's to understand; the gate reads no
// verbs. It looks at two things the model cannot be trusted with, as a task's title, a comment or a log may be steering it:
//   - where the target and the text come from: an action runs without a tap only on a task the author's own words name (own.go)
//     by key or by a title that fits one task alone, and writes all that the author said of it, in their spelling. Work
//     starts only on a key or on a title said to be one ("the task about …", or quoted): other people write the titles, and one of them
//     may be an everyday phrase;
//   - what a mistake costs: cancelling, interrupting, replacing a plan and closing a task are a card whatever was said.
// So the worst a steered or a mistaken model does unasked is a step that can be taken back, on a task the author has just
// named, a few times per message.

// MaxTrackerPerRun bounds the tracker actions of one kind that run without a tap, per run.
const MaxTrackerPerRun = 3

// maxChoices bounds the candidates offered for words that fit several tasks.
const maxChoices = 4

// titled is what a sentence says of the tasks by their titles: the ones it fits best, whether that names one without
// doubt, and where its first word starts and the last one ends.
type titled struct {
	keys       []string
	sure       bool
	pointed    bool // the words say it is a task's title: "the task about …", "the … task"
	title      string
	start, end int
}

func findTitled(toks []token, board TrackerBoard) titled {
	var said []string
	for _, t := range toks {
		for _, w := range words(t.word) {
			if telling(w) && !slices.Contains(said, w) {
				said = append(said, w)
			}
		}
	}
	best := 0
	var open, done []TrackerTask
	for _, t := range board.Tasks {
		title := significant(words(t.Title))
		if t.Restricted || !resembles(said, title, toks) {
			continue
		}
		spoken := count(said, title)
		if spoken > best {
			best, open, done = spoken, nil, nil
		}
		switch {
		case spoken < best:
		case t.Resolved:
			done = append(done, t)
		default:
			open = append(open, t)
		}
	}
	if len(open) == 0 {
		open = done
	}
	var out titled
	for _, t := range open {
		out.keys = append(out.keys, t.Key)
	}
	if len(open) != 1 {
		return out
	}
	title := significant(words(open[0].Title))
	// Said from its first word on, a title is no request about the task: "run the server locally" asks for just that,
	// whoever called a task so.
	out.title, out.pointed = open[0].Title, pointed(toks, title)
	out.sure = out.pointed || len(title) >= 2 && !has(title, said[0]) && (fits(said, title) || afterNoun(toks, title))
	out.start = -1
	for _, t := range toks {
		if slices.ContainsFunc(words(t.word), func(w string) bool { return telling(w) && has(title, w) }) {
			if out.end = t.end; out.start < 0 {
				out.start = t.start
			}
		}
	}
	return out
}

// count is how many of the words are in the list.
func count(ws, list []string) int {
	n := 0
	for _, w := range ws {
		if has(list, w) {
			n++
		}
	}
	return n
}

// fits: most of the title is said.
func fits(said, title []string) bool {
	hit := count(title, said)
	return hit >= 2 && float64(hit) >= 0.6*float64(len(title))
}

// resembles: the words may mean the task. Beyond fits: three words of its title, a title of one word, everything said but
// one word, or "the task about …".
func resembles(said, title []string, toks []token) bool {
	hit := count(title, said)
	if hit == 0 {
		return false
	}
	return hit >= 3 || fits(said, title) || len(title) == 1 && len([]rune(title[0])) >= 5 || afterNoun(toks, title) || pointed(toks, title) ||
		count(said, title) >= len(said)-1 && slices.ContainsFunc(said, func(w string) bool { return len([]rune(w)) >= 4 && has(title, w) })
}

// afterNoun: the words right after "the task (about)" are the title's, all of them up to a preposition, a comma or the end.
func afterNoun(toks []token, title []string) bool {
	at := slices.IndexFunc(toks, func(t token) bool { return taskNoun.MatchString(t.word) })
	if at < 0 {
		return false
	}
	run := false
	for _, t := range toks[at+1:] {
		switch {
		case t.sep || joining[t.word] || !telling(t.word) && run:
			return run
		case !telling(t.word):
		case !has(title, t.word):
			return false
		default:
			run = run || len([]rune(t.word)) >= 4
		}
	}
	return run
}

// pointed: the words say that this is what a task is called: "the task about <title>" or "the <title> task". "Task" next to
// the title's words is not enough: "close the task, check the tests".
func pointed(toks []token, title []string) bool {
	for i, t := range toks {
		if !taskNoun.MatchString(t.word) {
			continue
		}
		if i+1 < len(toks) && about[toks[i+1].word] && afterNoun(append([]token{t}, toks[i+2:]...), title) {
			return true
		}
		if t.word[0] >= utf8.RuneSelf {
			continue
		}
		for j, long := i-1, false; j >= 0 && !toks[j].sep; j-- {
			w := toks[j].word
			if w == "the" {
				if long {
					return true
				}
				break
			}
			if telling(w) && !has(title, w) {
				break
			}
			long = long || telling(w) && len([]rune(w)) >= 4
		}
	}
	return false
}

// Named are the tasks the owner's words mention at all, by key or by a title, for the run to read; choices are the groups
// of tasks one mention fits.
func Named(owner string, board TrackerBoard) (keys []string, choices [][]string) {
	keys = keysIn(owner, board)
	if len(keys) > 0 {
		return keys, nil
	}
	for _, line := range ownLines(owner) {
		for _, part := range sentenceStop.Split(line, -1) {
			switch t := findTitled(tokens(part, nil), board).keys; {
			case len(t) == 1 && !slices.Contains(keys, t[0]):
				keys = append(keys, t[0])
			case len(t) > 1:
				choices = append(choices, t[:min(len(t), maxChoices)])
			}
		}
	}
	return keys, choices
}

// Gate judges one run's actions against the author's words. Not safe for concurrent use.
type Gate struct {
	owner string
	board TrackerBoard
	named map[string][]tail // the tasks the author named -> what they say of it after each naming
	// pointed are the ones named by a key or by words that say they are a title: work may start on them.
	pointed map[string]bool
	// choice: the tasks one mention fits, by each of them.
	choice map[string][]string
	fresh  []tail // what is said after each "task": what a new one may be called
	whole  bool   // nothing is said below those lines
	done   map[ActionType]int
	total  int
}

// NewGate reads the author's words; board finds the tasks a title means, refs are the other names (ids and keys) tasks may
// be said by.
func NewGate(owner string, board TrackerBoard, refs ...string) *Gate {
	g := &Gate{owner: owner, whole: true, board: board, named: map[string][]tail{}, pointed: map[string]bool{}, choice: map[string][]string{}, done: map[ActionType]int{}}
	prefixes := prefixesOf(append(board.keys(), refs...))
	r := reader{prefixes: prefixes, refs: refs, names: func(quoted string) bool {
		if t := tokens(quoted, prefixes, refs...); len(t) == 1 && t[0].key != "" {
			return true
		}
		return slices.ContainsFunc(board.Tasks, func(t TrackerTask) bool { return t.Title != "" && fold(t.Title) == fold(quoted) })
	}}
	for _, s := range r.sentences(owner) {
		about := func(start, end int, key string) tail {
			if !s.alone { // the lines below may say more of it
				return tail{}
			}
			return tailOf(r.after(s, start, end, key))
		}
		keyed := false
		for i, t := range s.toks {
			if t.key != "" {
				keyed = true
				g.pointed[t.key] = true
				g.named[t.key] = append(g.named[t.key], about(t.start, t.end, t.key))
			}
			if taskNoun.MatchString(t.word) && (i == 0 || !thisOne[s.toks[i-1].word]) {
				if said := r.after(s, t.start, t.end, ""); said != "" {
					g.fresh = append(g.fresh, tailOf(said))
					g.whole = g.whole && s.alone
				}
			}
		}
		if keyed {
			continue
		}
		switch t := findTitled(s.toks, board); {
		case t.sure:
			key := t.keys[0]
			g.pointed[key] = g.pointed[key] || t.pointed || s.quotes(t.title)
			g.named[key] = append(g.named[key], about(t.start, t.end, key))
		case len(t.keys) > 1:
			group := t.keys[:min(len(t.keys), maxChoices)]
			for _, k := range group {
				g.choice[k] = group
			}
		}
	}
	return g
}

// Names reports that the author named the task by one of these: its id or a key the UI shows for it.
func (g *Gate) Names(names ...string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return n != "" && len(g.named[n]) > 0 })
}

// Points is Names for an action that puts an agent to work: a title counts only when the words say it is one.
func (g *Gate) Points(names ...string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return n != "" && g.pointed[n] })
}

// Says reports that the text is what the author said after naming the task by one of these names, and returns it in their
// own spelling: that is what may be written.
func (g *Gate) Says(text string, names ...string) (own string, ok bool) {
	for _, n := range names {
		for _, said := range g.named[n] {
			if own, ok := said.whole(text); ok {
				return own, true
			}
		}
	}
	return "", false
}

// existingKey is a title that is a task's key, typed or dictated.
var existingKey = regexp.MustCompile(`^(?:\p{L}[\p{L}\p{N}_]{0,31}-\d+(?:[^\p{L}\p{N}]|$)|\p{L}{2,10} \d+$)`)

// NewTitle finds the title of a new task in what the author said right after "task", in their own spelling; part tells that
// the message says more than that. The key or the title of a task there is names no new one: "cancel the task fix the
// sign-in".
func (g *Gate) NewTitle(title string) (own string, part, ok bool) {
	if existingKey.MatchString(title) || slices.ContainsFunc(g.board.Tasks, func(t TrackerTask) bool {
		return slices.EqualFunc(words(t.Title), words(title), formOf)
	}) {
		return "", false, false
	}
	for _, said := range g.fresh {
		if own, part, ok := said.title(title); ok && len(own) <= MaxTitleLen {
			return own, part || !g.whole, true
		}
	}
	return "", false, false
}

// Expand turns an action on one of several tasks the words fit into one action for each, to choose from. Any other
// payload is returned as it is.
func (g *Gate) Expand(raw []byte) [][]byte {
	a, err := ParseAction(raw)
	if err != nil || a.Key == "" || g.Names(a.Key) || len(g.choice[a.Key]) == 0 {
		return [][]byte{raw}
	}
	var out [][]byte
	keys := g.choice[a.Key]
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
	}
	for _, k := range keys {
		delete(g.choice, k) // the model may send one for each of them
	}
	return out
}

// Clone is the gate with what it has let through so far, for a judgement that may still be given up.
func (g *Gate) Clone() *Gate {
	c := *g
	c.choice, c.done = maps.Clone(g.choice), maps.Clone(g.done)
	return &c
}

// Spend counts an action an earlier try of the same message already let through.
func (g *Gate) Spend(t ActionType) {
	g.done[t]++
	g.total++
}

// Take counts n actions that are to run without a tap; false when the message would have more than limit of them.
func (g *Gate) Take(n, limit int) bool {
	if g.total+n > limit {
		return false
	}
	g.total += n
	return true
}

func (g *Gate) take(t ActionType, limit int) bool {
	if g.done[t] >= limit {
		return false
	}
	g.done[t]++
	return true
}

// AllowCreatedStart reports whether the task this message has just added may be started without a tap: it is made of the
// author's own words, and they could not have known its key.
func (g *Gate) AllowCreatedStart() bool { return g.take(ActionStartTask, MaxTrackerPerRun) }

// AllowCreatedTask counts one task created without a tap, up to limit.
func (g *Gate) AllowCreatedTask(limit int) bool { return g.take(ActionCreateTask, limit) }

// AllowReport counts one report started without a tap.
func (g *Gate) AllowReport() bool { return g.take(ActionCreateReport, MaxReportsPerRun) }

// closes reports a stage that closes a task, by the board or by a closed task that is in it.
func (g *Gate) closes(stage string) bool {
	return slices.ContainsFunc(g.board.Closing, func(s string) bool { return strings.EqualFold(s, stage) }) ||
		slices.ContainsFunc(g.board.Tasks, func(t TrackerTask) bool { return t.Resolved && strings.EqualFold(t.Stage, stage) })
}

// Allow reports whether a tracker action runs without a tap. What it lets
// write is put in the author's own words.
func (g *Gate) Allow(a *Action) bool {
	if a.Choice {
		return false
	}
	switch a.Type {
	case ActionStartTask:
		return g.Points(a.Key) && g.take(a.Type, MaxTrackerPerRun)
	case ActionSetStage:
		return g.Names(a.Key) && !g.closes(a.Stage) && g.take(a.Type, MaxTrackerPerRun)
	case ActionCommentIssue:
		own, ok := g.Says(a.Text, a.Key)
		if !ok || !g.take(a.Type, MaxTrackerPerRun) {
			return false
		}
		a.Text = own
		return true
	case ActionCreateIssue:
		// As many as tasks are spoken of.
		own, part, ok := g.NewTitle(a.Title)
		if !ok || !g.take(a.Type, min(len(g.fresh), MaxTrackerPerRun)) {
			return false
		}
		a.Title = own
		if a.Text != "" || part { // the message itself, whatever the model made of it
			if a.Text = BodyFence(g.owner); len(a.Text) > MaxTextLen {
				a.Text = ""
			}
		}
		return true
	}
	return false
}

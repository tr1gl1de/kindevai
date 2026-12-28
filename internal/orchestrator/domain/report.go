package domain

import (
	"slices"
	"strings"
)

// Reports in the chat (KIN-704): create_report asks for a long read-only run over a project's repository (KIN-701) whose
// files come back into the chat. It changes nothing, but it spends the owner's subscription, and what it writes is read by
// people. So it runs without a card only on the author's own plain request (ReportAsked), and then on their own words: the
// brief is their message, never the model's text.

// Limits of the reports that start without a card.
const (
	MaxReportsPerRun  = 1
	MaxReportsPerHour = 4 // of one chat
)

// ReportRef is the report a platform message is about, with the files it ended in.
type ReportRef struct {
	ID        string       `json:"id"`
	ProjectID string       `json:"projectId"`
	Files     []ReportFile `json:"files,omitempty"`
}

// ReportFile is a file of the project a report ended in. The name is the model's text.
type ReportFile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	Kind        string `json:"kind"`
	ContentType string `json:"contentType"`
}

// ReportStatus is how a report stands now. State: queued | running | done | failed | stopped. Error is a code: why it
// failed or, while it is queued, why it waits.
type ReportStatus struct{ ID, ProjectID, State, Error string }

// ReportNotice is a platform message about a report. title and detail are untrusted.
func ReportNotice(code NoticeCode, ref ReportRef, title, detail string) Notice {
	return Notice{Code: code, Params: NoticeParams{Report: &ref,
		Untrusted: untrusted(UntrustedText{Title: plainLine(title), Detail: plainLine(detail)})}}
}

// Words is the message without the mark the platform put before an external agent's text ("[via MCP: laptop]").
func (m Message) Words() string {
	if m.Origin == OriginMCP && strings.HasPrefix(m.Text, "[via ") {
		if _, rest, ok := strings.Cut(m.Text, "] "); ok {
			return rest
		}
	}
	return m.Text
}

// What a plain request for a report is made of. A phrase these lists miss costs a tap on a card, nothing more.
var (
	// describing verbs ask for a report by themselves.
	describing = wordSet(`опиши опишите описать проанализируй проанализируйте проанализировать задокументируй задокументируйте
		задокументировать исследуй исследуйте исследовать describe analyze analyse summarize summarise investigate`)
	// ordering words ask for one with the noun after them ("make a report").
	ordering = wordSet(`сделай сделайте сделать подготовь подготовьте подготовить составь составьте составить напиши напишите
		написать создай создайте создать сгенерируй сгенерируйте собери соберите сформируй сформируйте дай дайте выдай пришли
		нужен нужна нужно нужны надо хочу проведи проведите make write prepare create generate give get produce build draft need want do`)
	reportNouns = []string{"отчет", "описани", "анализ", "обзор", "документаци", "аудит", "разбор", "сводк", "артефакт",
		"report", "analysis", "overview", "description", "documentation", "summary", "audit", "artifact", "writeup", "breakdown"}
	// pointing words name nothing by themselves: with no other word the report has no subject.
	pointing = wordSet(`это этому этом этого этот эта эту нему ней ним него тому том того все всему всего всей весь мне нам меня
		подробный подробное подробно полный полное большой краткий короткий новый файл файле файлом виде формате markdown сюда чат
		сейчас привет спасибо хорошо this that these those all full detailed short brief new file here now chat hello thanks okay yes`)
)

func reportNoun(w string) bool {
	return slices.ContainsFunc(reportNouns, func(stem string) bool {
		return strings.HasPrefix(w, stem) && len([]rune(w)) <= len([]rune(stem))+3
	})
}

// maxOrderGap is how many words may stand between an order and the report it is for: "make me a full report".
const maxOrderGap = 4

// asksReport finds the request in the author's own words of a sentence: the place of the word it is told by, -1 for none.
func asksReport(s sentence) int {
	for i, t := range s.toks {
		if describing[t.word] && !denied(s, t.start) {
			return i
		}
		if !reportNoun(t.word) {
			continue
		}
		for j := i - 1; j >= 0 && j >= i-1-maxOrderGap; j-- {
			w := s.toks[j].word
			if ordering[w] {
				if !denied(s, s.toks[j].start) && !denied(s, t.start) {
					return i
				}
				break
			}
			// Another thing to do stands between: "need to fix the report".
			if w == "to" || w == "чтобы" || strings.HasSuffix(w, "ть") || strings.HasSuffix(w, "ти") {
				break
			}
		}
	}
	return -1
}

// maxTakeBack is how long a clause that takes a request back may be: "on second thought no".
const maxTakeBack = 4

// takesBack reports a short clause with a "not" in it. It also takes a few that only add a condition; those get a card.
func takesBack(clause string) bool {
	ws := words(clause)
	return len(ws) <= maxTakeBack && slices.ContainsFunc(ws, negates)
}

func clausesOf(s string) []string {
	return strings.FieldsFunc(s, func(c rune) bool { return strings.ContainsRune(clauseMark, c) })
}

// ReportAsked tells whether the author's own words plainly ask for a report and say what about, and returns its title: the
// model's when every word of it is theirs, else the sentence they asked in. As everywhere, only the first line of a message
// asks; any later line of theirs can take the request back. A request to add a task is not one for a report.
func ReportAsked(owner, title string) (string, bool) {
	r := reader{names: func(string) bool { return false }}
	own, asked := "", false
	for _, msg := range strings.Split(owner, MessageBreak) {
		lines := ownLines(msg)
		if len(lines) == 0 {
			continue
		}
		if asked && slices.ContainsFunc(clausesOf(lines[0]), takesBack) {
			own, asked = "", false
		}
		for _, s := range r.sentences(msg) {
			if t, ok := reportOf(s, title); ok && !asked {
				own, asked = t, true
			}
		}
		for _, l := range lines[1:] {
			if slices.ContainsFunc(clausesOf(l), takesBack) {
				own, asked = "", false
			}
		}
	}
	return own, asked
}

// reportOf is ReportAsked for one sentence.
func reportOf(s sentence, title string) (string, bool) {
	at := asksReport(s)
	if at < 0 || slices.ContainsFunc(s.all, func(t token) bool { return taskNoun.MatchString(t.word) }) {
		return "", false
	}
	clauses := clausesOf(s.line[s.toks[at].end:])
	if len(clauses) > 1 && slices.ContainsFunc(clauses[1:], takesBack) {
		return "", false
	}
	request := s.line[s.toks[0].start:] // the line from this sentence on, up to its end
	if stop := sentenceStop.FindStringIndex(request); stop != nil {
		request = request[:stop[0]]
	}
	var said []string // what it is about
	for _, w := range words(request) {
		if telling(w) && !reportNoun(w) && !describing[w] && !ordering[w] && !pointing[w] && !polite[w] {
			said = append(said, w)
		}
	}
	if len(said) == 0 {
		return "", false
	}
	shared := 0
	foreign := slices.ContainsFunc(words(title), func(w string) bool {
		if !telling(w) || reportNoun(w) || pointing[w] {
			return false
		}
		shared++
		return !has(said, w)
	})
	if foreign || shared == 0 {
		title = strings.TrimRight(strings.TrimSpace(request), ".!… ")
	}
	return title, true
}

// ReportBrief is the author's messages as a report's brief; "" when they are longer than one may be, or hold lines that are
// not the author's own (quoted text, code): what those say is not theirs to ask, so a person looks at it first.
func ReportBrief(owner string) string {
	for _, msg := range strings.Split(owner, MessageBreak) {
		written := 0
		for _, l := range strings.Split(msg, "\n") {
			if strings.TrimSpace(l) != "" {
				written++
			}
		}
		if written != len(ownLines(msg)) {
			return ""
		}
	}
	brief := strings.TrimSpace(strings.ReplaceAll(owner, MessageBreak, ""))
	if len(brief) > MaxTextLen {
		return ""
	}
	return brief
}

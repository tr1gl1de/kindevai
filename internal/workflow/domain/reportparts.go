package domain

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
)

// The parts of a report (KIN-707): a run has the checkout of one repository, so a report on a project with several is
// written by a run per repository, one after another, within the time and tokens of the whole report. A part that fails
// does not take the others along.

// ReportPartState is how a part stands; the zero value has not ended.
type ReportPartState string

// States of a part.
const (
	ReportPartPending ReportPartState = ""
	ReportPartDone    ReportPartState = "done"
	ReportPartFailed  ReportPartState = "failed"
)

// ReportPart is one repository of a report.
type ReportPart struct {
	Repository string // owner/name; "" for a report from before the parts
	State      ReportPartState
	Error      ReportError // failed: why
	Reason     string      // failed: the same in words; untrusted
	RunnerID   string      // its latest run
	Agent      string
	Worked     time.Duration // what its runs took since the report was last sent
	Tokens     int64         // what they spent, counted as a run's budget counts
}

// The least a part is started with: with less of the report's limits left the rest is given up.
const (
	minPartTime   = time.Minute
	minPartTokens = MinReportTokens
)

// Plan gives an unplanned report its parts: the main repository first, then the others in their order. The one nameless
// part of a report that ran during the upgrade to parts gets the repository it was started with, the main one.
func (r *Report) Plan(repos []RepositoryInfo) {
	if len(repos) == 0 {
		return
	}
	first := StartRepository(repos, "")
	if len(r.Parts) == 1 && r.Parts[0].Repository == "" {
		r.Parts[0].Repository = first
	}
	if len(r.Parts) > 0 {
		return
	}
	r.Parts = []ReportPart{{Repository: first}}
	for _, o := range repos {
		if o.Name != first {
			r.Parts = append(r.Parts, ReportPart{Repository: o.Name})
		}
	}
}

// Part is the part being written, or the next one; nil when all have ended or none is planned.
func (r *Report) Part() *ReportPart {
	i := slices.IndexFunc(r.Parts, func(p ReportPart) bool { return p.State == ReportPartPending })
	if i < 0 {
		return nil
	}
	return &r.Parts[i]
}

// Worked is what the report's runs took since it was last sent.
func (r Report) Worked() time.Duration {
	var d time.Duration
	for _, p := range r.Parts {
		d += p.Worked
	}
	return d
}

// Share is what the next part may take of the report's limits: an equal share of what is left for it and the parts after
// it, so that a long part leaves room for the others and a short one leaves them more. code says which limit is used up.
func (r Report) Share(limit time.Duration, tokens int) (part time.Duration, budget int64, code ReportError) {
	left, budgetLeft, n := limit-r.Worked(), int64(tokens), 0
	for _, p := range r.Parts {
		budgetLeft -= p.Tokens
		if p.State == ReportPartPending {
			n++
		}
	}
	switch {
	case left < minPartTime:
		return 0, 0, ReportErrTimeout
	case budgetLeft < minPartTokens:
		return 0, 0, ReportErrBudget
	}
	n = max(n, 1)
	return max(left/time.Duration(n), minPartTime), max(budgetLeft/int64(n), minPartTokens), ""
}

// DocumentRoom is how many bytes the documents of the current part may hold: an equal share of what the other parts' leave
// of the report's limit, for it and the parts after it.
func (r *Report) DocumentRoom(docs []ReportDocument) int {
	part := r.Part()
	if part == nil {
		return 0
	}
	left, n := MaxReportBytes, 0
	for _, d := range docs {
		if d.Repository != part.Repository {
			left -= len(d.Content)
		}
	}
	for _, p := range r.Parts {
		if p.State == ReportPartPending {
			n++
		}
	}
	return max(left/n, 0)
}

// Spend adds what a run spent.
func (r *Report) Spend(u AgentUsage) {
	r.Usage.Add(u)
	if p := r.Part(); p != nil { // cache reads do not count, as in the runner's budget
		p.Tokens += u.InputTokens + u.OutputTokens + u.CacheWriteTokens
	}
}

// stopClock adds the time of a run that ends now to its part.
func (r *Report) stopClock(now time.Time) {
	if p := r.Part(); p != nil && r.State == ReportRunning && r.StartedAt != nil {
		p.Worked += max(now.Sub(*r.StartedAt), 0)
	}
}

// EndPart records how the current part ended (code "": done). more: the report waits for a runner again, for its next part;
// otherwise it is to be ended (Finish, Fail).
func (r *Report) EndPart(code ReportError, reason string, now time.Time) (more bool, err error) {
	if err := r.need(ReportQueued, ReportRunning); err != nil {
		return false, err
	}
	p := r.Part()
	if p == nil {
		return false, fmt.Errorf("report %s has no part to end: %w", r.ID, ErrInvalidTransition)
	}
	r.stopClock(now)
	p.State = ReportPartDone
	if code != "" {
		p.State, p.Error, p.Reason = ReportPartFailed, code, cutUTF8(strings.TrimSpace(reason), MaxReasonLen)
	}
	r.UpdatedAt = now
	if r.Part() == nil {
		return false, nil
	}
	r.queue()
	r.QueuedAt = now
	return true, nil
}

// Outcome is how a report whose parts have ended ends: done when any part is, otherwise failed as its parts did.
func (r Report) Outcome() (code ReportError, reason string) {
	for _, p := range r.Parts {
		if p.State == ReportPartDone {
			return "", ""
		}
	}
	if len(r.Parts) == 1 {
		return r.Parts[0].Error, r.Parts[0].Reason
	}
	if len(r.Parts) > 0 {
		code = r.Parts[0].Error
	}
	return code, r.FailedReasons()
}

// FailedReasons names the parts that failed with their reasons, which are untrusted; "" when none did.
func (r Report) FailedReasons() string {
	var out []string
	for _, p := range r.Parts {
		if p.State == ReportPartFailed {
			out = append(out, p.Repository+": "+cutUTF8(p.Reason, max(MaxReasonLen/len(r.Parts)-len(p.Repository)-4, 0)))
		}
	}
	return strings.Join(out, "; ")
}

// LastRun is the runner and CLI of the report's latest run; "" when none ran.
func (r Report) LastRun() (runnerID, agent string) {
	if r.RunnerID != "" {
		return r.RunnerID, r.Agent
	}
	for _, p := range slices.Backward(r.Parts) {
		if p.RunnerID != "" {
			return p.RunnerID, p.Agent
		}
	}
	return "", ""
}

// FailedParts counts the parts that failed.
func (r Report) FailedParts() int {
	n := 0
	for _, p := range r.Parts {
		if p.State == ReportPartFailed {
			n++
		}
	}
	return n
}

// ReportFileStem is the title as a file name without an extension.
func ReportFileStem(title string) string {
	name := strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || strings.ContainsRune(`/\:*?"<>|`, c) {
			return ' '
		}
		return c
	}, title)
	name = strings.Trim(strings.Join(strings.Fields(name), " "), ". ")
	if name = strings.TrimRight(cutUTF8(name, maxDocumentName-len(".zip")), ". "); name == "" {
		return "report"
	}
	return name
}

// ReportDocumentPath is where a document lies in the report's archive.
func ReportDocumentPath(d ReportDocument) string { return d.Repository + "/" + d.Name }

type indexWords struct {
	about, archive, missing, partial string
	why                              map[ReportError]string
}

var indexEN = indexWords{about: "Repositories in this report: %d.", archive: "The documents are in the archive %s.",
	missing: "Not covered: ", partial: "Incomplete: ", why: map[ReportError]string{
		ReportErrTimeout: "the time ran out", ReportErrBudget: "the token budget ran out", ReportErrNotTaken: "no runner took it in time",
		ReportErrChangedFiles: "the run was stopped, it may only read", ReportErrRunnerLost: "the runner lost the run",
		ReportErrEmpty: "the AI wrote nothing", ReportErrStorage: "a document could not be saved",
		ReportErrRepository: "the repository is not in the project any more", ReportErrCheckout: "no access to the repository",
		ReportErrCLI: "the AI CLI failed"}}

var indexRU = indexWords{about: "Репозиториев в отчёте: %d.", archive: "Документы лежат в архиве %s.",
	missing: "Не вошёл: ", partial: "Не закончен: ", why: map[ReportError]string{
		ReportErrTimeout: "вышло время", ReportErrBudget: "закончился лимит токенов", ReportErrNotTaken: "ни один раннер не взял вовремя",
		ReportErrChangedFiles: "запуск остановлен, ему можно только читать", ReportErrRunnerLost: "раннер потерял запуск",
		ReportErrEmpty: "ИИ ничего не написал", ReportErrStorage: "документ не удалось сохранить",
		ReportErrRepository: "репозитория больше нет в проекте", ReportErrCheckout: "нет доступа к репозиторию",
		ReportErrCLI: "сбой AI CLI"}}

// ReportIndex is the table of contents of a report on several repositories, in the language of its brief: every repository
// with its documents and, when it failed, why. archive "": it lies in the archive itself and links to the documents.
// The title and the reasons are untrusted and already redacted.
func ReportIndex(r Report, docs []ReportDocument, archive string) string {
	w := indexEN
	if strings.ContainsFunc(r.Title+r.Brief, func(c rune) bool { return unicode.Is(unicode.Cyrillic, c) }) {
		w = indexRU
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n"+w.about+"\n", markdownText(r.Title), len(r.Parts))
	if archive != "" {
		fmt.Fprintf(&b, w.archive+"\n", codeSpan(archive))
	}
	for _, p := range r.Parts {
		fmt.Fprintf(&b, "\n## %s\n\n", markdownText(p.Repository))
		var list strings.Builder
		for _, d := range docs {
			switch {
			case d.Repository != p.Repository:
			case archive != "":
				fmt.Fprintf(&list, "- %s\n", codeSpan(ReportDocumentPath(d)))
			default:
				fmt.Fprintf(&list, "- [%s](%s/%s)\n", codeSpan(d.Name), d.Repository, url.PathEscape(d.Name))
			}
		}
		if p.State == ReportPartFailed {
			label := w.missing
			if list.Len() > 0 {
				label = w.partial
			}
			b.WriteString(label + w.why[p.Error])
			if p.Reason != "" {
				b.WriteString(" (" + codeSpan(p.Reason) + ")")
			}
			b.WriteString(".\n")
			if list.Len() > 0 {
				b.WriteString("\n")
			}
		}
		b.WriteString(list.String())
	}
	return b.String()
}

var markdownEscaper = strings.NewReplacer(`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "<", `\<`, ">", `\>`,
	"#", `\#`, "|", `\|`, "!", `\!`, "&", `\&`)

func markdownText(s string) string {
	return markdownEscaper.Replace(strings.Join(strings.Fields(s), " "))
}

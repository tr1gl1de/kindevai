package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
)

// Task lifecycle notifications (KIN-144). The workflow announces a task's events; the Alert Center keeps one notice
// per event and recipient, groups a user's notices of one task for GroupWindow into one Telegram message (latest
// first) and sends a user at most RateLimit messages per RateWindow, folding the rest into one digest.
const (
	GroupWindow = time.Minute
	RateWindow  = 10 * time.Minute
	RateLimit   = 20
	// maxArtifactNames is how many returned file names one line lists.
	maxArtifactNames = 5
)

// TaskEventKind is what happened to a task.
type TaskEventKind string

const (
	TaskEventCompleted        TaskEventKind = "completed"         // COMPLETED without a merge (KIN-62)
	TaskEventFailed           TaskEventKind = "failed"            // FAILED (KIN-62)
	TaskEventPROpened         TaskEventKind = "pr_opened"         // a pull request into dev was opened (KIN-36)
	TaskEventMerged           TaskEventKind = "merged"            // the change set was merged and the task completed
	TaskEventAwaitingApproval TaskEventKind = "awaiting_approval" // a plan revision waits for review and approval
	TaskEventPlanAnswer       TaskEventKind = "plan_answer"       // the AI answered in the plan chat
	TaskEventBlocked          TaskEventKind = "blocked"           // the task entered BLOCKED
	TaskEventReleasePR        TaskEventKind = "release_pr"        // a pull request into main/master is open (KIN-292)
	TaskEventReleasePRFailed  TaskEventKind = "release_pr_failed" // … could not be opened
	TaskEventArtifacts        TaskEventKind = "artifacts"         // the agent returned files (KIN-131…134)
	// KIN-389: the agent resolved a merge conflict with dev (Count/Names: the files), or stopped and asks a person
	// (Reason: why, as a code).
	TaskEventConflictResolved TaskEventKind = "conflict_resolved"
	TaskEventConflictStopped  TaskEventKind = "conflict_stopped"
	// A card of the built-in tracker got a new blocker (KIN-249). The notice's TaskID is the card's id.
	TaskEventCardBlocked   TaskEventKind = "card_blocked"    // someone put it into a blocked column
	TaskEventCardBlockedBy TaskEventKind = "card_blocked_by" // it waits for the open card BlockedBy
	// TaskEventDecision: the agent asked for a decision and the step waits for the owner (KIN-482; Question).
	TaskEventDecision TaskEventKind = "decision"
)

// Card reports an event about a tracker card, not a workflow task.
func (k TaskEventKind) Card() bool { return k == TaskEventCardBlocked || k == TaskEventCardBlockedBy }

var taskEventTypes = map[TaskEventKind]NotificationType{
	TaskEventCompleted:        NotifyTaskFinished,
	TaskEventFailed:           NotifyTaskFinished,
	TaskEventPROpened:         NotifyTaskPROpened,
	TaskEventMerged:           NotifyTaskMerged,
	TaskEventAwaitingApproval: NotifyTaskNeedsInput,
	TaskEventPlanAnswer:       NotifyTaskNeedsInput,
	TaskEventBlocked:          NotifyTaskBlocked,
	TaskEventReleasePR:        NotifyTaskPROpened,
	TaskEventReleasePRFailed:  NotifyTaskPROpened,
	TaskEventArtifacts:        NotifyArtifactReturned,
	TaskEventConflictResolved: NotifyTaskPROpened,
	TaskEventConflictStopped:  NotifyTaskBlocked,
	TaskEventCardBlocked:      NotifyTaskBlocked,
	TaskEventCardBlockedBy:    NotifyTaskBlocked,
	TaskEventDecision:         NotifyTaskNeedsInput,
}

// Type is the preference type that silences the event; ok is false for an unknown kind.
func (k TaskEventKind) Type() (NotificationType, bool) {
	t, ok := taskEventTypes[k]
	return t, ok
}

// Task reports a notification type about one task (its button opens the task).
func (t NotificationType) Task() bool {
	return slices.Contains([]NotificationType{NotifyTaskFinished, NotifyTaskPROpened, NotifyTaskMerged,
		NotifyTaskNeedsInput, NotifyTaskBlocked, NotifyArtifactReturned}, t)
}

// TaskEvent is one event of a task: only numbers and short codes, never free text from the CLI.
type TaskEvent struct {
	Kind        TaskEventKind `json:"kind"`
	PullRequest int           `json:"pullRequest,omitempty"` // pr_opened, merged (KIN-541)
	Base        string        `json:"base,omitempty"`        // release_pr: main or master
	Revision    int           `json:"revision,omitempty"`    // awaiting_approval
	Reason      string        `json:"reason,omitempty"`      // blocked: the reason category (runner, network, …)
	Count       int           `json:"count,omitempty"`       // artifacts
	Names       []string      `json:"names,omitempty"`       // artifacts: the file names
	Auto        []string      `json:"auto,omitempty"`        // merged: what happened without asking (KIN-291)
	// Unchecked are the merged pull requests that somebody merged on GitHub at another commit than the checked one (KIN-611).
	Unchecked   []UncheckedMerge `json:"unchecked,omitempty"`
	Artifacts   []string         `json:"artifacts,omitempty"`   // artifacts: their ids (KIN-134: the bot sends the files)
	Card        string           `json:"card,omitempty"`        // card events: the blocked card's key
	BlockedBy   string           `json:"blockedBy,omitempty"`   // card_blocked_by: the blocking card's key
	BlockedByID string           `json:"blockedById,omitempty"` // card_blocked_by: the blocking card's id
	// Summary is what was done, in the agent's words for the person (KIN-390): completed and merged only. Untrusted
	// model output: the message is plain text, links are removed and it is clipped to maxSummary.
	Summary string `json:"summary,omitempty"`
	// Question is the agent's decision question (KIN-482): untrusted like Summary, rendered by questionBlock.
	Question string `json:"question,omitempty"`
	// KIN-498: the decision request, its options (the agent's untrusted labels) and whether its message may offer them
	// as buttons (a choice on an L0/L1 plan; otherwise the owner answers in the app).
	DecisionID string           `json:"decisionId,omitempty"`
	Options    []DecisionOption `json:"options,omitempty"`
	InChat     bool             `json:"inChat,omitempty"`
}

// UncheckedMerge names the commit the platform checked and the one that was merged (SHAs).
type UncheckedMerge struct {
	PullRequest int    `json:"pullRequest"`
	Checked     string `json:"checked"`
	Merged      string `json:"merged"`
}

// maxSummary and maxQuestion bound the summary and a decision's question in one message, in characters; maxMessage
// keeps a message under Telegram's 4096.
const (
	maxSummary  = 1000
	maxQuestion = 500
	maxMessage  = 4000
)

// summaryBlock is the summary under a finished task's line: control characters but line breaks dropped. The producer
// (the workflow's notify adapter) has already removed what a chat would make a link.
func summaryBlock(l Language, s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
	if s == "" {
		return ""
	}
	s = clipRunes(s, maxSummary)
	if l == LangRU {
		return "\nЧто сделано:\n" + s
	}
	return "\nWhat was done:\n" + s
}

// questionBlock is a decision's question under its line (KIN-482): the agent's untrusted text as plain words — control
// characters but line breaks and bidirectional or invisible formatting characters dropped, whatever a chat would make
// a link defanged (again: the producer did it already), clipped to maxQuestion. The message is sent without a parse
// mode, so nothing in it is markup.
func questionBlock(l Language, s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s))
	if s == "" {
		return ""
	}
	s = clipRunes(plaintext.Defang(s), maxQuestion)
	if l == LangRU {
		return "\nВопрос:\n" + s
	}
	return "\nQuestion:\n" + s
}

// CardKey is the card a card event's link opens: where to act, as on the Blockers page.
func (e TaskEvent) CardKey() string {
	if e.Kind == TaskEventCardBlockedBy {
		return e.BlockedBy
	}
	return e.Card
}

var cardKeyRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}-[1-9][0-9]{0,8}$`)

// ValidCardKey reports a card key "<KEY>-<n>": it goes into links.
func ValidCardKey(s string) bool { return cardKeyRe.MatchString(s) }

// TaskNotice is one event waiting for (or already in) a recipient's message.
type TaskNotice struct {
	ID        int64
	Key       string // the event's key and the recipient: a redelivered event adds nothing
	UserID    string
	TaskID    string
	ProjectID string
	Title     string
	Event     TaskEvent
	CreatedAt time.Time
}

// NoticeGroup is a user's pending notices of one task, oldest first.
type NoticeGroup struct {
	UserID, TaskID string
	Notices        []TaskNotice
}

// Due reports whether the group's window has ended.
func (g NoticeGroup) Due(now time.Time) bool {
	return len(g.Notices) > 0 && !now.Before(g.Notices[0].CreatedAt.Add(GroupWindow))
}

// Events are the group's events, oldest first.
func (g NoticeGroup) Events() []TaskEvent {
	out := make([]TaskEvent, 0, len(g.Notices))
	for _, n := range g.Notices {
		out = append(out, n.Event)
	}
	return out
}

// GroupNotices groups notices (in id order) per user and task, in the order of each group's first notice. A decision
// request is a group of its own (KIN-498): its message carries its option buttons and is edited when it closes.
func GroupNotices(ns []TaskNotice) []NoticeGroup {
	var out []NoticeGroup
	at := map[[3]string]int{}
	for _, n := range ns {
		k := [3]string{n.UserID, n.TaskID, ""}
		if n.Event.Kind == TaskEventDecision && n.Event.DecisionID != "" {
			k[2] = n.Event.DecisionID
		}
		i, ok := at[k]
		if !ok {
			i = len(out)
			at[k] = i
			out = append(out, NoticeGroup{UserID: n.UserID, TaskID: n.TaskID})
		}
		out[i].Notices = append(out[i].Notices, n)
	}
	return out
}

// UserFlush is what one flush does for one user.
type UserFlush struct {
	Digest bool          // send the digest of the folded notices first
	Send   []NoticeGroup // one message each
	Fold   []NoticeGroup // over the cap: into the next digest
}

// PlanUserFlush decides a user's due groups given the messages sent to them in the last RateWindow and the
// notices folded so far: the digest goes first once there is room, then groups until the cap, the rest is folded.
func PlanUserFlush(due []NoticeGroup, sentInWindow, folded int) UserFlush {
	var p UserFlush
	room := RateLimit - sentInWindow
	if folded > 0 && room > 0 {
		p.Digest = true
		room--
	}
	for _, g := range due {
		if room > 0 {
			p.Send = append(p.Send, g)
			room--
		} else {
			p.Fold = append(p.Fold, g)
		}
	}
	return p
}

var blockReasons = map[Language]map[string]string{
	LangEN: {"runner": "no machine is available", "network": "the machine has no network access", "cli_limit": "the AI program hit its usage limit",
		"ci": "CI or the merge into dev failed", "approval": "an approval is needed", "agent": "no AI program is allowed for the step",
		"decision": "the agent asked a question"},
	LangRU: {"runner": "нет доступной машины", "network": "у машины нет доступа к сети", "cli_limit": "программа ИИ исчерпала лимит",
		"ci": "не прошёл CI или слияние в dev", "approval": "нужно одобрение", "agent": "для шага не включена ни одна программа ИИ",
		"decision": "агент задал вопрос"},
}

// waitLine says what a stopped task waits for (KIN-590). A wait for a person says so: it does not end by itself.
func waitLine(l Language, reason string) (string, bool) {
	why, ok := blockReasons[l][reason]
	if !ok {
		return "", false
	}
	person := slices.Contains([]string{"approval", "agent", "ci", "decision"}, reason)
	switch {
	case person && l == LangRU:
		return "ждёт человека: " + why, true
	case person:
		return "waits for a person: " + why, true
	case l == LangRU:
		return "ждёт: " + why, true
	}
	return "waits: " + why, true
}

func eventLine(l Language, e TaskEvent) string {
	ru := l == LangRU
	pick := func(en, r string) string {
		if ru {
			return r
		}
		return en
	}
	switch e.Kind {
	case TaskEventCompleted:
		return pick("Task completed.", "Задача выполнена.")
	case TaskEventFailed:
		return pick("Task failed: open it to see why.", "Не получилось: причина в приложении.")
	case TaskEventPROpened:
		return pick(fmt.Sprintf("Pull request #%d opened into dev.", e.PullRequest),
			fmt.Sprintf("Открыт пул-реквест #%d в dev.", e.PullRequest))
	case TaskEventMerged:
		if e.PullRequest > 0 { // KIN-541
			return pick(fmt.Sprintf("Merged into dev (pull request #%d): the task is done.", e.PullRequest),
				fmt.Sprintf("Слито в dev (пул-реквест #%d): задача выполнена.", e.PullRequest)) + autoLine(l, e.Auto) + uncheckedLines(l, e.Unchecked)
		}
		return pick("Merged into dev: the task is done.", "Слито в dev: задача выполнена.") + autoLine(l, e.Auto) + uncheckedLines(l, e.Unchecked)
	case TaskEventReleasePR:
		base := "main"
		if e.Base == "master" {
			base = e.Base
		}
		return pick(fmt.Sprintf("Pull request #%d into %s is ready: you merge it.", e.PullRequest, base),
			fmt.Sprintf("Пул-реквест #%d в %s готов: сливаете вы.", e.PullRequest, base))
	case TaskEventReleasePRFailed:
		return pick("The pull request into main could not be opened: see the audit log.",
			"Не удалось открыть пул-реквест в main: причина в журнале аудита.")
	case TaskEventAwaitingApproval:
		return pick(fmt.Sprintf("Plan version %d waits for review and approval.", e.Revision),
			fmt.Sprintf("Версия плана %d ждёт проверки и одобрения.", e.Revision))
	case TaskEventPlanAnswer:
		return pick("The agent answered in the plan discussion.", "Агент ответил в обсуждении плана.")
	case TaskEventBlocked:
		if line, ok := waitLine(l, e.Reason); ok { // a known category only: never free text
			return pick("The task ", "Задача ") + line + "."
		}
		return pick("The task has stopped and waits.", "Задача остановилась и ждёт.")
	case TaskEventArtifacts:
		names := make([]string, 0, maxArtifactNames)
		for i, n := range e.Names {
			if i == maxArtifactNames {
				names = append(names, "…")
				break
			}
			names = append(names, clip(n))
		}
		list := strings.Join(names, ", ")
		return pick(fmt.Sprintf("The agent returned %d files: %s.", e.Count, list),
			fmt.Sprintf("Агент вернул файлы, %d: %s.", e.Count, list))
	case TaskEventConflictResolved:
		n := max(e.Count, len(e.Names)) // a count only: file names stay folded in the app (owner decision)
		return pick(fmt.Sprintf("Dev changed the same files as this task (%d). The agent merged dev into the task's branch, "+
			"resolved the conflict, ran the tests and had it reviewed; pull request #%d runs CI again.", n, e.PullRequest),
			fmt.Sprintf("В dev поменяли те же файлы, что и эта задача (%d). Агент слил dev в ветку задачи, разрешил конфликт, "+
				"прогнал тесты и отдал на ревью; пул-реквест #%d снова проходит CI.", n, e.PullRequest))
	case TaskEventConflictStopped:
		why := conflictStops[l][e.Reason] // a known code only: never free text
		if why == "" {
			why = conflictStops[l]["failed"]
		}
		return pick("Merge conflict with dev: "+why+". Open the task to choose: let the agent resolve it anyway, or do it yourself.",
			"Конфликт слияния с dev: "+why+". Откройте задачу и выберите: пусть агент всё же разрешит его, или сделайте это сами.")
	case TaskEventDecision:
		if e.InChat && len(e.Options) > 0 { // KIN-498: the options are buttons under the message
			return pick("The agent waits for your answer: choose an option below or open the task.",
				"Агент ждёт вашего ответа: выберите вариант ниже или откройте задачу.") + questionBlock(l, e.Question)
		}
		return pick("The agent waits for your answer: open the task.",
			"Агент ждёт вашего ответа: откройте задачу.") + questionBlock(l, e.Question)
	case TaskEventCardBlocked:
		return pick("The card is blocked: open it to see what it needs.",
			"Карточка заблокирована: откройте её, чтобы узнать, что нужно.")
	case TaskEventCardBlockedBy:
		return pick("The card waits for "+clip(e.BlockedBy)+" to be finished.",
			"Карточка ждёт завершения "+clip(e.BlockedBy)+".")
	default:
		return pick("Task updated.", "Задача обновлена.")
	}
}

// conflictStops words why the agent stopped on a merge conflict (KIN-389), by code.
var conflictStops = map[Language]map[string]string{
	LangEN: {"too_large": "it is too large for the agent to resolve by itself",
		"protected": "it touches protected, generated or binary files", "failed": "the agent could not resolve it",
		"rounds": "the agent already resolved conflicts of this pull request three times", "no_runner": "no machine can merge"},
	LangRU: {"too_large": "он слишком большой, чтобы агент разрешал его сам",
		"protected": "он затрагивает защищённые, сгенерированные или бинарные файлы", "failed": "агент не смог его разрешить",
		"rounds": "агент уже трижды разрешал конфликты этого пул-реквеста", "no_runner": "ни одна машина не умеет сливать"},
}

var autoActions = map[Language]map[string]string{
	LangEN: {"start": "the plan started", "merge": "the merge into dev", "merge_without_ci": "the merge without CI"},
	LangRU: {"start": "запуск плана", "merge": "слияние в dev", "merge_without_ci": "слияние без CI"},
}

// autoLine says what nobody was asked about, known codes only.
func autoLine(l Language, auto []string) string {
	var done []string
	for _, a := range auto {
		if s, ok := autoActions[l][a]; ok {
			done = append(done, s)
		}
	}
	switch {
	case len(done) == 0:
		return ""
	case l == LangRU:
		return " Без вашего одобрения: " + strings.Join(done, ", ") + "."
	}
	return " Without your approval: " + strings.Join(done, ", ") + "."
}

// maxUnchecked bounds the unchecked merges a message names.
const maxUnchecked = 5

var commitRe = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// uncheckedLines says which commits of a merge made on GitHub were not checked by the platform. Commits only: anything else in
// their place is left out.
func uncheckedLines(l Language, ms []UncheckedMerge) string {
	var b strings.Builder
	for i, m := range ms {
		if i == maxUnchecked {
			b.WriteString("\n…")
			break
		}
		if !commitRe.MatchString(m.Checked) || !commitRe.MatchString(m.Merged) {
			if l == LangRU {
				fmt.Fprintf(&b, "\nПул-реквест #%d слит на GitHub не на том коммите, который проверил Kindevai.", m.PullRequest)
			} else {
				fmt.Fprintf(&b, "\nPull request #%d was merged on GitHub at another commit than the one Kindevai checked.", m.PullRequest)
			}
			continue
		}
		checked, merged := m.Checked[:7], m.Merged[:7]
		if l == LangRU {
			fmt.Fprintf(&b, "\nПул-реквест #%d слит на GitHub на коммите %s. Kindevai проверил %s, коммиты после него не проверял.",
				m.PullRequest, merged, checked)
		} else {
			fmt.Fprintf(&b, "\nPull request #%d was merged on GitHub at commit %s. Kindevai checked %s, not the commits after it.",
				m.PullRequest, merged, checked)
		}
	}
	return b.String()
}

// RenderTaskEvents is one message about a task's events (given oldest first, listed latest first).
func RenderTaskEvents(l Language, title, project string, events []TaskEvent) string {
	l = lang(l)
	title, project = clip(title), clip(project)
	if project == "" {
		project = "—"
	}
	var b strings.Builder
	b.WriteString(title)
	if l == LangRU {
		b.WriteString("\nПроект: " + project)
	} else {
		b.WriteString("\nProject: " + project)
	}
	summarized := false // KIN-390: only the newest summary, so grouped events stay one readable message
	for i := len(events) - 1; i >= 0; i-- {
		b.WriteString("\n• " + eventLine(l, events[i]))
		if k := events[i].Kind; !summarized && (k == TaskEventCompleted || k == TaskEventMerged) {
			if block := summaryBlock(l, events[i].Summary); block != "" {
				b.WriteString(block)
				summarized = true
			}
		}
	}
	return clipRunes(b.String(), maxMessage)
}

// RenderDigest is the message that stands for n task updates folded by the rate cap.
func RenderDigest(l Language, n int) string {
	if lang(l) == LangRU {
		return fmt.Sprintf("И ещё %d обновлений задач за последние минуты. Откройте список задач.", n)
	}
	return fmt.Sprintf("And %d more task updates in the last minutes. Open the task list.", n)
}

// CardButtonLabel is the label of the button opening the card where to act (KIN-249).
func CardButtonLabel(l Language, key string) string {
	if lang(l) == LangRU {
		return "Открыть " + key
	}
	return "Open " + key
}

// WebButtonLabel is the label of the button opening the task in the browser.
func WebButtonLabel(l Language) string {
	if lang(l) == LangRU {
		return "Открыть в браузере"
	}
	return "Open in browser"
}

// DigestButtonLabel is the label of the digest's button opening the task list.
func DigestButtonLabel(l Language) string {
	if lang(l) == LangRU {
		return "Открыть задачи"
	}
	return "Open tasks"
}

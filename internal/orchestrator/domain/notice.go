package domain

import (
	"encoding/json"
	"fmt"
)

// NoticeCode says what a platform message reports (KIN-572), so a client can word it in its own language. The set is
// closed: free text never becomes a code.
type NoticeCode string

// NoticeWithheld (KIN-652) stands for an answer of the main chat that was written from a project its owner may no longer
// manage. It is made when the chat is read, never stored.
const NoticeWithheld NoticeCode = "withheld"

// Codes of platform messages.
const (
	NoticeTaskMerged    NoticeCode = "task_merged"
	NoticeTaskCompleted NoticeCode = "task_completed"
	NoticeTaskFailed    NoticeCode = "task_failed"
	NoticePROpened      NoticeCode = "pr_opened"
	NoticeRunFailed     NoticeCode = "run_failed"
	NoticeStopped       NoticeCode = "stopped" // a person stopped the answer (KIN-576); no parameters
	// NoticeUncovered (KIN-698) marks the line naming the projects an answer left out: its text holds project names, so
	// it is shown as plain text; no parameters.
	NoticeUncovered NoticeCode = "uncovered"
	// A report asked for in the chat (KIN-704): Params.Report names it.
	NoticeReportStarted NoticeCode = "report_started"
	NoticeReportDone    NoticeCode = "report_done"
	NoticeReportFailed  NoticeCode = "report_failed"
	// The platform's replies to a command of the chat (command.go): Params.Command names it.
	NoticeCommandHelp        NoticeCode = "command_help"
	NoticeCommandUnknown     NoticeCode = "command_unknown"     // no such command: Params.Command is the name that was typed
	NoticeCommandUnavailable NoticeCode = "command_unavailable" // a project's command, typed in a main chat
	NoticeCommandUsage       NoticeCode = "command_usage"       // the command needs a text after its name
	NoticeCommandHeld        NoticeCode = "command_held"        // what was asked waits for the person's tap on its card
	NoticeCommandTasks       NoticeCode = "command_tasks"       // Params.Tasks, newest first
	NoticeCommandWaiting     NoticeCode = "command_waiting"     // Params.Tasks that wait for a person
	// NoticeChatCleared: from here on the CLI is told nothing of what was said before; the history stays in the chat.
	NoticeChatCleared NoticeCode = "chat_cleared"
)

func (c NoticeCode) known() bool {
	switch c {
	case NoticeTaskMerged, NoticeTaskCompleted, NoticeTaskFailed, NoticePROpened, NoticeRunFailed, NoticeStopped, NoticeUncovered,
		NoticeReportStarted, NoticeReportDone, NoticeReportFailed:
		return true
	}
	return c.Command()
}

// Command reports the platform's reply to a command of the chat.
func (c NoticeCode) Command() bool {
	switch c {
	case NoticeCommandHelp, NoticeCommandUnknown, NoticeCommandUnavailable, NoticeCommandUsage, NoticeCommandHeld, NoticeCommandTasks,
		NoticeCommandWaiting, NoticeChatCleared:
		return true
	}
	return false
}

// RunFailure is why an orchestrator run ended without an answer.
type RunFailure string

// Reasons of a failed run.
const (
	FailNoRunner     RunFailure = "no_runner"
	FailNoAgent      RunFailure = "no_agent" // no AI CLI can answer (KIN-653, a main chat's waiting run)
	FailTimeout      RunFailure = "timeout"
	FailChangedFiles RunFailure = "changed_files"
	FailAgent        RunFailure = "agent_failed" // the runner or its CLI reported a failure: Untrusted.Detail has its words
)

// Limits of a notice's free text, in characters.
const (
	MaxNoticeLine    = 200 // a title or a detail
	MaxNoticeSummary = 2000
)

// Notice is a platform message as data. The zero value is none: the message is its text only.
type Notice struct {
	Code   NoticeCode
	Params NoticeParams
}

// NoticeParams are a notice's parameters, stored and served as this JSON. Everything outside Untrusted is the
// platform's own value.
type NoticeParams struct {
	TaskID      string     `json:"taskId,omitempty"`
	PullRequest int        `json:"pullRequest,omitempty"`
	Reason      RunFailure `json:"reason,omitempty"`
	// Retrying (run_failed only): the platform runs the messages again by itself.
	Retrying *bool `json:"retrying,omitempty"`
	// Asked (run_failed only) is the Seq of the newest message the failed run was to answer (KIN-702).
	Asked int64 `json:"asked,omitempty"`
	// Report (report_* only) is stored here and served as the message's own fields.
	Report *ReportRef `json:"report,omitempty"`
	// Command (command_* and chat_cleared) is the command's name; Tasks (command_tasks, command_waiting) what it lists,
	// whose titles are untrusted text, and More that others were left out.
	Command   string         `json:"command,omitempty"`
	Tasks     []CommandTask  `json:"tasks,omitempty"`
	More      bool           `json:"more,omitempty"`
	Untrusted *UntrustedText `json:"untrusted,omitempty"`
}

// UntrustedText is what people, the agent or the runner wrote: bounded, shown as plain text and never interpreted.
type UntrustedText struct {
	Title   string `json:"title,omitempty"`
	Summary string `json:"summary,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

func untrusted(u UntrustedText) *UntrustedText {
	if u == (UntrustedText{}) {
		return nil
	}
	return &u
}

// TaskNotice reports what happened to a task. title and summary are untrusted.
func TaskNotice(code NoticeCode, taskID string, pullRequest int, title, summary string) Notice {
	return Notice{Code: code, Params: NoticeParams{TaskID: taskID, PullRequest: pullRequest,
		Untrusted: untrusted(UntrustedText{Title: plainLine(title), Summary: plain(summary, MaxNoticeSummary)})}}
}

// RunFailedNotice reports a run that ended without an answer. detail is the runner's untrusted text.
func RunFailedNotice(reason RunFailure, detail string, retrying bool) Notice {
	return Notice{Code: NoticeRunFailed, Params: NoticeParams{Reason: reason, Retrying: &retrying,
		Untrusted: untrusted(UntrustedText{Detail: plainLine(detail)})}}
}

// Encode returns the stored form ("" and "" for none); a code outside the set is an error.
func (n Notice) Encode() (code, params string, err error) {
	if n.Code == "" {
		return "", "", nil
	}
	if !n.Code.known() {
		return "", "", fmt.Errorf("unknown notice code: %w", ErrInvalidMessage)
	}
	b, err := json.Marshal(n.Params)
	if err != nil {
		return "", "", fmt.Errorf("encoding notice: %w", err)
	}
	return string(n.Code), string(b), nil
}

// DecodeNotice reads the stored form. An old row, an unknown code or damaged parameters give no notice: the message
// still has its text.
func DecodeNotice(code, params string) Notice {
	n := Notice{Code: NoticeCode(code)}
	if !n.Code.known() || json.Unmarshal([]byte(params), &n.Params) != nil {
		return Notice{}
	}
	return n
}

// plain is clean text cut to limit characters.
func plain(s string, limit int) string {
	r := []rune(clean(s))
	return string(r[:min(len(r), limit)])
}

// plainLine is clean text of one line, for a title or a detail.
func plainLine(s string) string {
	return plain(line(s), MaxNoticeLine)
}

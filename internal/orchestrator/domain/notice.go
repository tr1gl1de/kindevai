package domain

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

// NoticeCode says what a platform message reports (KIN-572), so a client can word it in its own language. The set is
// closed: free text never becomes a code.
type NoticeCode string

// Codes of platform messages.
const (
	NoticeTaskMerged    NoticeCode = "task_merged"
	NoticeTaskCompleted NoticeCode = "task_completed"
	NoticeTaskFailed    NoticeCode = "task_failed"
	NoticePROpened      NoticeCode = "pr_opened"
	NoticeRunFailed     NoticeCode = "run_failed"
	NoticeStopped       NoticeCode = "stopped" // a person stopped the answer (KIN-576); no parameters
)

func (c NoticeCode) known() bool {
	switch c {
	case NoticeTaskMerged, NoticeTaskCompleted, NoticeTaskFailed, NoticePROpened, NoticeRunFailed, NoticeStopped:
		return true
	}
	return false
}

// RunFailure is why an orchestrator run ended without an answer.
type RunFailure string

// Reasons of a failed run.
const (
	FailNoRunner     RunFailure = "no_runner"
	FailTimeout      RunFailure = "timeout"
	FailChangedFiles RunFailure = "changed_files"
	FailAgent        RunFailure = "agent_failed" // the runner or its CLI reported a failure: Untrusted.Detail has its words
)

// Limits of a notice's free text, in characters.
const (
	MaxNoticeTitle   = 200
	MaxNoticeSummary = 2000
	MaxNoticeDetail  = 200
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
	Retrying  *bool          `json:"retrying,omitempty"`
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
		Untrusted: untrusted(UntrustedText{Title: plainLine(title, MaxNoticeTitle), Summary: plain(summary, MaxNoticeSummary)})}}
}

// RunFailedNotice reports a run that ended without an answer. detail is the runner's untrusted text.
func RunFailedNotice(reason RunFailure, detail string, retrying bool) Notice {
	return Notice{Code: NoticeRunFailed, Params: NoticeParams{Reason: reason, Retrying: &retrying,
		Untrusted: untrusted(UntrustedText{Detail: plainLine(detail, MaxNoticeDetail)})}}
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

// invisible reports the characters dropped from untrusted text: bidi controls, zero-width space, word joiner and BOM. The
// joiners that writing systems and emoji need (U+200C, U+200D) stay. The same set as in a pull request's text
// (workflow/domain).
func invisible(r rune) bool {
	switch {
	case r == '\u061c', r == '\u200e', r == '\u200f', r >= '\u202a' && r <= '\u202e', r >= '\u2066' && r <= '\u2069',
		r == '\u200b', r == '\u2060', r == '\ufeff':
		return true
	}
	return false
}

// plain drops control characters except line breaks, and invisible ones, and cuts s to limit characters.
func plain(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case invisible(r):
			return -1
		case unicode.IsControl(r) && r != '\n':
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	r := []rune(strings.TrimSpace(s))
	return string(r[:min(len(r), limit)])
}

func plainLine(s string, limit int) string {
	return plain(strings.Join(strings.Fields(s), " "), limit)
}

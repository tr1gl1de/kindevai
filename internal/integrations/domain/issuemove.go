package domain

import (
	"strings"
	"time"
)

// IssueMove is a card moved on the board of a YouTrack project (KIN-381): a wish until YouTrack has taken it.
type IssueMove struct {
	ProjectID string
	IssueID   string
	Key       string // the outbox message that carries it
	From, To  string // states
	// Refused is why YouTrack did not take it, as the code of a failed write; "" while it is on its way. Detail is
	// YouTrack's own sentence (untrusted text, one line), e.g. of a workflow rule.
	Refused string
	Detail  string
	By      string
	At      time.Time
}

// StateCommand is the YouTrack command that sets the field to the state; ok is false for names a command cannot carry.
func StateCommand(field, state string) (string, bool) {
	if field == "" {
		field = "State"
	}
	if state == "" || strings.ContainsAny(field+state, "{}") || OneLine(field+state) != field+state {
		return "", false
	}
	return field + " {" + state + "}", true
}

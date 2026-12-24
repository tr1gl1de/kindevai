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

// RefusalShownFor is how long a refused move is told on its card (KIN-641): after a day it is old news, and the card shows
// what YouTrack has.
const RefusalShownFor = 24 * time.Hour

// Stale reports a refusal that is not told any more.
func (m IssueMove) Stale(now time.Time) bool {
	return m.Refused != "" && now.Sub(m.At) >= RefusalShownFor
}

// Settable reports whether the state can be given to YouTrack; field may be "" (the issue's state field).
func Settable(field, state string) bool {
	return state != "" && !strings.ContainsAny(field+state, "{}") && OneLine(field+state) == field+state
}

// StateCommand is the YouTrack command that sets the field to the state, for the fields that cannot be set directly
// (KIN-641). No braces around the value: YouTrack's command parser does not take them.
func StateCommand(field, state string) (string, bool) {
	if field == "" || !Settable(field, state) {
		return "", false
	}
	return field + " " + state, true
}

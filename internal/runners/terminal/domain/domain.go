// Package domain holds the Control Plane's rules for the runner terminal (KIN-139, KB KIN-A-29 §3): who may open a
// session, how many may be open at once and when an open session ends. The shell itself runs on the runner
// (internal/runner/terminal, KIN-138); the Control Plane only brokers the bytes and enforces the same limits.
package domain

import (
	"errors"
	"time"
)

// Default limits (KB KIN-A-29 §3), enforced on the Control Plane as well as on the runner.
const (
	IdleTimeout  = 15 * time.Minute // without input
	MaxDuration  = 60 * time.Minute // from open
	WarnBefore   = time.Minute      // the client is warned this long before the session is ended
	PerRunner    = 1                // open sessions per runner
	PerUser      = 2                // open sessions per Owner
	MaxSessionID = 64
)

// Close reasons the Control Plane adds to the runner's terminal.exit reasons (protocol.Terminal*).
const (
	ReasonClosed     = "closed"       // the client closed the session
	ReasonIdle       = "idle_timeout" // no input for Limits.Idle
	ReasonMax        = "max_duration" // Limits.Max since open
	ReasonKilled     = "killed"       // an Owner ended it from the runner page
	ReasonLinkLost   = "link_lost"    // the runner's connection ended
	ReasonFailed     = "failed"       // the session could not be started or broke (protocol violation, write failure)
	ReasonShutdown   = "shutdown"     // the Control Plane is stopping
	ReasonOverflow   = "overflow"     // the runner sent more output than the flow-control window allows
	ReasonClientGone = "client_gone"  // the client's connection broke
)

// Errors of the use cases; the HTTP adapter maps them to status codes.
var (
	ErrForbidden   = errors.New("only an Owner may use the runner terminal")
	ErrNotFound    = errors.New("runner or terminal session not found")
	ErrOffline     = errors.New("the runner is not connected")
	ErrUnavailable = errors.New("the runner's terminal is not enabled (ai-runner run --allow-terminal)")
	ErrRunnerBusy  = errors.New("a terminal session is already open on this runner")
	ErrUserBusy    = errors.New("too many open terminal sessions for this user")
	ErrInvalidSize = errors.New("invalid terminal size")
	ErrRecording   = errors.New("the terminal session cannot be recorded")
)

// Limits bound terminal sessions.
type Limits struct {
	Idle      time.Duration
	Max       time.Duration
	Warn      time.Duration
	PerRunner int
	PerUser   int
}

// DefaultLimits are the KB's limits.
func DefaultLimits() Limits {
	return Limits{Idle: IdleTimeout, Max: MaxDuration, Warn: WarnBefore, PerRunner: PerRunner, PerUser: PerUser}
}

// Session is the Control Plane's view of one open terminal session.
type Session struct {
	ID         string
	RunnerID   string
	Connection string // the runner connection it lives on (the grant is bound to it)
	UserID     string
	Login      string
	ClientIP   string
	Cols, Rows int
	OpenedAt   time.Time
	LastInput  time.Time
	BytesIn    int64 // input bytes sent to the shell
	BytesOut   int64 // output bytes delivered to the client
}

// Deadline is when the session ends unless input arrives: the earlier of the idle and the maximum limit, and the
// reason it would end with.
func (s Session) Deadline(l Limits) (time.Time, string) {
	idle, limit := s.LastInput.Add(l.Idle), s.OpenedAt.Add(l.Max)
	if idle.Before(limit) {
		return idle, ReasonIdle
	}
	return limit, ReasonMax
}

// Verdict is what a check of an open session decided.
type Verdict struct {
	End      string        // non-empty: end the session with this reason
	Warn     bool          // warn the client that the session ends in Remaining
	Deadline time.Time     // the deadline the warning is about (warn once per deadline)
	Reason   string        // the reason the deadline would end it with
	Left     time.Duration // time left until the deadline
}

// Check evaluates the session at now; warned is the deadline the client was last warned about.
func (s Session) Check(now time.Time, l Limits, warned time.Time) Verdict {
	d, reason := s.Deadline(l)
	if !now.Before(d) {
		return Verdict{End: reason, Deadline: d, Reason: reason}
	}
	left := d.Sub(now)
	return Verdict{Warn: left <= l.Warn && !d.Equal(warned), Deadline: d, Reason: reason, Left: left}
}

// Admit checks whether user may open one more session on runner, given the sessions open now.
func Admit(open []Session, runnerID, userID string, l Limits) error {
	var onRunner, ofUser int
	for _, s := range open {
		if s.RunnerID == runnerID {
			onRunner++
		}
		if s.UserID == userID {
			ofUser++
		}
	}
	switch {
	case onRunner >= l.PerRunner:
		return ErrRunnerBusy
	case ofUser >= l.PerUser:
		return ErrUserBusy
	}
	return nil
}

// Size bounds (protocol.MaxTerminalCols/Rows).
const maxSize = 1000

// ValidSize reports whether cols × rows is a usable terminal size.
func ValidSize(cols, rows int) bool {
	return cols > 0 && rows > 0 && cols <= maxSize && rows <= maxSize
}

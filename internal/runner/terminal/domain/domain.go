// Package domain holds the rules of the runner terminal (KIN-138, KB KIN-A-29 §3): session limits, grant expiry and
// the shell's scrubbed environment. The terminal is an Owner's shell on the runner host outside any task sandbox;
// this context deliberately shares nothing with the session (executor/agents), egress and workspace contexts.
package domain

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Exit reasons the runner decides itself (the wire values of protocol.TerminalIdle / TerminalMaxDuration).
const (
	ReasonIdle = "idle_timeout"
	ReasonMax  = "max_duration"
)

// Session limits (KB KIN-A-29): enforced on the runner as well as on the Control Plane.
const (
	DefaultSessions = 1
	MaxSessions     = 3
	IdleLimit       = 15 * time.Minute
	MaxDuration     = 60 * time.Minute
	// HangupGrace is how long a session's processes get between SIGHUP and SIGKILL.
	HangupGrace = 5 * time.Second
	// ClockSkew tolerated between the Control Plane's grant expiry and the runner's clock.
	ClockSkew = 2 * time.Minute
)

// ErrSessions: --terminal-sessions is out of range.
var ErrSessions = fmt.Errorf("terminal sessions must be 1 to %d", MaxSessions)

// ErrGrantExpired: the grant's expiry has passed or lies further ahead than one session can last.
var ErrGrantExpired = errors.New("terminal grant expired or out of range")

// Limits bound the runner's terminal sessions.
type Limits struct {
	MaxSessions int           // concurrent sessions
	Idle        time.Duration // without input
	Max         time.Duration // from open
	Grace       time.Duration // SIGHUP → SIGKILL
	Skew        time.Duration // tolerated clock skew on grant expiry
}

// NewLimits returns the default limits with n concurrent sessions (0: the default 1; at most 3).
func NewLimits(n int) (Limits, error) {
	if n == 0 {
		n = DefaultSessions
	}
	if n < 1 || n > MaxSessions {
		return Limits{}, ErrSessions
	}
	return Limits{MaxSessions: n, Idle: IdleLimit, Max: MaxDuration, Grace: HangupGrace, Skew: ClockSkew}, nil
}

// CheckExpiry accepts a grant expiring at exp (unix seconds) when it has not passed (within the skew) and is not
// further ahead than a whole session; it returns the session's deadline: the earlier of now+Max and the grant's
// expiry plus the skew.
func (l Limits) CheckExpiry(now time.Time, exp int64) (time.Time, error) {
	e := time.Unix(exp, 0)
	if now.After(e.Add(l.Skew)) || e.After(now.Add(l.Max+l.Skew)) {
		return time.Time{}, ErrGrantExpired
	}
	deadline := now.Add(l.Max)
	if g := e.Add(l.Skew); g.Before(deadline) {
		deadline = g
	}
	return deadline, nil
}

// End reports whether a session must end at now: no input since lastInput for the idle limit, or its deadline
// passed.
func (l Limits) End(now, lastInput, deadline time.Time) (string, bool) {
	switch {
	case !now.Before(deadline):
		return ReasonMax, true
	case now.Sub(lastInput) >= l.Idle:
		return ReasonIdle, true
	}
	return "", false
}

// ValidSize reports whether a terminal size is acceptable.
func ValidSize(cols, rows int) bool { return cols >= 1 && cols <= 1000 && rows >= 1 && rows <= 1000 }

// shellVars are the only variables a terminal shell inherits from the runner: identity, locale, time zone and
// PATH. Everything else (KINDEV_*, proxy settings with credentials, API keys, SSH agent, systemd sockets and
// credential directories) is dropped, so the runner's secrets are never in the shell's environment.
var shellVars = []string{"HOME", "USER", "LOGNAME", "PATH", "LANG", "TZ"}

// DefaultPath is the shell's PATH when the runner has none.
const DefaultPath = "/usr/local/bin:/usr/bin:/bin"

// ShellEnv builds the shell's environment from the runner's (lookup) by allowlist, with SHELL and TERM set and the
// standard LC_* locale variables kept.
func ShellEnv(lookup func(string) (string, bool), shell string) []string {
	env := []string{"SHELL=" + shell, "TERM=xterm-256color"}
	for _, k := range append(append([]string{}, shellVars...), lcVars...) {
		if v, ok := lookup(k); ok && v != "" && !strings.ContainsRune(v, 0) {
			env = append(env, k+"="+v)
		} else if k == "PATH" {
			env = append(env, "PATH="+DefaultPath)
		}
	}
	return env
}

var lcVars = []string{"LC_ALL", "LC_CTYPE", "LC_COLLATE", "LC_MESSAGES", "LC_MONETARY", "LC_NUMERIC", "LC_TIME"}

// LoginArgv0 is argv[0] that makes a shell a login shell ("-bash").
func LoginArgv0(shell string) string { return "-" + filepath.Base(shell) }

// Bucket is a token bucket bounding a session's output to Rate bytes/s with bursts of at most Burst bytes: a quiet
// session does not save up credit for a later flood (Rate 0: no limit).
type Bucket struct {
	Rate, Burst int64
	tokens      int64
	last        time.Time
}

// Take spends n bytes at now and returns how long the sender must wait before sending more.
func (b *Bucket) Take(n int64, now time.Time) time.Duration {
	if b.Rate <= 0 {
		return 0
	}
	if b.last.IsZero() {
		b.tokens, b.last = b.Burst, now
	}
	if el := now.Sub(b.last); el > 0 {
		b.tokens = min(b.Burst, b.tokens+int64(el)*b.Rate/int64(time.Second))
		b.last = now
	}
	b.tokens -= n
	if b.tokens >= 0 {
		return 0
	}
	return time.Duration(-b.tokens * int64(time.Second) / b.Rate)
}

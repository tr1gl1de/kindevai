package protocol

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// Runner terminal (KIN-138, KB KIN-A-29 §3). An Owner's shell on the runner host, OUTSIDE any task sandbox, carried
// over the runner's existing outbound WSS. It is off unless the runner was started with `ai-runner run
// --allow-terminal`: no message of the Control Plane can switch it on, and a runner without the flag answers every
// terminal.open with terminal.exit{reason: disabled} and logs the attempt locally.
//
// Every Control Plane → runner message carries the session's grant: an Ed25519 signature of the Control Plane's
// terminal key over TerminalGrantTranscript (runner, connection, session, user, expiry). The public key arrives in
// runner.authorized (Authorized.TerminalKey). A session id is single use on the runner.
//
// Flow control: the runner keeps at most TerminalWindow output bytes unacknowledged (terminal.ack carries the
// cumulative offset the Control Plane received) and sends chunks of at most TerminalChunk, so a flood such as
// `cat /dev/urandom` blocks the shell on its pty instead of starving the attempt events on the same link.
const (
	TypeTerminalOpen   = "terminal.open"   // server → runner: TerminalOpen
	TypeTerminalInput  = "terminal.input"  // server → runner: TerminalInput (keystrokes)
	TypeTerminalResize = "terminal.resize" // server → runner: TerminalResize
	TypeTerminalAck    = "terminal.ack"    // server → runner: TerminalAck (output flow control)
	TypeTerminalClose  = "terminal.close"  // server → runner: TerminalClose
	TypeTerminalOutput = "terminal.output" // runner → server: TerminalOutput
	TypeTerminalExit   = "terminal.exit"   // runner → server: TerminalExit, once per session (also for a refusal)
)

// TerminalMessage reports whether typ is a terminal message type (the runner routes all of them to its terminal
// handler, enabled or not).
func TerminalMessage(typ string) bool { return strings.HasPrefix(typ, "terminal.") }

// Terminal bounds.
const (
	TerminalWindow   = 64 << 10 // unacknowledged output bytes in flight per session
	TerminalChunk    = 8 << 10  // output bytes per terminal.output
	MaxTerminalInput = 16 << 10 // input bytes per terminal.input
	MaxTerminalCols  = 1000
	MaxTerminalRows  = 1000
)

// Reasons of terminal.exit.
const (
	TerminalExited      = "exited"       // the shell exited; Code is its status
	TerminalClosed      = "closed"       // terminal.close
	TerminalIdle        = "idle_timeout" // no input for the idle limit (15 min)
	TerminalMaxDuration = "max_duration" // the session limit (60 min) or the grant's expiry
	TerminalDisabled    = "disabled"     // the runner was not started with --allow-terminal
	TerminalRefused     = "refused"      // missing, forged, expired or reused grant; invalid open
	TerminalBusy        = "busy"         // the runner's concurrent-session limit
	TerminalFailed      = "failed"       // the shell could not be started
	TerminalLinkLost    = "link_lost"    // the runner's connection ended or the runner is stopping (logged only)
)

// TerminalGrant authorizes one session; the Control Plane copies it into every message of the session.
type TerminalGrant struct {
	User      string `json:"user"`      // the Control Plane user who opened the session (logged by the runner)
	ExpiresAt int64  `json:"expiresAt"` // unix seconds
	Signature string `json:"signature"` // standard base64 Ed25519 signature over TerminalGrantTranscript
}

// TerminalOpen is the payload of terminal.open.
type TerminalOpen struct {
	Session string        `json:"session"`
	Grant   TerminalGrant `json:"grant"`
	Cols    int           `json:"cols"`
	Rows    int           `json:"rows"`
}

// TerminalInput is the payload of terminal.input; Data is base64 in JSON.
type TerminalInput struct {
	Session string        `json:"session"`
	Grant   TerminalGrant `json:"grant"`
	Data    []byte        `json:"data"`
}

// TerminalResize is the payload of terminal.resize.
type TerminalResize struct {
	Session string        `json:"session"`
	Grant   TerminalGrant `json:"grant"`
	Cols    int           `json:"cols"`
	Rows    int           `json:"rows"`
}

// TerminalAck is the payload of terminal.ack: Offset is the cumulative count of output bytes received.
type TerminalAck struct {
	Session string        `json:"session"`
	Grant   TerminalGrant `json:"grant"`
	Offset  int64         `json:"offset"`
}

// TerminalClose is the payload of terminal.close.
type TerminalClose struct {
	Session string        `json:"session"`
	Grant   TerminalGrant `json:"grant"`
}

// TerminalOutput is the payload of terminal.output: Data (base64 in JSON) starts at byte Offset of the session's
// output.
type TerminalOutput struct {
	Session string `json:"session"`
	Offset  int64  `json:"offset"`
	Data    []byte `json:"data"`
}

// TerminalExit is the payload of terminal.exit.
type TerminalExit struct {
	Session string `json:"session"`
	Reason  string `json:"reason"`
	Code    int    `json:"code"` // the shell's exit status for TerminalExited, else -1
}

// TerminalGrantContext domain-separates the grant transcript from every other signature.
// v2 (KIN-139) adds the runner's connection: a grant is valid only on the connection it was signed for, so a
// terminal.open recorded on an earlier connection cannot be replayed after the runner reconnected or restarted.
const TerminalGrantContext = "kindevai-terminal-grant/2"

// ErrTerminalGrant: a terminal grant is missing, malformed or its signature does not verify.
var ErrTerminalGrant = errors.New("invalid terminal grant")

// TerminalGrantFields are the values the Control Plane signs.
type TerminalGrantFields struct {
	RunnerID string
	// Connection is the runner connection the session is opened on: runner.authorized's SessionID (KIN-139).
	Connection string
	Session    string
	User       string
	ExpiresAt  int64
}

// TerminalGrantTranscript is the canonical signed payload, one field per line in this order:
//
//	kindevai-terminal-grant/2\n<runner_id>\n<connection>\n<session>\n<user>\n<expiry_unix>
//
// No field may be empty, longer than MaxIDLen or contain control characters, so the encoding is unambiguous.
func TerminalGrantTranscript(f TerminalGrantFields) ([]byte, error) {
	for _, v := range []struct{ name, val string }{{"runnerId", f.RunnerID}, {"connection", f.Connection},
		{"session", f.Session}, {"user", f.User}} {
		if v.val == "" || len(v.val) > MaxIDLen || strings.IndexFunc(v.val, unicode.IsControl) >= 0 {
			return nil, fmt.Errorf("%w: %s", ErrAuthField, v.name)
		}
	}
	if f.ExpiresAt <= 0 {
		return nil, fmt.Errorf("%w: expiresAt", ErrAuthField)
	}
	return []byte(strings.Join([]string{TerminalGrantContext, f.RunnerID, f.Connection, f.Session, f.User,
		strconv.FormatInt(f.ExpiresAt, 10)}, "\n")), nil
}

// SignTerminalGrant is the Control Plane's side: it signs the grant of one session.
func SignTerminalGrant(key ed25519.PrivateKey, f TerminalGrantFields) (TerminalGrant, error) {
	msg, err := TerminalGrantTranscript(f)
	if err != nil {
		return TerminalGrant{}, err
	}
	return TerminalGrant{User: f.User, ExpiresAt: f.ExpiresAt,
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(key, msg))}, nil
}

// VerifyTerminalGrant checks g's signature for runnerID, the runner's current connection and session with the
// Control Plane's terminal key. It does not look at the clock: expiry is the runner's policy.
func VerifyTerminalGrant(key ed25519.PublicKey, runnerID, connection, session string, g TerminalGrant) error {
	if len(key) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: no terminal key", ErrTerminalGrant)
	}
	msg, err := TerminalGrantTranscript(TerminalGrantFields{RunnerID: runnerID, Connection: connection, Session: session,
		User: g.User, ExpiresAt: g.ExpiresAt})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrTerminalGrant, err)
	}
	sig, err := base64.StdEncoding.DecodeString(g.Signature)
	if err != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, msg, sig) {
		return fmt.Errorf("%w: signature", ErrTerminalGrant)
	}
	return nil
}

// ParseTerminalKey decodes Authorized.TerminalKey (standard base64 of a raw Ed25519 public key).
func ParseTerminalKey(s string) (ed25519.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: terminal key", ErrTerminalGrant)
	}
	return ed25519.PublicKey(b), nil
}

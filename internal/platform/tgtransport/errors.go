package tgtransport

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// Code is the reason a Bot API call failed, stable enough to be stored and translated in the UI.
type Code string

// The reason codes.
const (
	CodeProxyUnreachable Code = "proxy_unreachable" // no connection to the proxy, or it would not relay
	CodeProxyAuthFailed  Code = "proxy_auth_failed" // HTTP 407 or a refused SOCKS5 login
	CodeTimeout          Code = "timeout"           // no answer in time
	CodeConflict         Code = "conflict"          // HTTP 409: another consumer of getUpdates, or a webhook is set
	// CodeBotTokenRejected: HTTP 401, or 404 for a token of the wrong shape.
	CodeBotTokenRejected Code = "bot_token_rejected" //nolint:gosec // G101: a reason code, not a credential
	CodeNetwork          Code = "network"            // the connection to the Bot API failed (no proxy involved)
	CodeAPI              Code = "api_error"          // any other answer of the Bot API
	CodeUnknown          Code = "unknown"            // an error this package did not produce
)

var reasons = map[Code]string{ //nolint:gosec // G101: reason texts, not credentials
	CodeProxyUnreachable: "proxy unreachable",
	CodeProxyAuthFailed:  "proxy rejected the credentials",
	CodeTimeout:          "timed out",
	CodeConflict:         "another consumer reads the bot's updates",
	CodeBotTokenRejected: "bot token rejected",
	CodeNetwork:          "connection failed",
	CodeAPI:              "request refused",
}

// Error is a classified failure of a Bot API call. Its text and fields never hold the bot token, the proxy
// credentials or a URL with either: the detail is scrubbed when the error is built, so it is safe to log and store.
type Error struct {
	Code   Code
	Status int    // HTTP status of the answer, 0 when there was none
	Detail string // scrubbed, at most maxDetail bytes
}

const maxDetail = 200

func (e *Error) Error() string {
	s := "telegram: " + reasons[e.Code]
	if e.Status != 0 {
		s += fmt.Sprintf(" (HTTP %d)", e.Status)
	}
	if e.Detail != "" {
		s += ": " + e.Detail
	}
	return s
}

// Timeout reports a call that got no answer in time (net.Error's method).
func (e *Error) Timeout() bool { return e.Code == CodeTimeout }

// Is makes a timeout match context.DeadlineExceeded. The cause itself is not unwrapped: it may print a URL.
func (e *Error) Is(target error) bool {
	return target == context.DeadlineExceeded && e.Code == CodeTimeout
}

// CodeOf is the reason code of err: "" for nil, CodeUnknown for an error that carries none.
func CodeOf(err error) Code {
	if err == nil {
		return ""
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return CodeUnknown
}

// APIError classifies an answer of the Bot API that is not ok by its HTTP status; description is Telegram's text.
// 404 counts as a rejected token: the methods are fixed in code, so only a token of the wrong shape gives it.
func APIError(status int, description string) *Error {
	code := CodeAPI
	switch status {
	case http.StatusUnauthorized, http.StatusNotFound:
		code = CodeBotTokenRejected
	case http.StatusConflict:
		code = CodeConflict
	case http.StatusProxyAuthRequired:
		code = CodeProxyAuthFailed
	}
	return &Error{Code: code, Status: status, Detail: scrub(description, nil)}
}

// scrub removes the given secrets and anything shaped like a credential from s and bounds its length.
func scrub(s string, secrets []string) string {
	for _, v := range secrets {
		if v != "" {
			s = strings.ReplaceAll(s, v, redact.Placeholder)
		}
	}
	s = redact.Credentials(redact.BotToken(s))
	if len(s) > maxDetail {
		s = s[:maxDetail]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
	}
	return s
}

// proxyDialError marks a failed connection to the SOCKS5 proxy itself (the library reports it like any other
// failure of the handshake).
type proxyDialError struct{ err error }

func (e *proxyDialError) Error() string { return e.err.Error() }
func (e *proxyDialError) Unwrap() error { return e.err }

// proxyStatusError is the proxy's answer to CONNECT when it is not 200.
type proxyStatusError struct{ status int }

func (e *proxyStatusError) Error() string {
	return fmt.Sprintf("proxy answered HTTP %d to CONNECT", e.status)
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// classify turns a transport error into an *Error; secrets are scrubbed from its detail.
func classify(err error, secrets []string) *Error {
	var ue *url.Error
	if errors.As(err, &ue) { // url.Error prints the URL, which holds the bot token
		err = ue.Err
	}
	e := &Error{Code: CodeNetwork, Detail: scrub(err.Error(), secrets)}
	var (
		status *proxyStatusError
		dial   *proxyDialError
		op     *net.OpError
	)
	socks := errors.As(err, &op) && strings.HasPrefix(op.Op, "socks")
	switch {
	case errors.As(err, &status):
		e.Code = CodeProxyUnreachable
		if status.status == http.StatusProxyAuthRequired {
			e.Code = CodeProxyAuthFailed
		}
		e.Status = status.status
	case socks && !errors.As(err, &dial) && socksAuthFailure(op.Err):
		e.Code = CodeProxyAuthFailed
	case isTimeout(err):
		e.Code = CodeTimeout
	case socks, op != nil && op.Op == "proxyconnect":
		e.Code = CodeProxyUnreachable
	}
	return e
}

// socksAuthFailure recognises the SOCKS5 library's refusals of the login by their text; it has no typed errors
// ("username/password authentication failed", "no acceptable authentication methods", "invalid username/password").
func socksAuthFailure(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "authentication") || strings.Contains(s, "username/password")
}

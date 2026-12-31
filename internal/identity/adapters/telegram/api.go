package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Doer performs one Bot API request. The client of the platform's Telegram transport is one: its errors are already
// free of the bot token and the proxy credentials, and a cancelled request returns the context's error.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Transport gives the client of one Bot API call under the connection settings saved now (direct or through the
// proxy); timeout bounds the call. It is asked for every call, so a saved change applies to the next one.
type Transport func(ctx context.Context, timeout time.Duration) (Doer, error)

// Reason is why a Bot API call failed: a closed set of codes that may be stored and shown, unlike an error's text.
// The values are the reason codes of the platform's Telegram transport and of the connection check.
type Reason string

// Failure reasons.
const (
	ReasonProxyUnreachable Reason = "proxy_unreachable"
	ReasonProxyAuthFailed  Reason = "proxy_auth_failed"
	ReasonTimeout          Reason = "timeout"
	ReasonConflict         Reason = "conflict" // HTTP 409: another consumer reads the bot's updates, or a webhook is set
	// ReasonBotTokenRejected: HTTP 401, or 404 for a token of the wrong shape.
	ReasonBotTokenRejected Reason = "bot_token_rejected" //nolint:gosec // G101: a reason code, not a credential
	ReasonNotConfigured    Reason = "not_configured"     // no bot token is stored
	ReasonNetwork          Reason = "network"
	ReasonAPI              Reason = "api_error" // any other answer of the Bot API
	ReasonUnknown          Reason = "unknown"
)

var knownReasons = map[Reason]bool{ReasonProxyUnreachable: true, ReasonProxyAuthFailed: true, ReasonTimeout: true,
	ReasonConflict: true, ReasonBotTokenRejected: true, ReasonNetwork: true, ReasonAPI: true}

// APIError is an answer of the Bot API that is not ok.
type APIError struct {
	Status      int
	Description string // Telegram's text, at most 200 bytes
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram: HTTP %d: %s", e.Status, e.Description)
}

// Reason classifies the answer by its HTTP status. 404 counts as a rejected token: the methods are fixed in code, so
// only a token of the wrong shape gives it.
func (e *APIError) Reason() Reason {
	switch e.Status {
	case http.StatusUnauthorized, http.StatusNotFound:
		return ReasonBotTokenRejected
	case http.StatusConflict:
		return ReasonConflict
	case http.StatusProxyAuthRequired:
		return ReasonProxyAuthFailed
	}
	return ReasonAPI
}

// requestError is a call that got no answer; reason is fixed where it failed.
type requestError struct {
	err    error
	reason Reason
}

func (e *requestError) Error() string { return e.err.Error() }
func (e *requestError) Unwrap() error { return e.err }

// ReasonOf is the reason code of a failed poll or check: "" for nil, ReasonUnknown for an error that is not a
// failed Bot API call (storing an update failed, the settings could not be read).
func ReasonOf(err error) Reason {
	var (
		ae *APIError
		re *requestError
	)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNoBot):
		return ReasonNotConfigured
	case errors.As(err, &ae):
		return ae.Reason()
	case errors.As(err, &re):
		return re.reason
	case errors.Is(err, context.DeadlineExceeded):
		return ReasonTimeout
	}
	return ReasonUnknown
}

// Poll states.
const (
	PollOK     = "ok"
	PollFailed = "failed"
)

// PollStatus is the outcome of the poller's last getUpdates round; the zero value means it has not polled yet. It
// holds a reason code only, never an error's text.
type PollStatus struct {
	State  string // "", PollOK or PollFailed
	Reason Reason // when failed
	At     time.Time
}

// apiCaller is what a Bot API call needs besides the method.
type apiCaller struct {
	transport Transport    // nil: client
	client    *http.Client // used without a transport
	classify  func(err error) string
	base      string
	timeout   time.Duration // of the transport's client
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// failed wraps the error of a call that got no answer with its reason: the transport's code when it names one this
// package knows, else a timeout or a plain network failure.
func (c apiCaller) failed(err error) error {
	reason := ReasonNetwork
	if isTimeout(err) {
		reason = ReasonTimeout
	}
	return &requestError{err: err, reason: c.classified(err, reason)}
}

// noClient wraps the transport's refusal to give a client: its reason when the transport names one this package
// knows (the proxy of the saved settings cannot be used), else unknown — no request was made.
func (c apiCaller) noClient(err error) error {
	return &requestError{err: fmt.Errorf("telegram: no client for the saved connection settings: %w", err),
		reason: c.classified(err, ReasonUnknown)}
}

// classified is the transport's reason code for err when it is one of this package's, else fallback.
func (c apiCaller) classified(err error, fallback Reason) Reason {
	if c.classify != nil {
		if r := Reason(c.classify(err)); knownReasons[r] {
			return r
		}
	}
	return fallback
}

// callAPI calls a Bot API method and returns its result. The errors never hold the bot token.
func callAPI(ctx context.Context, c apiCaller, token, method, path string, body []byte) (json.RawMessage, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/bot"+token+"/"+path, rd)
	if err != nil {
		return nil, errors.New("telegram: building request failed") // the URL holds the token: never echo it
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	var doer Doer = c.client
	if c.transport != nil {
		if doer, err = c.transport(ctx, c.timeout); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, c.noClient(err)
		}
	}
	resp, err := doer.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var ue *url.Error
		if errors.As(err, &ue) { // url.Error prints the URL, which holds the token
			return nil, c.failed(fmt.Errorf("telegram: request failed: %w", ue.Err))
		}
		if c.transport != nil {
			return nil, c.failed(err) // the transport's errors are scrubbed
		}
		return nil, c.failed(errors.New("telegram: request failed"))
	}
	defer func() { _ = resp.Body.Close() }()
	var r apiResponse
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes+1))
	if len(raw) > maxAnswerBytes {
		return nil, fmt.Errorf("telegram: the answer is over Kindevai's limit of %d KiB", maxAnswerBytes>>10)
	}
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, c.failed(errors.New("telegram: reading the answer failed"))
	}
	_ = json.Unmarshal(raw, &r)
	if resp.StatusCode != http.StatusOK || !r.OK {
		d := r.Description
		if len(d) > 200 {
			d = d[:200]
		}
		return nil, &APIError{Status: resp.StatusCode, Description: d}
	}
	return r.Result, nil
}

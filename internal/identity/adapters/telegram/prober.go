package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// DefaultProbeTimeout bounds the connection check's getMe.
const DefaultProbeTimeout = 15 * time.Second

// DefaultMaxPollAge is how old the poller's last outcome may be for the connection check to trust it. A poller that
// polls refreshes it at least every long poll (20s by default) and every backoff after a failure.
const DefaultMaxPollAge = 2 * time.Minute

// ErrUpdatesConflict: the bot answers, but the last getUpdates was refused with 409 — another program reads this
// bot's updates, or a webhook is set.
var ErrUpdatesConflict error = &APIError{Status: http.StatusConflict, Description: "another consumer reads the bot's updates"}

// Prober is the "check connection" of the Telegram settings: getMe through the connection settings saved now. It is
// run by the outbox worker, never by an HTTP handler.
type Prober struct {
	Token     func(ctx context.Context) (string, error) // domain.ErrNotFound when unset
	Transport Transport                                 // nil uses Client
	Client    *http.Client                              // without a Transport; default a client with Timeout
	// Classify names the reason of a failed call of Transport's client (the transport's reason code); optional.
	Classify func(err error) string
	// Polls is the poller's last outcome (Poller.Status); optional. getMe cannot see a second reader of the bot's
	// updates, the poller can: its 409 fails the check even though the bot answered.
	Polls func() PollStatus
	// MaxPollAge is how old the outcome of Polls may be to count (default DefaultMaxPollAge). On demand the poller
	// stops polling when nothing is pending, so an old 409 may be about a reader that was stopped since.
	MaxPollAge time.Duration
	Now        func() time.Time // default time.Now
	APIBase    string           // default DefaultAPIBase
	Timeout    time.Duration    // default DefaultProbeTimeout
}

// GetMe asks the Bot API who the bot is and returns its username (without "@"). A failure is classified by ReasonOf;
// its text never holds the bot token. With ErrUpdatesConflict the username is returned too: the connection works.
func (p *Prober) GetMe(ctx context.Context) (string, error) {
	token, err := p.Token(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return "", ErrNoBot
	}
	if err != nil {
		return "", fmt.Errorf("reading bot token: %w", err)
	}
	c := apiCaller{transport: p.Transport, client: p.Client, classify: p.Classify, base: p.APIBase, timeout: p.Timeout}
	if c.base == "" {
		c.base = DefaultAPIBase
	}
	if c.timeout <= 0 {
		c.timeout = DefaultProbeTimeout
	}
	if c.transport == nil && c.client == nil {
		c.client = &http.Client{Timeout: c.timeout}
	}
	raw, err := callAPI(ctx, c, token, http.MethodGet, "getMe", nil)
	if err != nil {
		return "", err
	}
	var me struct {
		Username string `json:"username"`
	}
	if err := json.Unmarshal(raw, &me); err != nil || me.Username == "" {
		return "", errors.New("telegram: malformed getMe result")
	}
	if p.conflictNow() {
		return me.Username, ErrUpdatesConflict
	}
	return me.Username, nil
}

// conflictNow reports whether the poller's last getUpdates was refused with 409 recently enough to still be true.
func (p *Prober) conflictNow() bool {
	if p.Polls == nil {
		return false
	}
	st := p.Polls()
	if st.State != PollFailed || st.Reason != ReasonConflict || st.At.IsZero() {
		return false
	}
	maxAge, now := p.MaxPollAge, time.Now
	if maxAge <= 0 {
		maxAge = DefaultMaxPollAge
	}
	if p.Now != nil {
		now = p.Now
	}
	return now().Sub(st.At) <= maxAge
}

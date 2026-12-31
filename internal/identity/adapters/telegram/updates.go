// Package telegram receives the answers to step-up confirmations (KIN-137): inline-button presses arrive as
// callback_query updates, which Poller fetches with the Bot API getUpdates long poll — outbound only, so it works
// without a public webhook URL. It polls only while a challenge is pending, stores each step-up callback in the
// durable inbox (dedup by callback id) and only then confirms the update and answers the callback. The bot token
// is read per poll and never reaches errors or logs.
//
// The Owner's connection settings apply at runtime: every call takes its HTTP client from PollerConfig.Transport
// (the platform's Telegram transport, which follows the saved proxy), the mode "always" keeps the long poll open
// without anything pending, and Reconfigure ends the long poll in flight so the next one starts on the new settings
// with the same offset.
//
// Single consumer: Telegram delivers each update to one getUpdates caller and refuses getUpdates (409) while a
// webhook is set. This poller is the only reader of the bot's updates and skips (confirms) callbacks that are not
// step-up answers; a later feature with its own inline buttons must be routed through here, not a second reader
// (AddRoute: the option buttons of an agent's decision request, KIN-498).
package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// Inbox source and topic of step-up callbacks.
const (
	Source              = "telegram"
	TopicStepUpCallback = "telegram.step_up_callback"
)

// DefaultAPIBase is the Bot API endpoint.
const DefaultAPIBase = "https://api.telegram.org"

// ErrNoBot: no bot token is configured.
var ErrNoBot = errors.New("telegram bot is not configured")

// Callback is the inbox payload of TopicStepUpCallback.
type Callback struct {
	TelegramID int64  `json:"telegramId"`
	Data       string `json:"data"`
}

// Receiver stores inbound events durably (messaging.Inbox).
type Receiver interface {
	Receive(ctx context.Context, e messaging.InboundEvent) (bool, error)
}

// PollerConfig configures a Poller. Zero durations take the defaults.
type PollerConfig struct {
	Token   func(ctx context.Context) (string, error) // domain.ErrNotFound when unset
	Pending func(ctx context.Context) (bool, error)   // whether a challenge waits for an answer
	Inbox   Receiver
	APIBase string
	// Transport gives the client of every Bot API call (see Transport); nil uses Client.
	Transport Transport
	// Client is used without a Transport (default: a client with a timeout of LongPoll + 10s).
	Client *http.Client
	// Always reports the update mode "always": poll all the time, not only while something is pending. It is asked
	// before every poll, so a saved change applies without a restart; nil is "on demand".
	Always func(ctx context.Context) (bool, error)
	// Classify names the reason of a failed call of Transport's client (the transport's reason code); optional.
	Classify func(err error) string
	Now      func() time.Time // default time.Now
	Logger   *slog.Logger
	// LongPoll is the getUpdates timeout (default 20s); Idle re-checks Pending without a wake-up (default 30s);
	// Backoff waits after a failed poll (default 5s).
	LongPoll, Idle, Backoff time.Duration
}

// Route sends the callbacks whose data Match accepts to the inbox under Topic, with the same Callback payload; Pending
// tells whether such a callback may come (the poller polls while any route or a step-up challenge is pending).
type Route struct {
	Topic   string
	Match   func(data string) bool
	Pending func(ctx context.Context) (bool, error)
}

// Poller fetches callback updates while step-up challenges are pending, or all the time in the mode "always".
type Poller struct {
	cfg    PollerConfig
	routes []Route // set before Run
	wake   chan struct{}

	pollMu sync.Mutex // one getUpdates at a time: Telegram answers 409 to a second reader
	offset int64      // next update id to fetch; guarded by pollMu

	mu     sync.Mutex
	cancel context.CancelFunc // ends the long poll in flight; nil between polls
	status PollStatus
}

// NewPoller returns a poller with cfg's defaults applied.
func NewPoller(cfg PollerConfig) *Poller {
	if cfg.APIBase == "" {
		cfg.APIBase = DefaultAPIBase
	}
	if cfg.LongPoll <= 0 {
		cfg.LongPoll = 20 * time.Second
	}
	if cfg.Idle <= 0 {
		cfg.Idle = 30 * time.Second
	}
	if cfg.Backoff <= 0 {
		cfg.Backoff = 5 * time.Second
	}
	if cfg.Client == nil {
		cfg.Client = &http.Client{Timeout: cfg.LongPoll + 10*time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	return &Poller{cfg: cfg, wake: make(chan struct{}, 1)}
}

// AddRoute routes another feature's callbacks through this poller (the bot's only reader); call it before Run.
func (p *Poller) AddRoute(r Route) { p.routes = append(p.routes, r) }

// pending reports whether a step-up challenge or a route waits for a callback.
func (p *Poller) pending(ctx context.Context) (bool, error) {
	ok, err := p.cfg.Pending(ctx)
	if err != nil || ok {
		return ok, err
	}
	for _, r := range p.routes {
		if r.Pending == nil {
			continue
		}
		if ok, err := r.Pending(ctx); err != nil || ok {
			return ok, err
		}
	}
	return false, nil
}

// topic is the inbox topic of a callback's data, "" for one nobody waits for.
func (p *Poller) topic(data string) string {
	if domain.IsStepUpCallbackData(data) {
		return TopicStepUpCallback
	}
	for _, r := range p.routes {
		if r.Match != nil && r.Match(data) {
			return r.Topic
		}
	}
	return ""
}

// Wake makes Run check for pending challenges now (called after a challenge is created).
func (p *Poller) Wake() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

func (p *Poller) wait(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-p.wake:
	case <-t.C:
	}
}

// Reconfigure applies changed connection settings (the proxy, the update mode) now: the long poll in flight is
// ended and Run starts the next one, which takes its client from the Transport again. Nothing is lost or repeated:
// the offset stays in memory, an interrupted getUpdates confirms nothing, and an update that is fetched twice is
// dropped by the inbox (same callback id). It is safe to call from any goroutine, also when nothing is polling.
func (p *Poller) Reconfigure() {
	p.mu.Lock()
	if p.cancel != nil {
		p.cancel()
	}
	p.mu.Unlock()
	p.Wake()
}

// Status is the outcome of the last poll.
func (p *Poller) Status() PollStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.status
}

func (p *Poller) setStatus(err error) {
	st := PollStatus{State: PollOK, At: p.cfg.Now().UTC()}
	if err != nil {
		st.State, st.Reason = PollFailed, ReasonOf(err)
	}
	p.mu.Lock()
	p.status = st
	p.mu.Unlock()
}

// always reports the mode "always"; a failure to read the mode falls back to polling on demand.
func (p *Poller) always(ctx context.Context) bool {
	if p.cfg.Always == nil {
		return false
	}
	on, err := p.cfg.Always(ctx)
	if err != nil {
		if ctx.Err() == nil {
			p.cfg.Logger.Error("reading the Telegram update mode", "err", err)
		}
		return false
	}
	return on
}

// Run polls until ctx ends.
func (p *Poller) Run(ctx context.Context) {
	for ctx.Err() == nil {
		always := p.always(ctx)
		if !always {
			pending, err := p.pending(ctx)
			if err != nil {
				if ctx.Err() == nil {
					p.cfg.Logger.Error("checking pending Telegram answers", "err", err)
				}
				p.wait(ctx, p.cfg.Backoff)
				continue
			}
			if !pending {
				p.wait(ctx, p.cfg.Idle)
				continue
			}
		}
		err := p.PollOnce(ctx)
		switch {
		case err == nil || ctx.Err() != nil || errors.Is(err, errReconfigured):
		case always && errors.Is(err, ErrNoBot):
			p.wait(ctx, p.cfg.Idle) // nothing to poll until a bot token is saved: not a failure worth a log line
		default:
			p.cfg.Logger.Warn("polling Telegram for callback answers", "reason", string(ReasonOf(err)), "err", err)
			// Not woken early, neither by Wake nor by Reconfigure: a failing API (or the reader that answers 409)
			// must not be hammered.
			t := time.NewTimer(p.cfg.Backoff)
			select {
			case <-ctx.Done():
			case <-t.C:
			}
			t.Stop()
		}
	}
}

type update struct {
	UpdateID      int64 `json:"update_id"`
	CallbackQuery *struct {
		ID   string `json:"id"`
		From struct {
			ID int64 `json:"id"`
		} `json:"from"`
		Data string `json:"data"`
	} `json:"callback_query"`
}

// A callback carries the whole message it was pressed on: up to 4096 characters, six bytes each as Telegram escapes them,
// and as much again of the message it replies to. maxUpdates of those fit into maxAnswerBytes (KIN-347); an answer that
// does not would be asked for again for ever, as the offset only moves past updates that were read.
const (
	maxUpdates     = 20
	maxAnswerBytes = 4 << 20
)

type apiResponse struct {
	OK          bool            `json:"ok"`
	Description string          `json:"description"`
	Result      json.RawMessage `json:"result"`
}

// errReconfigured: Reconfigure ended the long poll; nothing was fetched and nothing is wrong.
var errReconfigured = errors.New("telegram: the long poll was restarted for new settings")

// PollOnce runs one getUpdates long poll and forwards the step-up callbacks it returns. The offset advances only
// past updates that were stored (or are not for step-up), so a storage failure fetches them again. Concurrent
// calls run one after another, and the outcome is kept for Status.
func (p *Poller) PollOnce(ctx context.Context) error {
	p.pollMu.Lock()
	defer p.pollMu.Unlock()
	err := p.pollOnce(ctx)
	if ctx.Err() == nil && !errors.Is(err, errReconfigured) {
		p.setStatus(err)
	}
	return err
}

func (p *Poller) pollOnce(ctx context.Context) error {
	token, err := p.cfg.Token(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return ErrNoBot
	}
	if err != nil {
		return fmt.Errorf("reading bot token: %w", err)
	}
	q := url.Values{}
	q.Set("timeout", strconv.Itoa(int(p.cfg.LongPoll/time.Second)))
	q.Set("allowed_updates", `["callback_query"]`)
	q.Set("limit", strconv.Itoa(maxUpdates))
	if p.offset > 0 {
		q.Set("offset", strconv.FormatInt(p.offset, 10))
	}
	// Only the long poll itself can be ended by Reconfigure; storing and answering what it returned goes on. The
	// cancel is registered before the client is taken, so a change saved after that always ends this poll.
	pollCtx, cancel := context.WithCancel(ctx)
	p.mu.Lock()
	p.cancel = cancel
	p.mu.Unlock()
	raw, err := p.call(pollCtx, token, http.MethodGet, "getUpdates?"+q.Encode(), nil)
	p.mu.Lock()
	p.cancel = nil
	p.mu.Unlock()
	reconfigured := pollCtx.Err() != nil && ctx.Err() == nil
	cancel()
	if err != nil {
		if reconfigured && errors.Is(err, context.Canceled) { // an answer that came anyway (a 409) still counts
			return errReconfigured
		}
		return err
	}
	var updates []update
	if err := json.Unmarshal(raw, &updates); err != nil {
		return errors.New("telegram: malformed getUpdates result")
	}
	for _, u := range updates {
		if cq := u.CallbackQuery; cq != nil && cq.ID != "" && p.topic(cq.Data) != "" {
			payload, err := json.Marshal(Callback{TelegramID: cq.From.ID, Data: cq.Data})
			if err != nil {
				return err
			}
			if _, err := p.cfg.Inbox.Receive(ctx, messaging.InboundEvent{Source: Source, DeliveryID: "callback:" + cq.ID,
				Topic: p.topic(cq.Data), Payload: payload}); err != nil {
				return fmt.Errorf("storing Telegram callback: %w", err)
			}
			// Stops the button's spinner; best effort (the answer is already stored).
			body, _ := json.Marshal(map[string]string{"callback_query_id": cq.ID})
			if _, err := p.call(ctx, token, http.MethodPost, "answerCallbackQuery", body); err != nil {
				p.cfg.Logger.Warn("answering Telegram callback", "err", err)
			}
		}
		if u.UpdateID >= p.offset {
			p.offset = u.UpdateID + 1
		}
	}
	return nil
}

func (p *Poller) call(ctx context.Context, token, method, path string, body []byte) (json.RawMessage, error) {
	return callAPI(ctx, apiCaller{transport: p.cfg.Transport, client: p.cfg.Client, classify: p.cfg.Classify,
		base: p.cfg.APIBase, timeout: p.cfg.LongPoll + 10*time.Second}, token, method, path, body)
}

// InboxHandler applies stored step-up callbacks with handle (StepUpService.HandleTelegramCallback).
func InboxHandler(handle func(ctx context.Context, from int64, data string) error) messaging.ProcessFunc {
	return func(ctx context.Context, e messaging.InboundEvent) error {
		var cb Callback
		if err := json.Unmarshal(e.Payload, &cb); err != nil {
			return messaging.Permanent(errors.New("telegram step-up callback: bad payload"))
		}
		return handle(ctx, cb.TelegramID, cb.Data)
	}
}

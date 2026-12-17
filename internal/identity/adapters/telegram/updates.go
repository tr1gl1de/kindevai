// Package telegram receives the answers to step-up confirmations (KIN-137): inline-button presses arrive as
// callback_query updates, which Poller fetches with the Bot API getUpdates long poll — outbound only, so it works
// without a public webhook URL. It polls only while a challenge is pending, stores each step-up callback in the
// durable inbox (dedup by callback id) and only then confirms the update and answers the callback. The bot token
// is read per poll and never reaches errors or logs.
//
// Single consumer: Telegram delivers each update to one getUpdates caller and refuses getUpdates (409) while a
// webhook is set. This poller is the only reader of the bot's updates and skips (confirms) callbacks that are not
// step-up answers; a later feature with its own inline buttons must be routed through here, not a second reader
// (AddRoute: the option buttons of an agent's decision request, KIN-498).
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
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
	Client  *http.Client
	Logger  *slog.Logger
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

// Poller fetches callback updates while step-up challenges are pending.
type Poller struct {
	cfg    PollerConfig
	routes []Route // set before Run
	wake   chan struct{}
	offset int64 // next update id to fetch; touched only by the Run goroutine (or a test calling PollOnce)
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

// Run polls until ctx ends.
func (p *Poller) Run(ctx context.Context) {
	for ctx.Err() == nil {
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
		if err := p.PollOnce(ctx); err != nil && ctx.Err() == nil {
			p.cfg.Logger.Warn("polling Telegram for step-up answers", "err", err)
			t := time.NewTimer(p.cfg.Backoff) // not woken early: a failing API must not be hammered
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

// PollOnce runs one getUpdates long poll and forwards the step-up callbacks it returns. The offset advances only
// past updates that were stored (or are not for step-up), so a storage failure fetches them again.
func (p *Poller) PollOnce(ctx context.Context) error {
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
	raw, err := p.call(ctx, token, http.MethodGet, "getUpdates?"+q.Encode(), nil)
	if err != nil {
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
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.cfg.APIBase+"/bot"+token+"/"+path, rd)
	if err != nil {
		return nil, errors.New("telegram: building request failed") // the URL holds the token: never echo it
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := p.cfg.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var ue *url.Error
		if errors.As(err, &ue) { // url.Error prints the URL, which holds the token
			return nil, fmt.Errorf("telegram: request failed: %w", ue.Err)
		}
		return nil, errors.New("telegram: request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	var r apiResponse
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes+1))
	if len(raw) > maxAnswerBytes {
		return nil, fmt.Errorf("telegram: the answer is over Kindevai's limit of %d KiB", maxAnswerBytes>>10)
	}
	if err != nil {
		return nil, errors.New("telegram: reading the answer failed")
	}
	_ = json.Unmarshal(raw, &r)
	if resp.StatusCode != http.StatusOK || !r.OK {
		d := r.Description
		if len(d) > 200 {
			d = d[:200]
		}
		return nil, fmt.Errorf("telegram: HTTP %d: %s", resp.StatusCode, d)
	}
	return r.Result, nil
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

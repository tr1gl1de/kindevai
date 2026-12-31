// Package telegram delivers the Alert Center's notifications (outbox topic telegram.send) with the Bot API
// sendMessage method. It runs only in the outbox dispatcher, never in an HTTP handler; the bot token is read from
// the vault per delivery and never reaches payloads, errors or logs.
//
// Every call takes its HTTP client from Sender.Transport — the platform's Telegram transport, which follows the proxy
// the Owner saves in the panel — so a changed proxy applies to the next message without a restart.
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
	"strings"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// DefaultAPIBase is the Bot API endpoint.
const DefaultAPIBase = "https://api.telegram.org"

// Telegram's documented limits: about one message per second to one chat and 30 per second overall. The pacer
// stays below them so a burst of notifications is spread out instead of being rejected with 429.
const (
	DefaultPerChat = time.Second
	DefaultGlobal  = 40 * time.Millisecond // 25 messages/s
)

// ErrNotConfigured: no bot token is stored yet (Telegram settings, KIN-39).
var ErrNotConfigured = errors.New("telegram bot is not configured")

// Bot gives the sender the bot token and the Mini App link of a start parameter.
type Bot interface {
	Token(ctx context.Context) (string, error) // ErrNotConfigured when unset
	// MiniAppLink is the t.me direct link opening the Mini App with startParam; ok is false while the Mini App
	// settings are missing (the message is then sent without a button).
	MiniAppLink(ctx context.Context, startParam string) (link string, ok bool, err error)
}

// ChatLinks tells whether a private chat still belongs to a linked, enabled user.
type ChatLinks interface {
	ChatLinked(ctx context.Context, chat int64) (bool, error)
}

// DecisionMessages are the remembered decision messages (the alerts repository, KIN-498).
type DecisionMessages interface {
	DecisionMessage(ctx context.Context, key string) (app.DecisionMessage, error) // domain.ErrNotFound
	DecisionMessageSent(ctx context.Context, key string, messageID int64) error
}

// Doer performs one Bot API request. The client of the platform's Telegram transport is one: its errors are already
// free of the bot token and the proxy credentials.
type Doer interface {
	Do(req *http.Request) (*http.Response, error)
}

// Transport gives the client of one Bot API call under the connection settings saved now (direct or through the
// proxy); timeout bounds the call, 0 leaves it to the request's context. It is asked for every call.
type Transport func(ctx context.Context, timeout time.Duration) (Doer, error)

// messageTimeout bounds a call that carries no file.
const messageTimeout = 15 * time.Second

// Sender is the outbox handler of app.TopicTelegramSend.
type Sender struct {
	Bot Bot
	// Chats drops messages whose chat was unlinked after they were queued (KIN-196: Owner recovery removes an
	// attacker's Telegram); nil sends every message.
	Chats  ChatLinks
	Logger *slog.Logger // optional
	// Messages remembers the id of each delivered decision message and finds it for the edit (KIN-498); nil: decision
	// messages are sent but never edited.
	Messages DecisionMessages
	APIBase  string // default DefaultAPIBase; tests point it to an httptest server
	// Transport gives the client of every call (messages, edits and uploads); nil uses Client.
	Transport Transport
	Client    *http.Client // without a Transport; default a client with a 15s timeout (none for an upload)
	PerChat   time.Duration
	Global    time.Duration
	Now       func() time.Time
	// Sleep waits d or until ctx ends; tests replace it to observe the pacing without waiting.
	Sleep func(ctx context.Context, d time.Duration) error

	mu    sync.Mutex
	next  time.Time
	chats map[int64]time.Time
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// pace reserves the next send slot for chat and waits for it.
func (s *Sender) pace(ctx context.Context, chat int64) error { return s.paceN(ctx, chat, 1) }

// paceN reserves the send slot of n messages to chat (an album counts each file) and waits for its start.
func (s *Sender) paceN(ctx context.Context, chat int64, n int) error {
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	perChat, global := s.PerChat, s.Global
	if perChat <= 0 {
		perChat = DefaultPerChat
	}
	if global <= 0 {
		global = DefaultGlobal
	}
	s.mu.Lock()
	t := now()
	if s.chats == nil {
		s.chats = map[int64]time.Time{}
	}
	at := t
	if s.next.After(at) {
		at = s.next
	}
	if c := s.chats[chat]; c.After(at) {
		at = c
	}
	n = max(n, 1)
	s.next = at.Add(global * time.Duration(n))
	s.chats[chat] = at.Add(perChat * time.Duration(n))
	if len(s.chats) > 1000 { // forget chats whose slot has passed
		for id, c := range s.chats {
			if !c.After(t) {
				delete(s.chats, id)
			}
		}
	}
	s.mu.Unlock()
	if d := at.Sub(t); d > 0 {
		wait := sleep
		if s.Sleep != nil {
			wait = s.Sleep
		}
		return wait(ctx, d)
	}
	return nil
}

type button struct {
	Text         string `json:"text"`
	URL          string `json:"url,omitempty"`
	CallbackData string `json:"callback_data,omitempty"`
}

type markup struct {
	InlineKeyboard [][]button `json:"inline_keyboard"`
}

type sendMessage struct {
	ChatID      int64   `json:"chat_id"`
	MessageID   int64   `json:"message_id,omitempty"` // editMessageText (KIN-498)
	Text        string  `json:"text"`
	ReplyMarkup *markup `json:"reply_markup,omitempty"`
}

type apiResponse struct {
	OK          bool   `json:"ok"`
	ErrorCode   int    `json:"error_code"`
	Description string `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
	Result json.RawMessage `json:"result"`
}

// Deliver sends one notification. Without a bot token Telegram is off: the message is dropped (the alert or
// approval stays visible in the app) instead of piling up as dead letters. A chat that blocked the bot or any other
// 4xx rejection is permanent; 429 and 5xx are retried by the outbox with backoff.
func (s *Sender) Deliver(ctx context.Context, d messaging.Delivery) error {
	var p app.SendPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.ChatID == 0 || p.Text == "" {
		return messaging.Permanent(errors.New("telegram.send: bad payload"))
	}
	token, ok, err := s.ready(ctx, p.ChatID, d.Key)
	if err != nil || !ok {
		return err
	}
	msg := sendMessage{ChatID: p.ChatID, Text: p.Text}
	if msg.ReplyMarkup, err = s.keyboard(ctx, p, true); err != nil {
		return err
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if err := s.pace(ctx, p.ChatID); err != nil {
		return err
	}
	res, _, err := s.call(ctx, token, "sendMessage", bytes.NewReader(body), int64(len(body)), "application/json")
	if err != nil || !p.Track || s.Messages == nil {
		return err
	}
	// KIN-498: remember the message to edit it when its decision request closes; it is sent, so a failure here only
	// costs the edit (a retry would send it twice).
	var sent struct {
		MessageID int64 `json:"message_id"`
	}
	if json.Unmarshal(res, &sent) != nil || sent.MessageID <= 0 {
		return nil
	}
	if err := s.Messages.DecisionMessageSent(ctx, d.Key, sent.MessageID); err != nil && s.Logger != nil {
		s.Logger.Warn("telegram: remembering a decision message failed", "key", d.Key, "err", err)
	}
	return nil
}

// ready checks that chat is still linked and returns the bot token; ok is false when the message is to be dropped.
func (s *Sender) ready(ctx context.Context, chat int64, key string) (string, bool, error) {
	if s.Chats != nil {
		linked, err := s.Chats.ChatLinked(ctx, chat)
		if err != nil {
			return "", false, fmt.Errorf("checking the Telegram link: %w", err)
		}
		if !linked {
			if s.Logger != nil {
				s.Logger.Info("telegram notification dropped: the chat is no longer linked", "key", key)
			}
			return "", false, nil
		}
	}
	token, err := s.Bot.Token(ctx)
	if errors.Is(err, ErrNotConfigured) {
		if s.Logger != nil {
			s.Logger.Info("telegram notification skipped: the bot is not configured", "key", key)
		}
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("reading bot token: %w", err)
	}
	return token, true, nil
}

// keyboard is the message's inline keyboard (nil for none): its callback buttons when actions is set — in one row, or
// one per row when Stacked — then the Mini App and browser links.
func (s *Sender) keyboard(ctx context.Context, p app.SendPayload, actions bool) (*markup, error) {
	var rows [][]button
	if actions && len(p.Actions) > 0 { // KIN-137: callback buttons, e.g. step-up Confirm / Deny
		row := make([]button, 0, len(p.Actions))
		for _, a := range p.Actions {
			if a.Text == "" || a.Data == "" || len(a.Data) > 64 {
				return nil, messaging.Permanent(errors.New("telegram.send: bad callback button"))
			}
			if p.Stacked { // KIN-498: a decision's options, one per row
				rows = append(rows, []button{{Text: a.Text, CallbackData: a.Data}})
				continue
			}
			row = append(row, button{Text: a.Text, CallbackData: a.Data})
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	if p.StartParam != "" && p.Button != "" {
		link, ok, err := s.Bot.MiniAppLink(ctx, p.StartParam)
		if err != nil {
			return nil, fmt.Errorf("building Mini App link: %w", err)
		}
		if ok {
			rows = append(rows, []button{{Text: p.Button, URL: link}})
		}
	}
	// KIN-144: the same page in the browser, only over HTTPS (the public URL the platform was given).
	if strings.HasPrefix(p.WebURL, "https://") && p.WebButton != "" {
		rows = append(rows, []button{{Text: p.WebButton, URL: p.WebURL}})
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return &markup{InlineKeyboard: rows}, nil
}

// EditDecision is the outbox handler of app.TopicTelegramEditDecision (KIN-498): it replaces the text of a delivered
// decision message and keeps only its link buttons. A message that never went out, is unknown or whose chat is no
// longer linked is left alone; one Telegram refuses to edit (deleted, too old, unchanged) is done.
func (s *Sender) EditDecision(ctx context.Context, d messaging.Delivery) error {
	var e app.EditPayload
	if err := json.Unmarshal(d.Payload, &e); err != nil || e.Key == "" || e.Text == "" {
		return messaging.Permanent(errors.New("telegram.edit_decision: bad payload"))
	}
	if s.Messages == nil {
		return nil
	}
	m, err := s.Messages.DecisionMessage(ctx, e.Key)
	if errors.Is(err, domain.ErrNotFound) || err == nil && (m.MessageID <= 0 || m.Chat == 0) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("loading the decision message: %w", err)
	}
	token, ok, err := s.ready(ctx, m.Chat, d.Key)
	if err != nil || !ok {
		return err
	}
	msg := sendMessage{ChatID: m.Chat, MessageID: m.MessageID, Text: e.Text}
	if msg.ReplyMarkup, err = s.keyboard(ctx, m.Payload, false); err != nil {
		return err
	}
	if msg.ReplyMarkup == nil {
		msg.ReplyMarkup = &markup{InlineKeyboard: [][]button{}} // removes the options
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if err := s.pace(ctx, m.Chat); err != nil {
		return err
	}
	_, status, err := s.call(ctx, token, "editMessageText", bytes.NewReader(body), int64(len(body)), "application/json")
	if status == http.StatusBadRequest {
		if s.Logger != nil {
			s.Logger.Info("telegram: decision message not edited", "key", d.Key, "err", err)
		}
		return nil
	}
	return err
}

// send calls a Bot API method with a body of length bytes.
func (s *Sender) send(ctx context.Context, token, method string, body io.Reader, length int64, contentType string) error {
	_, _, err := s.call(ctx, token, method, body, length, contentType)
	return err
}

// call is send returning the method's result and the HTTP status (0 when no answer came).
func (s *Sender) call(ctx context.Context, token, method string, body io.Reader, length int64, contentType string) (json.RawMessage, int, error) {
	base := s.APIBase
	if base == "" {
		base = DefaultAPIBase
	}
	var timeout time.Duration // an upload: bounded by the delivery's context
	if method == "sendMessage" || method == "editMessageText" {
		timeout = messageTimeout
	}
	var client Doer
	switch {
	case s.Transport != nil:
		var err error
		if client, err = s.Transport(ctx, timeout); err != nil {
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			// Retried by the outbox: a proxy that cannot be used is never replaced by a direct connection.
			return nil, 0, fmt.Errorf("telegram: no client for the saved connection settings: %w", err)
		}
	case s.Client != nil:
		client = s.Client
	default:
		client = &http.Client{Timeout: timeout}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+token+"/"+method, body)
	if err != nil {
		return nil, 0, errors.New("telegram: building request failed") // the URL holds the token: never echo it
	}
	req.ContentLength = length
	req.Header.Set("Content-Type", contentType)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		var ue *url.Error
		if errors.As(err, &ue) { // url.Error prints the URL, which holds the token
			return nil, 0, fmt.Errorf("telegram: request failed: %w", ue.Err)
		}
		if s.Transport != nil {
			return nil, 0, err // the transport's errors are scrubbed and classified; the outbox retries
		}
		return nil, 0, errors.New("telegram: request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	var r apiResponse
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&r)
	code := resp.StatusCode
	switch {
	case resp.StatusCode == http.StatusOK && r.OK:
		return r.Result, code, nil
	case resp.StatusCode == http.StatusTooManyRequests:
		return nil, code, fmt.Errorf("telegram: rate limited, retry after %ss", strconv.Itoa(r.Parameters.RetryAfter))
	case resp.StatusCode >= 500:
		return nil, code, fmt.Errorf("telegram: HTTP %d", resp.StatusCode)
	case resp.StatusCode == http.StatusProxyAuthRequired:
		// The proxy's answer, not Telegram's: retried, so the message goes out once the Owner fixes the credentials.
		return nil, code, errors.New("telegram: the proxy requires authentication (HTTP 407)")
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusNotFound:
		return nil, code, messaging.Permanent(fmt.Errorf("telegram: bot token rejected (HTTP %d)", resp.StatusCode))
	default:
		return nil, code, messaging.Permanent(fmt.Errorf("telegram: HTTP %d: %s", resp.StatusCode, truncate(r.Description)))
	}
}

func truncate(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

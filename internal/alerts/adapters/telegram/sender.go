// Package telegram delivers the Alert Center's notifications (outbox topic telegram.send) with the Bot API
// sendMessage method. It runs only in the outbox dispatcher, never in an HTTP handler; the bot token is read from
// the vault per delivery and never reaches payloads, errors or logs.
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

// Sender is the outbox handler of app.TopicTelegramSend.
type Sender struct {
	Bot Bot
	// Chats drops messages whose chat was unlinked after they were queued (KIN-196: Owner recovery removes an
	// attacker's Telegram); nil sends every message.
	Chats   ChatLinks
	Logger  *slog.Logger // optional
	APIBase string       // default DefaultAPIBase; tests point it to an httptest server
	Client  *http.Client // default a client with a 15s timeout
	PerChat time.Duration
	Global  time.Duration
	Now     func() time.Time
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

type sendMessage struct {
	ChatID      int64  `json:"chat_id"`
	Text        string `json:"text"`
	ReplyMarkup *struct {
		InlineKeyboard [][]button `json:"inline_keyboard"`
	} `json:"reply_markup,omitempty"`
}

type apiResponse struct {
	OK          bool   `json:"ok"`
	ErrorCode   int    `json:"error_code"`
	Description string `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// Deliver sends one notification. Without a bot token Telegram is off: the message is dropped (the alert or
// approval stays visible in the app) instead of piling up as dead letters. A chat that blocked the bot or any other
// 4xx rejection is permanent; 429 and 5xx are retried by the outbox with backoff.
func (s *Sender) Deliver(ctx context.Context, d messaging.Delivery) error {
	var p app.SendPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.ChatID == 0 || p.Text == "" {
		return messaging.Permanent(errors.New("telegram.send: bad payload"))
	}
	if s.Chats != nil {
		linked, err := s.Chats.ChatLinked(ctx, p.ChatID)
		if err != nil {
			return fmt.Errorf("checking the Telegram link: %w", err)
		}
		if !linked {
			if s.Logger != nil {
				s.Logger.Info("telegram notification dropped: the chat is no longer linked", "key", d.Key)
			}
			return nil
		}
	}
	token, err := s.Bot.Token(ctx)
	if errors.Is(err, ErrNotConfigured) {
		if s.Logger != nil {
			s.Logger.Info("telegram notification skipped: the bot is not configured", "key", d.Key)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("reading bot token: %w", err)
	}
	msg := sendMessage{ChatID: p.ChatID, Text: p.Text}
	var rows [][]button
	if len(p.Actions) > 0 { // KIN-137: callback buttons, e.g. step-up Confirm / Deny
		row := make([]button, 0, len(p.Actions))
		for _, a := range p.Actions {
			if a.Text == "" || a.Data == "" || len(a.Data) > 64 {
				return messaging.Permanent(errors.New("telegram.send: bad callback button"))
			}
			row = append(row, button{Text: a.Text, CallbackData: a.Data})
		}
		rows = append(rows, row)
	}
	if p.StartParam != "" && p.Button != "" {
		link, ok, err := s.Bot.MiniAppLink(ctx, p.StartParam)
		if err != nil {
			return fmt.Errorf("building Mini App link: %w", err)
		}
		if ok {
			rows = append(rows, []button{{Text: p.Button, URL: link}})
		}
	}
	// KIN-144: the same page in the browser, only over HTTPS (the public URL the platform was given).
	if strings.HasPrefix(p.WebURL, "https://") && p.WebButton != "" {
		rows = append(rows, []button{{Text: p.WebButton, URL: p.WebURL}})
	}
	if len(rows) > 0 {
		msg.ReplyMarkup = &struct {
			InlineKeyboard [][]button `json:"inline_keyboard"`
		}{InlineKeyboard: rows}
	}
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if err := s.pace(ctx, p.ChatID); err != nil {
		return err
	}
	return s.send(ctx, token, "sendMessage", bytes.NewReader(body), int64(len(body)), "application/json")
}

// send calls a Bot API method with a body of length bytes.
func (s *Sender) send(ctx context.Context, token, method string, body io.Reader, length int64, contentType string) error {
	base := s.APIBase
	if base == "" {
		base = DefaultAPIBase
	}
	client := s.Client
	if client == nil && method == "sendMessage" {
		client = &http.Client{Timeout: 15 * time.Second}
	} else if client == nil {
		client = &http.Client{} // an upload: bounded by the delivery's context
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/bot"+token+"/"+method, body)
	if err != nil {
		return errors.New("telegram: building request failed") // the URL holds the token: never echo it
	}
	req.ContentLength = length
	req.Header.Set("Content-Type", contentType)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var ue *url.Error
		if errors.As(err, &ue) { // url.Error prints the URL, which holds the token
			return fmt.Errorf("telegram: request failed: %w", ue.Err)
		}
		return errors.New("telegram: request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	var r apiResponse
	_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&r)
	switch {
	case resp.StatusCode == http.StatusOK && r.OK:
		return nil
	case resp.StatusCode == http.StatusTooManyRequests:
		return fmt.Errorf("telegram: rate limited, retry after %ss", strconv.Itoa(r.Parameters.RetryAfter))
	case resp.StatusCode >= 500:
		return fmt.Errorf("telegram: HTTP %d", resp.StatusCode)
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusNotFound:
		return messaging.Permanent(fmt.Errorf("telegram: bot token rejected (HTTP %d)", resp.StatusCode))
	default:
		return messaging.Permanent(fmt.Errorf("telegram: HTTP %d: %s", resp.StatusCode, truncate(r.Description)))
	}
}

func truncate(s string) string {
	if len(s) > 200 {
		return s[:200]
	}
	return s
}

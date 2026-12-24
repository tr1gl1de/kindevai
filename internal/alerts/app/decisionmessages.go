package app

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/decisioncb"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// Decision requests answered from Telegram (KIN-498). The notice of a waiting request offers its options as buttons
// when the workflow says a chat may answer it (a choice on an L0/L1 plan): each button's callback data is signed for
// the recipient's Telegram account, the request and the option (decisioncb). Every decision message is remembered,
// and the Telegram sender stores the message id it got; when the request closes (answered anywhere, expired,
// cancelled) each message is edited — through the outbox, after the message itself in its chat's order — to show how
// it ended, without the option buttons.

// TopicTelegramEditDecision edits a decision message once its request closed (payload EditPayload).
const TopicTelegramEditDecision = "telegram.edit_decision"

// EditPayload is the outbox payload of TopicTelegramEditDecision: the message's outbox key and its new text. The
// sender finds the chat, the message id and the link buttons by the key; the option buttons are gone.
type EditPayload struct {
	Key  string `json:"key"`
	Text string `json:"text"`
}

// DecisionMessage is a sent (or queued) message about a decision request.
type DecisionMessage struct {
	Key        string // the message's outbox key
	DecisionID string
	UserID     string
	Chat       int64
	Lang       domain.Language
	Payload    SendPayload // as queued
	MessageID  int64       // Telegram's id once delivered; 0 before
	CreatedAt  time.Time
	ClosedAt   *time.Time // when its request closed and the edit was queued
}

// DecisionMessages remembers the decision messages, on the caller's transaction.
type DecisionMessages interface {
	TrackDecisionMessage(ctx context.Context, m DecisionMessage) error // an existing key is a no-op
	OpenDecisionMessages(ctx context.Context, decisionID string) ([]DecisionMessage, error)
	CloseDecisionMessages(ctx context.Context, decisionID string, at time.Time) error
	// DeleteDecisionMessages deletes up to limit messages created before `before`.
	DeleteDecisionMessages(ctx context.Context, before time.Time, limit int) (int64, error)
	// AnyOpenDecisionMessage reports whether a message created since `since` still waits for its request to close.
	AnyOpenDecisionMessage(ctx context.Context, since time.Time) (bool, error)
}

// DecisionPollWindow is how long after its message a press may still come: a request's default lifetime (72 h) plus
// slack for the sweep. Older open messages (a request whose closing was lost) do not keep the update poller busy.
const DecisionPollWindow = 96 * time.Hour

// DecisionMessageRetention is how long a decision message is remembered: well past a request's default expiry (72 h),
// so a request that closes in time always finds its messages.
const DecisionMessageRetention = 14 * 24 * time.Hour

// DecisionStates tells whether a decision request still waits for the owner (the workflow context).
type DecisionStates interface {
	DecisionOpen(ctx context.Context, decisionID string) (bool, error)
}

// groupDecision is the newest decision event of the group, if any.
func groupDecision(g domain.NoticeGroup) *domain.TaskEvent {
	for i := len(g.Notices) - 1; i >= 0; i-- {
		if e := g.Notices[i].Event; e.Kind == domain.TaskEventDecision && e.DecisionID != "" {
			return &e
		}
	}
	return nil
}

// decisionButtons are the signed option buttons of e for the Telegram user chat linked to userID; none when the request is for the app,
// no server key is set or an option cannot be signed.
func (s *Service) decisionButtons(e *domain.TaskEvent, chat int64, userID string) []CallbackAction {
	if !e.InChat || len(s.CallbackKey) == 0 || len(e.Options) == 0 || len(e.Options) > domain.MaxDecisionButtons {
		return nil
	}
	out := make([]CallbackAction, 0, len(e.Options))
	for i, o := range e.Options {
		data, err := decisioncb.Sign(s.CallbackKey, e.DecisionID, i, o.ID, chat, userID)
		if err != nil {
			return nil
		}
		out = append(out, CallbackAction{Text: domain.DecisionButtonLabel(o.Label), Data: data})
	}
	return out
}

// stillOpen reports whether a decision notice's request still waits (other notices: true).
func (s *Service) stillOpen(ctx context.Context, n domain.TaskNotice) (bool, error) {
	if n.Event.Kind != domain.TaskEventDecision || n.Event.DecisionID == "" || s.DecisionStates == nil {
		return true, nil
	}
	open, err := s.DecisionStates.DecisionOpen(ctx, n.Event.DecisionID)
	if err != nil {
		return false, fmt.Errorf("checking a decision request: %w", err)
	}
	return open, nil
}

// DecisionClosed edits, once, every message of the request that has not been edited yet, to show how it ended.
func (s *Service) DecisionClosed(ctx context.Context, decisionID string, st domain.DecisionStatus) error {
	if s.DecisionMessages == nil {
		return nil
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		ms, err := s.DecisionMessages.OpenDecisionMessages(ctx, decisionID)
		if err != nil || len(ms) == 0 {
			return err
		}
		for _, m := range ms {
			b, err := json.Marshal(EditPayload{Key: m.Key,
				Text: redact.Outbound(domain.DecisionClosedText(m.Lang, m.Payload.Text, st))})
			if err != nil {
				return err
			}
			if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterTelegram, Topic: TopicTelegramEditDecision,
				Key: "tgedit/" + m.Key, Payload: b, OrderingKey: chatOrderingKey(m.Chat)}); err != nil {
				return fmt.Errorf("enqueueing decision message edit: %w", err)
			}
		}
		return s.DecisionMessages.CloseDecisionMessages(ctx, decisionID, s.Now())
	})
}

// DecisionPressesPending reports whether a press of a decision button may come: an open decision message younger than
// DecisionPollWindow (the Telegram update poller polls while it does).
func (s *Service) DecisionPressesPending(ctx context.Context) (bool, error) {
	if s.DecisionMessages == nil {
		return false, nil
	}
	return s.DecisionMessages.AnyOpenDecisionMessage(ctx, s.Now().Add(-DecisionPollWindow))
}

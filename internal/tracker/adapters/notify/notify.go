// Package notify implements the tracker's Notifier with the outbox (KIN-249): a card's new blocker enqueues one
// telegram.card_blocked in the use case's own transaction. The Alert Center handles it like a blocked task.
package notify

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
)

// The outbox event.
const (
	Adapter          = "telegram"
	TopicCardBlocked = "telegram.card_blocked"
)

// Payload is the event: ids, keys and the title (the handler clips it for the chat); never the card's note.
type Payload struct {
	CardID      string   `json:"cardId"`
	CardKey     string   `json:"cardKey"`
	Title       string   `json:"title"`
	ProjectID   string   `json:"projectId"`
	BlockedBy   string   `json:"blockedBy,omitempty"`
	BlockedByID string   `json:"blockedById,omitempty"`
	People      []string `json:"people,omitempty"`
	Actor       string   `json:"actor"`
}

// Outbox stores outgoing messages in the caller's transaction.
type Outbox interface {
	Enqueue(ctx context.Context, m messaging.Message) error
}

// Notifier is the tracker app's Notifier.
type Notifier struct{ Outbox Outbox }

// CardBlocked enqueues the event.
func (n Notifier) CardBlocked(ctx context.Context, e app.CardBlocked) error {
	b, err := json.Marshal(Payload{CardID: e.CardID, CardKey: e.CardKey, Title: redact.Outbound(e.Title), ProjectID: e.ProjectID,
		BlockedBy: e.BlockedBy, BlockedByID: e.BlockedByID, People: e.People, Actor: e.Actor})
	if err != nil {
		return err
	}
	if err := n.Outbox.Enqueue(ctx, messaging.Message{Adapter: Adapter, Topic: TopicCardBlocked, Key: "card/" + e.ID,
		Payload: b}); err != nil {
		return fmt.Errorf("enqueueing card notification: %w", err)
	}
	return nil
}

// Package tgdecision applies the presses of a decision request's option buttons in Telegram (KIN-498). The identity
// context's update poller — the bot's only reader, outbound getUpdates with the bot token — stores each press in the
// durable inbox; this handler runs in the inbox processor, never in a request handler: it parses the signed callback
// data, finds the platform user linked to the Telegram account that pressed and lets the workflow answer as that user
// with a check that accepts only the option the button was signed for, only for that account and only while it is
// linked to the user the button was meant for. A press that cannot
// apply is dropped (logged), never retried.
package tgdecision

import (
	"context"
	"errors"
	"log/slog"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/decisioncb"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// TopicCallback is the inbox topic of the presses.
const TopicCallback = "telegram.decision_callback"

// Users finds the enabled platform user linked to a Telegram account; ok is false for none.
type Users interface {
	ByTelegramID(ctx context.Context, telegramID int64) (p auth.Principal, ok bool, err error)
}

// Answerer is the workflow's use case.
type Answerer interface {
	AnswerDecisionInChat(ctx context.Context, p auth.Principal, decisionID string, option int, channel string,
		verify func(optionID string) bool) (domain.Decision, bool, error)
}

// Handler applies a press; Key is the server key the buttons were signed with (empty: nothing is answered).
type Handler struct {
	Key      []byte
	Users    Users
	Workflow Answerer
	Logger   *slog.Logger
}

// Handle applies the press of data by the Telegram user from.
func (h Handler) Handle(ctx context.Context, from int64, data string) error {
	c, err := decisioncb.Parse(data)
	if err != nil || len(h.Key) == 0 {
		return nil
	}
	p, ok, err := h.Users.ByTelegramID(ctx, from)
	if err != nil {
		return err
	}
	if !ok {
		h.log("decision button pressed by an unlinked Telegram account", c.DecisionID, nil)
		return nil
	}
	_, _, err = h.Workflow.AnswerDecisionInChat(ctx, p, c.DecisionID, c.Option, app.ChannelTelegram,
		func(optionID string) bool { return c.Verify(h.Key, optionID, from, p.UserID) })
	switch {
	case err == nil:
		return nil
	case errors.Is(err, app.ErrForbidden), errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrDecisionClosed),
		errors.Is(err, domain.ErrDecisionOption), errors.Is(err, app.ErrDecisionsUnavailable):
		h.log("decision button refused", c.DecisionID, err)
		return nil
	}
	return err
}

func (h Handler) log(msg, decisionID string, err error) {
	if h.Logger == nil {
		return
	}
	if err != nil {
		h.Logger.Info(msg, "decision", decisionID, "reason", err.Error())
		return
	}
	h.Logger.Info(msg, "decision", decisionID)
}

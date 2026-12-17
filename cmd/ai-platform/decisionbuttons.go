package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	alertsevents "github.com/tr1gl1de/kindevai/internal/alerts/adapters/events"
	alertshttp "github.com/tr1gl1de/kindevai/internal/alerts/adapters/httpapi"
	alertsdb "github.com/tr1gl1de/kindevai/internal/alerts/adapters/sqlite"
	alertsapp "github.com/tr1gl1de/kindevai/internal/alerts/app"
	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	identitytg "github.com/tr1gl1de/kindevai/internal/identity/adapters/telegram"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/decisioncb"
	"github.com/tr1gl1de/kindevai/internal/server"
	workflownotify "github.com/tr1gl1de/kindevai/internal/workflow/adapters/notify"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/tgdecision"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// DecisionCallbackKey names the installation's sealed key that signs the option buttons of decision requests.
const DecisionCallbackKey = "telegram_decision_key"

// wireDecisionButtons lets the owner answer an agent's decision request from its Telegram message (KIN-498): the
// Alert Center signs the option buttons with the server key and remembers each message; a closed request (any way)
// edits its messages through the outbox; the step-up poller — the bot's only reader — stores each press in the inbox,
// where tgdecision answers through the workflow as the linked user. Call it after newStepUp and before msg.start.
func wireDecisionButtons(inst *bootstrap.Installation, msg *messagingModule, wf *workflowapp.Service, alerts server.Module,
	stepUp *stepUpModule, logger *slog.Logger) error {
	key, err := inst.SealedKey(context.Background(), DecisionCallbackKey)
	if err != nil {
		return err
	}
	repo := alertsdb.New(inst.DB)
	svc := alerts.(*alertshttp.Handler).Service
	svc.DecisionMessages, svc.DecisionStates, svc.CallbackKey = repo, wf, key
	wf.DecisionNotices = workflownotify.Notifier{Outbox: msg.Outbox}
	msg.Outbox.Handle(workflownotify.TopicDecisionClosed, alertsevents.Handlers{Svc: svc}.DecisionClosed)
	stepUp.poller.AddRoute(identitytg.Route{Topic: tgdecision.TopicCallback, Match: decisioncb.Is,
		Pending: func(ctx context.Context) (bool, error) {
			return repo.AnyOpenDecisionMessage(ctx, time.Now().Add(-alertsapp.DecisionMessageRetention))
		}})
	h := tgdecision.Handler{Key: key, Workflow: wf, Logger: logger,
		Users: telegramUsers{users: identitydb.NewUserRepository(inst.DB), telegram: identitydb.NewTelegramRepository(inst.DB)}}
	msg.Inbox.Handle(tgdecision.TopicCallback, identitytg.InboxHandler(h.Handle))
	return nil
}

// telegramUsers finds the enabled platform user linked to a Telegram account (one who must first change a temporary
// password may not act).
type telegramUsers struct {
	users    *identitydb.UserRepository
	telegram *identitydb.TelegramRepository
}

func (t telegramUsers) ByTelegramID(ctx context.Context, telegramID int64) (auth.Principal, bool, error) {
	link, err := t.telegram.IdentityByTelegramID(ctx, telegramID)
	if errors.Is(err, identity.ErrNotFound) {
		return auth.Principal{}, false, nil
	}
	if err != nil {
		return auth.Principal{}, false, err
	}
	u, err := t.users.ByID(ctx, link.UserID)
	if errors.Is(err, identity.ErrNotFound) {
		return auth.Principal{}, false, nil
	}
	if err != nil {
		return auth.Principal{}, false, err
	}
	if u.Disabled || u.MustChangePassword {
		return auth.Principal{}, false, nil
	}
	return auth.Principal{UserID: u.ID, Login: string(u.Login), Owner: u.Role == identity.RoleOwner}, true, nil
}

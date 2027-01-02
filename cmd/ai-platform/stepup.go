package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	alertsapp "github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/passkeys"
	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	identitytg "github.com/tr1gl1de/kindevai/internal/identity/adapters/telegram"
	"github.com/tr1gl1de/kindevai/internal/identity/app"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

// stepUpModule is step-up confirmation of dangerous Owner actions (KIN-137). Handler.RequireStepUp guards such
// actions (e.g. the runner terminal, KIN-139); the poller receives Telegram answers while a challenge is pending.
type stepUpModule struct {
	HTTP    *httpapi.StepUpHandler
	Service *app.StepUpService
	// Connection is the Owner's setting of how the bot reaches the Bot API (update mode, proxy) and its check.
	Connection *httpapi.TelegramConnectionHandler
	poller     *identitytg.Poller
	tg         *telegramRuntime
}

// newStepUp wires step-up; telegramAPI is the Bot API base ("" = api.telegram.org). Call it before msg.start.
func newStepUp(inst *bootstrap.Installation, msg *messagingModule, audit *auditModule, id *identityModule,
	telegramAPI string, logger *slog.Logger) *stepUpModule {
	vault := botTokenVault{&integrationsapp.Vault{Store: integrationsdb.New(inst.DB), Cipher: inst.Box, Now: time.Now}}
	repo := identitydb.NewStepUpRepository(inst.DB)
	svc := &app.StepUpService{
		Repo:      repo,
		Users:     identitydb.NewUserRepository(inst.DB),
		Telegram:  identitydb.NewTelegramRepository(inst.DB),
		Vault:     vault,
		Passwords: id.Hasher,
		Notifier:  stepUpNotifier{msg.Outbox},
		// KIN-152: a passkey is a step-up method; the handler's RP is set from --public-url by main.
		Passkeys:   identitydb.NewPasskeyRepository(inst.DB),
		Assertions: passkeys.Ceremony{Logger: logger},
		Tx:         db.Transactor{DB: inst.DB},
		Audit:      audit.Service,
		Now:        time.Now,
		Rand:       rand.Reader,
		Logger:     logger,
	}
	// The poller takes every client from the transport the sender uses too, polls all the time in the mode "always",
	// and restarts its long poll when the Owner saves a change, keeping its offset.
	tg := msg.telegram(inst, audit, logger)
	poller := identitytg.NewPoller(identitytg.PollerConfig{
		Token:     vault.BotToken,
		Pending:   svc.Pending,
		Inbox:     msg.Inbox,
		APIBase:   telegramAPI,
		Transport: tg.identityTransport,
		Always:    tg.always,
		Classify:  telegramReason,
		Logger:    logger,
	})
	svc.Wake = poller.Wake
	tg.onChanged(poller.Reconfigure)
	// "Check connection": queued by the HTTP handler, run here by the outbox worker with getMe through the same
	// transport; the poller's last outcome adds what getMe cannot see (409: another reader of the bot's updates).
	msg.Outbox.Handle(app.TopicTelegramConnectionCheck, connectionCheckWorker(tg.Service, &identitytg.Prober{
		Token: vault.BotToken, Transport: tg.identityTransport, Classify: telegramReason, Polls: poller.Status,
		APIBase: telegramAPI}, logger))
	msg.Inbox.Handle(identitytg.TopicStepUpCallback, identitytg.InboxHandler(svc.HandleTelegramCallback))
	h := &httpapi.StepUpHandler{
		Service:         svc,
		IPLimiter:       id.Auth.IPLimiter,
		LoginLimiter:    id.Auth.LoginLimiter,
		TelegramLimiter: ratelimit.New(ratelimit.Config{Burst: 5, Every: time.Minute, MaxKeys: 10_000}, time.Now),
		PasskeyLimiter:  ratelimit.New(ratelimit.Config{Burst: 20, Every: time.Minute, MaxKeys: 10_000}, time.Now),
		Logger:          logger,
	}
	// KIN-170: a passwordless account's first password is confirmed by step-up instead of a current password.
	if id.Accounts != nil {
		id.Accounts.Service.StepUp, id.Accounts.StepUp = svc, h
	}
	// KIN-173: a passwordless account links Telegram on the website with step-up instead of a password.
	if id.Telegram != nil && id.TelegramHTTP != nil {
		id.Telegram.StepUp, id.TelegramHTTP.StepUp = svc, h
	}
	// KIN-176: a Mini App session ends other sessions only after a step-up.
	if id.Sessions != nil {
		id.Sessions.Service.StepUp, id.Sessions.StepUp = svc, h
	}
	return &stepUpModule{HTTP: h, Service: svc, Connection: newTelegramConnectionHTTP(tg, h, logger), poller: poller, tg: tg}
}

// start runs the Telegram answer poller until ctx ends; stop waits for it.
func (m *stepUpModule) start(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { m.poller.Run(ctx) })
	return func() { cancel(); wg.Wait(); m.tg.Provider.Close() }
}

// stepUpNotifier sends the confirmation through the Alert Center's telegram.send outbox topic (inside the
// caller's transaction), with Confirm / Deny callback buttons.
type stepUpNotifier struct{ outbox *messaging.Outbox }

func (n stepUpNotifier) AskConfirmation(ctx context.Context, key string, chat int64, p identity.StepUpPrompt, confirm, deny string) error {
	b, err := json.Marshal(alertsapp.SendPayload{ChatID: chat, Text: p.Text, Actions: []alertsapp.CallbackAction{
		{Text: p.ConfirmLabel, Data: confirm}, {Text: p.DenyLabel, Data: deny}}})
	if err != nil {
		return err
	}
	if err := n.outbox.Enqueue(ctx, messaging.Message{Adapter: alertsapp.AdapterTelegram, Topic: alertsapp.TopicTelegramSend,
		Key: key, Payload: b}); err != nil {
		return fmt.Errorf("enqueueing step-up confirmation: %w", err)
	}
	return nil
}

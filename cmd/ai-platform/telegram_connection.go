package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
	"sync"
	"time"

	alertstg "github.com/tr1gl1de/kindevai/internal/alerts/adapters/telegram"
	identityhttp "github.com/tr1gl1de/kindevai/internal/identity/adapters/httpapi"
	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	identitytg "github.com/tr1gl1de/kindevai/internal/identity/adapters/telegram"
	identityapp "github.com/tr1gl1de/kindevai/internal/identity/app"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/platform/tgtransport"
)

// telegramAPIFor is nil in production (the Bot API is api.telegram.org); tests set it to point the served Control
// Plane of a data directory at a Bot API stand-in.
var telegramAPIFor func(dataDir string) string

// telegramAPIBase is the Bot API base of the installation in dataDir: "" for api.telegram.org.
func telegramAPIBase(dataDir string) string {
	if telegramAPIFor == nil {
		return ""
	}
	return telegramAPIFor(dataDir)
}

// telegramRuntime is how this process reaches the Telegram Bot API: the Owner's connection setting (update mode and
// proxy) and the one transport provider that the poller, the sender and the connection check take their HTTP clients
// from. The provider compares the setting's generation before every call, so a saved change applies to the next call
// of each of them; a long poll that is already open is ended through the change listeners.
type telegramRuntime struct {
	Service  *identityapp.TelegramConnectionService
	Provider *tgtransport.Provider
	repo     *identitydb.TelegramRepository

	mu        sync.Mutex
	listeners []func()
}

// telegram returns the installation's Telegram runtime, building it on the first call: the Alert Center's sender and
// the step-up poller are wired separately and must share one provider.
func (m *messagingModule) telegram(inst *bootstrap.Installation, audit *auditModule, logger *slog.Logger) *telegramRuntime {
	m.tgOnce.Do(func() {
		rt := &telegramRuntime{repo: identitydb.NewTelegramRepository(inst.DB)}
		rt.Service = &identityapp.TelegramConnectionService{
			Repo:      rt.repo,
			Vault:     proxyCredentialVault{&integrationsapp.Vault{Store: integrationsdb.New(inst.DB), Cipher: inst.Box, Now: time.Now}},
			Outbox:    m.Outbox,
			Tx:        db.Transactor{DB: inst.DB},
			Audit:     audit.Service,
			Now:       time.Now,
			NewID:     rand.Text,
			OnChanged: rt.changed,
			Logger:    logger,
		}
		rt.Provider = tgtransport.New(tgtransport.Options{
			Source: telegramSettings{rt: rt, tx: db.Transactor{DB: inst.DB}}, Logger: logger})
		m.tg = rt
	})
	return m.tg
}

// onChanged registers fn to run after every saved change of the connection setting; fn must not block.
func (rt *telegramRuntime) onChanged(fn func()) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.listeners = append(rt.listeners, fn)
}

func (rt *telegramRuntime) changed() {
	rt.mu.Lock()
	fns := append([]func(){}, rt.listeners...)
	rt.mu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// connection is the saved setting without the proxy credentials (no secret is decrypted for it); the defaults until
// the Owner saves one.
func (rt *telegramRuntime) connection(ctx context.Context) (identity.TelegramConnection, error) {
	c, _, err := rt.repo.Connection(ctx)
	if errors.Is(err, identity.ErrNotFound) {
		return identity.DefaultTelegramConnection(), nil
	}
	return c, err
}

// always reports the update mode "always" as saved now (the poller asks before every poll).
func (rt *telegramRuntime) always(ctx context.Context) (bool, error) {
	c, err := rt.connection(ctx)
	if err != nil {
		return false, err
	}
	return c.Mode == identity.UpdateAlways, nil
}

// identityTransport gives the identity context's poller and connection check their client.
func (rt *telegramRuntime) identityTransport(ctx context.Context, timeout time.Duration) (identitytg.Doer, error) {
	c, err := rt.Provider.Client(ctx, timeout)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// alertsTransport gives the Alert Center's sender its client.
func (rt *telegramRuntime) alertsTransport(ctx context.Context, timeout time.Duration) (alertstg.Doer, error) {
	c, err := rt.Provider.Client(ctx, timeout)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// telegramReason is the transport's reason code of a failed call, for the adapters' own classification.
func telegramReason(err error) string { return string(tgtransport.CodeOf(err)) }

// telegramSettings is the transport's view of the saved connection setting.
type telegramSettings struct {
	rt *telegramRuntime
	tx db.Transactor
}

// Generation reads the setting's generation before every Bot API call: one row, no secret decrypted.
func (s telegramSettings) Generation(ctx context.Context) (string, error) {
	c, err := s.rt.connection(ctx)
	if err != nil {
		return "", err
	}
	return strconv.FormatInt(c.Generation, 10), nil
}

// Load reads the address and the credentials in one transaction: a change saved in between must not pair the old
// address with the new login.
func (s telegramSettings) Load(ctx context.Context) (tgtransport.Settings, error) {
	var c identityapp.RuntimeConnection
	if err := s.tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		c, err = s.rt.Service.Current(ctx)
		return err
	}); err != nil {
		return tgtransport.Settings{}, err
	}
	out := tgtransport.Settings{Generation: strconv.FormatInt(c.Generation, 10)}
	if c.Proxy.IsZero() {
		return out, nil
	}
	out.Proxy = &tgtransport.Proxy{Scheme: string(c.Proxy.Scheme), Host: c.Proxy.Host, Port: c.Proxy.Port}
	if c.Credentials != nil {
		out.Proxy.Username, out.Proxy.Password = c.Credentials.Username, c.Credentials.Password
	}
	return out, nil
}

// proxyCredentialVault keeps the proxy login and password in the integrations context's encrypted vault (slot
// telegram.proxy_credentials) for the identity context, translating its errors.
type proxyCredentialVault struct{ vault *integrationsapp.Vault }

func (v proxyCredentialVault) ProxyCredentials(ctx context.Context) (identity.ProxyCredentials, error) {
	s, err := v.vault.Credential(ctx, integrations.SecretTelegramProxyCredentials)
	if errors.Is(err, integrations.ErrSecretNotSet) {
		return identity.ProxyCredentials{}, identity.ErrNotFound
	}
	if err != nil {
		return identity.ProxyCredentials{}, err
	}
	return identity.ParseProxyCredentials(s.Reveal())
}

func (v proxyCredentialVault) SetProxyCredentials(ctx context.Context, c identity.ProxyCredentials, by string) error {
	s, err := integrations.NewSecret(c.Encode())
	if err != nil {
		return errors.New("proxy credentials cannot be stored") // never the vault's text about the value
	}
	return v.vault.Put(ctx, integrations.SecretTelegramProxyCredentials, s, by)
}

func (v proxyCredentialVault) ClearProxyCredentials(ctx context.Context) error {
	return v.vault.Delete(ctx, integrations.SecretTelegramProxyCredentials)
}

// newTelegramConnectionHTTP serves the Owner's connection setting and the "check connection" button; every change
// asks for the step-up of the bot token (the proxy sees all of the bot's traffic).
func newTelegramConnectionHTTP(rt *telegramRuntime, stepUp *identityhttp.StepUpHandler, logger *slog.Logger) *identityhttp.TelegramConnectionHandler {
	return &identityhttp.TelegramConnectionHandler{Service: rt.Service, StepUp: stepUp, Logger: logger,
		CheckLimiter: ratelimit.New(ratelimit.Config{Burst: 10, Every: time.Minute, MaxKeys: 1_000}, time.Now)}
}

// connectionCheckWorker is the outbox handler of a connection check: getMe through the settings saved now, the outcome
// stored as a reason code. A failed getMe is the check's result, not a failed delivery; only a result that could not
// be stored is retried.
func connectionCheckWorker(svc *identityapp.TelegramConnectionService, prober *identitytg.Prober, logger *slog.Logger) messaging.DeliverFunc {
	return func(ctx context.Context, d messaging.Delivery) error {
		var req identityapp.ConnectionCheckRequested
		if err := json.Unmarshal(d.Payload, &req); err != nil || req.CheckID == "" {
			return messaging.Permanent(errors.New("telegram connection check: bad payload"))
		}
		username, err := prober.GetMe(ctx)
		if err != nil && ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return ctx.Err() // the process is stopping: the check is delivered again, or expires
		}
		out := identityapp.CheckOutcome{BotUsername: username}
		if err != nil {
			out = identityapp.CheckOutcome{Reason: identity.CheckReason(identitytg.ReasonOf(err))}
			// The error's text is free of the bot token and the proxy credentials (the transport scrubs it).
			logger.Info("telegram connection check failed", "check", req.CheckID, "reason", string(out.Reason), "err", err)
		}
		return svc.CompleteCheck(ctx, req.CheckID, out)
	}
}

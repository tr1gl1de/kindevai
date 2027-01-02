package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// ConnectionRepository stores how the bot reaches the Bot API and the latest connection check.
type ConnectionRepository interface {
	// Connection loads the saved setting and when it changed; domain.ErrNotFound until the Owner saves one.
	Connection(ctx context.Context) (domain.TelegramConnection, time.Time, error)
	SaveConnection(ctx context.Context, c domain.TelegramConnection, now time.Time) error
	// ConnectionCheck loads the latest check; domain.ErrNotFound if none was ever requested.
	ConnectionCheck(ctx context.Context) (domain.ConnectionCheck, error)
	// SaveConnectionCheck stores c as the latest check (a new ID replaces the previous check).
	SaveConnectionCheck(ctx context.Context, c domain.ConnectionCheck) error
}

// ProxyCredentialVault keeps the proxy login and password encrypted at rest (integrations vault, slot
// telegram.proxy_credentials).
type ProxyCredentialVault interface {
	ProxyCredentials(ctx context.Context) (domain.ProxyCredentials, error) // domain.ErrNotFound if not set
	SetProxyCredentials(ctx context.Context, c domain.ProxyCredentials, by string) error
	ClearProxyCredentials(ctx context.Context) error // no error if not set
}

const (
	// KindTelegramConnectionUpdated is the audit kind of a change to the update mode or the proxy.
	KindTelegramConnectionUpdated = "telegram.connection_updated"

	// AdapterTelegramCheck is the outbox adapter of connection checks. It is not "telegram" on purpose: that
	// adapter's circuit opens when the Bot API keeps failing, which is exactly when the Owner presses the button.
	AdapterTelegramCheck = "telegram_check"
	// TopicTelegramConnectionCheck asks the worker to call getMe through the current settings and report the result
	// with CompleteCheck. The payload is ConnectionCheckRequested.
	TopicTelegramConnectionCheck = "telegram_check.get_me"
)

// ErrConnectionCheckUnavailable means this process has no worker for connection checks.
var ErrConnectionCheckUnavailable = errors.New("telegram connection check is not available")

// ConnectionCheckRequested is the payload of TopicTelegramConnectionCheck. It names the check only: the worker reads
// the proxy and the bot token itself when it runs.
type ConnectionCheckRequested struct {
	CheckID string `json:"checkId"`
}

// TelegramConnectionService is the Owner's setting of how the bot reaches the Telegram Bot API (when it polls for
// updates, through which proxy) and the "check connection" run. It makes no network calls: a saved change is
// announced through OnChanged, and a check is a message in the outbox.
type TelegramConnectionService struct {
	Repo  ConnectionRepository
	Vault ProxyCredentialVault
	// Outbox carries connection checks; nil: checks are refused with ErrConnectionCheckUnavailable.
	Outbox Outbox
	Tx     TxRunner
	Audit  AuditLog
	Now    func() time.Time
	NewID  func() string
	// OnChanged, if set, is called after a change is committed, so the running poller and sender reload. It must
	// not block.
	OnChanged func()
	Logger    *slog.Logger
}

func (s *TelegramConnectionService) logger() *slog.Logger {
	if s.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Logger
}

// ConnectionInput is what the Owner submits. The login and password are write-only: both empty keeps what is
// stored, ClearProxyCredentials removes it, and an empty ProxyURL removes the proxy together with its credentials.
type ConnectionInput struct {
	UpdateMode            string
	ProxyURL              string
	ProxyUsername         string
	ProxyPassword         string
	ClearProxyCredentials bool
}

// ConnectionView is the Owner's view of the setting. The proxy is shown without credentials; of those only whether
// they are set.
type ConnectionView struct {
	UpdateMode          domain.UpdateMode
	ProxyURL            string
	ProxyCredentialsSet bool
	Generation          int64
	UpdatedAt           time.Time // zero until the Owner saves a setting
}

// What happens to the stored credentials on a save.
const (
	credentialsKeep = iota
	credentialsSet
	credentialsClear
)

type connectionChange struct {
	mode        domain.UpdateMode
	proxy       domain.ProxyAddress
	credentials domain.ProxyCredentials
	action      int
}

func parseConnection(actor auth.Principal, in ConnectionInput) (connectionChange, error) {
	var c connectionChange
	if err := ownerOnly(actor); err != nil {
		return c, err
	}
	var err error
	if c.mode, err = domain.NewUpdateMode(in.UpdateMode); err != nil {
		return c, err
	}
	given := in.ProxyUsername != "" || in.ProxyPassword != ""
	if in.ProxyURL == "" { // no proxy: nothing to authenticate to
		if given {
			return c, &domain.ValidationError{Field: "proxyUrl", Code: "proxy_url_required"}
		}
		c.action = credentialsClear
		return c, nil
	}
	if c.proxy, err = domain.NewProxyAddress(in.ProxyURL); err != nil {
		return c, err
	}
	switch {
	case given && in.ClearProxyCredentials:
		return c, &domain.ValidationError{Field: "clearProxyCredentials", Code: "proxy_credentials_conflict"}
	case given:
		if c.credentials, err = domain.NewProxyCredentials(in.ProxyUsername, in.ProxyPassword); err != nil {
			return c, err
		}
		c.action = credentialsSet
	case in.ClearProxyCredentials:
		c.action = credentialsClear
	}
	return c, nil
}

// CheckSaveSettings refuses a change before the step-up it needs: not the Owner, a bad mode, proxy address, login or
// password. It reads and changes nothing.
func (s *TelegramConnectionService) CheckSaveSettings(actor auth.Principal, in ConnectionInput) error {
	_, err := parseConnection(actor, in)
	return err
}

// Settings returns the setting (Owner only); the defaults until one is saved.
func (s *TelegramConnectionService) Settings(ctx context.Context, actor auth.Principal) (ConnectionView, error) {
	if err := ownerOnly(actor); err != nil {
		return ConnectionView{}, err
	}
	return s.view(ctx)
}

func (s *TelegramConnectionService) connection(ctx context.Context) (domain.TelegramConnection, time.Time, error) {
	c, at, err := s.Repo.Connection(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.DefaultTelegramConnection(), time.Time{}, nil
	}
	if err != nil {
		return domain.TelegramConnection{}, time.Time{}, fmt.Errorf("loading Telegram connection settings: %w", err)
	}
	return c, at, nil
}

// credentials returns the stored proxy credentials, or nil.
func (s *TelegramConnectionService) credentials(ctx context.Context) (*domain.ProxyCredentials, error) {
	c, err := s.Vault.ProxyCredentials(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading proxy credentials: %w", err)
	}
	return &c, nil
}

func (s *TelegramConnectionService) view(ctx context.Context) (ConnectionView, error) {
	c, at, err := s.connection(ctx)
	if err != nil {
		return ConnectionView{}, err
	}
	v := ConnectionView{UpdateMode: c.Mode, ProxyURL: c.Proxy.String(), Generation: c.Generation, UpdatedAt: at}
	if !c.Proxy.IsZero() {
		cr, err := s.credentials(ctx)
		if err != nil {
			return ConnectionView{}, err
		}
		v.ProxyCredentialsSet = cr != nil
	}
	return v, nil
}

// SaveSettings stores the update mode and the proxy (Owner only) and audits the change without the credentials.
// The login and password go to the vault; leaving both empty keeps the stored ones, removing the proxy removes them.
// The handler asks for a step-up first.
func (s *TelegramConnectionService) SaveSettings(ctx context.Context, actor auth.Principal, in ConnectionInput) (ConnectionView, error) {
	ch, err := parseConnection(actor, in)
	if err != nil {
		return ConnectionView{}, err
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		old, _, err := s.connection(ctx)
		if err != nil {
			return err
		}
		stored, err := s.credentials(ctx)
		if err != nil {
			return err
		}
		next := domain.TelegramConnection{Mode: ch.mode, Proxy: ch.proxy, Generation: old.Generation + 1}
		if err := s.Repo.SaveConnection(ctx, next, s.Now()); err != nil {
			return fmt.Errorf("saving Telegram connection settings: %w", err)
		}
		proxyAuth := "none"
		switch {
		case ch.action == credentialsSet:
			if err := s.Vault.SetProxyCredentials(ctx, ch.credentials, actor.UserID); err != nil {
				return fmt.Errorf("storing proxy credentials: %w", err)
			}
			proxyAuth = "set"
		case ch.action == credentialsClear:
			if err := s.Vault.ClearProxyCredentials(ctx); err != nil {
				return fmt.Errorf("removing proxy credentials: %w", err)
			}
			if stored != nil {
				proxyAuth = "cleared"
			}
		case stored != nil:
			proxyAuth = "kept"
		}
		proxy := next.Proxy.String()
		if proxy == "" {
			proxy = "none"
		}
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindTelegramConnectionUpdated,
			Subject: "integration:telegram", Details: map[string]string{"updateMode": string(next.Mode), "proxy": proxy,
				"proxyAuth": proxyAuth, "generation": strconv.FormatInt(next.Generation, 10)}})
	})
	if err != nil {
		return ConnectionView{}, err
	}
	if s.OnChanged != nil {
		s.OnChanged()
	}
	return s.view(ctx)
}

// RuntimeConnection is what the bot's HTTP clients need: the setting with the proxy credentials in the clear. It is
// for the process's own poller, sender and connection check, never for an API response.
type RuntimeConnection struct {
	domain.TelegramConnection
	Credentials *domain.ProxyCredentials // nil: the proxy needs no login
}

// Current returns the setting in force with its credentials. Generation tells a client whether what it built its
// transport from is still current.
func (s *TelegramConnectionService) Current(ctx context.Context) (RuntimeConnection, error) {
	c, _, err := s.connection(ctx)
	if err != nil {
		return RuntimeConnection{}, err
	}
	rc := RuntimeConnection{TelegramConnection: c}
	if c.Proxy.IsZero() {
		return rc, nil
	}
	if rc.Credentials, err = s.credentials(ctx); err != nil {
		return RuntimeConnection{}, err
	}
	return rc, nil
}

// RequestCheck queues a connection check (Owner only) and returns it as pending; the HTTP request itself never
// calls Telegram. While a check is still running it is returned instead of queueing another.
func (s *TelegramConnectionService) RequestCheck(ctx context.Context, actor auth.Principal) (domain.ConnectionCheck, error) {
	if err := ownerOnly(actor); err != nil {
		return domain.ConnectionCheck{}, err
	}
	if s.Outbox == nil {
		return domain.ConnectionCheck{}, ErrConnectionCheckUnavailable
	}
	var check domain.ConnectionCheck
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		now := s.Now()
		last, err := s.Repo.ConnectionCheck(ctx)
		switch {
		case err == nil && last.Waiting(now):
			check = last
			return nil
		case err != nil && !errors.Is(err, domain.ErrNotFound):
			return fmt.Errorf("loading connection check: %w", err)
		}
		c, _, err := s.connection(ctx)
		if err != nil {
			return err
		}
		check = domain.NewConnectionCheck(s.NewID(), c.Generation, now)
		if err := s.Repo.SaveConnectionCheck(ctx, check); err != nil {
			return fmt.Errorf("saving connection check: %w", err)
		}
		payload, err := json.Marshal(ConnectionCheckRequested{CheckID: check.ID})
		if err != nil {
			return fmt.Errorf("encoding connection check: %w", err)
		}
		if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterTelegramCheck, Topic: TopicTelegramConnectionCheck,
			Key: "connection-check/" + check.ID, Payload: payload}); err != nil {
			return fmt.Errorf("queueing connection check: %w", err)
		}
		return nil
	})
	if err != nil {
		return domain.ConnectionCheck{}, err
	}
	return check, nil
}

// LastCheck returns the latest connection check as it stands now (Owner only); domain.ErrNotFound if none was
// requested yet.
func (s *TelegramConnectionService) LastCheck(ctx context.Context, actor auth.Principal) (domain.ConnectionCheck, error) {
	if err := ownerOnly(actor); err != nil {
		return domain.ConnectionCheck{}, err
	}
	c, err := s.Repo.ConnectionCheck(ctx)
	if errors.Is(err, domain.ErrNotFound) {
		return domain.ConnectionCheck{}, err
	}
	if err != nil {
		return domain.ConnectionCheck{}, fmt.Errorf("loading connection check: %w", err)
	}
	return c.At(s.Now()), nil
}

// CheckOutcome is what the worker found: the bot that answered getMe, or why nobody did.
type CheckOutcome struct {
	BotUsername string             // getMe answered
	Reason      domain.CheckReason // empty: it worked
}

// CompleteCheck stores the outcome of check checkID; the outbox worker calls it. A check that was replaced by a newer
// one or is already finished is left alone (a message may be delivered twice), without an error.
func (s *TelegramConnectionService) CompleteCheck(ctx context.Context, checkID string, out CheckOutcome) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		c, err := s.Repo.ConnectionCheck(ctx)
		if errors.Is(err, domain.ErrNotFound) || err == nil && c.ID != checkID {
			s.logger().Info("connection check result dropped: the check was replaced", "check", checkID)
			return nil
		}
		if err != nil {
			return fmt.Errorf("loading connection check: %w", err)
		}
		changed := false
		if out.Reason == "" {
			changed = c.Succeed(out.BotUsername, s.Now())
		} else {
			changed = c.Fail(out.Reason, s.Now())
		}
		if !changed {
			return nil
		}
		if err := s.Repo.SaveConnectionCheck(ctx, c); err != nil {
			return fmt.Errorf("saving connection check: %w", err)
		}
		return nil
	})
}

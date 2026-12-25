package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strconv"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// Audit kinds and the Alert Center topic of Owner recovery (KIN-149).
const (
	KindOwnerRecoveryIssued = "auth.owner_recovery_issued"
	KindOwnerRecovered      = "auth.owner_recovered"

	AdapterAlerts       = "alerts"
	TopicOwnerRecovered = "alerts.owner_recovered"
)

// ErrOwnerAmbiguous means several Owners exist and the command must name one.
var ErrOwnerAmbiguous = errors.New("several Owner accounts: pass --login")

// ErrNoOwner means the installation has no Owner yet (finish the first-run setup instead).
var ErrNoOwner = errors.New("no Owner account: finish the first-run setup instead")

// RecoveryRepository stores recovery tokens.
type RecoveryRepository interface {
	Create(ctx context.Context, t domain.RecoveryToken) error
	RevokePending(ctx context.Context, userID string, now time.Time) error
	ByTokenHash(ctx context.Context, hash []byte) (domain.RecoveryToken, error) // domain.ErrNotFound
	Consume(ctx context.Context, id string, now time.Time) (bool, error)
	DeleteBefore(ctx context.Context, cutoff time.Time) error
}

// PasskeyInfo is a passkey as the recovery page lists it.
type PasskeyInfo struct {
	ID        string
	Name      string
	CreatedAt time.Time
}

// RecoveryPasskeys lists and revokes a user's passkeys (KIN-147 plugs its credential store in here).
type RecoveryPasskeys interface {
	ListByUser(ctx context.Context, userID string) ([]PasskeyInfo, error)
	DeleteByUser(ctx context.Context, userID string) (int, error)
}

// StepUpRevoker cancels a user's pending and granted step-up confirmations (KIN-137 plugs in here).
type StepUpRevoker interface {
	RevokeByUser(ctx context.Context, userID string) error
}

// RecoveryTelegram reads and removes the Owner's Telegram link (KIN-196); TelegramRepository satisfies it.
type RecoveryTelegram interface {
	IdentityByUser(ctx context.Context, userID string) (domain.TelegramIdentity, error) // domain.ErrNotFound
	DeleteIdentity(ctx context.Context, userID string) (bool, error)
	CancelOpenLinkRequests(ctx context.Context, userID string, now time.Time) error
}

// RecoverySessions ends all of a user's sessions and opens the new one.
type RecoverySessions interface {
	Create(ctx context.Context, s domain.Session) error
	DeleteByUser(ctx context.Context, userID string, keep []byte) error
}

// Outbox stores outgoing messages in the caller's transaction.
type Outbox interface {
	Enqueue(ctx context.Context, m messaging.Message) error
}

// OwnerRecoveredEvent is the payload of TopicOwnerRecovered: the Alert Center raises a critical alert, sent to the
// Owners over Telegram when linked.
type OwnerRecoveredEvent struct {
	UserID     string `json:"userId"`
	Login      string `json:"login"`
	RecoveryID string `json:"recoveryId"`
	At         string `json:"at"`
}

// RecoveryService implements Owner access recovery (KIN-149). The host shell is the trust anchor: Issue is called
// only by `ai-platform recover-owner`, which reads the data directory directly; the link it prints lets the holder
// set a new Owner password once, within RecoveryTTL.
type RecoveryService struct {
	// MCPTokens of the recovered account are revoked: whoever took it over may have made one (nil: none).
	MCPTokens  CredentialRevoker
	Recoveries RecoveryRepository
	Accounts   AccountRepository
	Sessions   RecoverySessions
	Hasher     PasswordHashVerifier
	Passkeys   RecoveryPasskeys // optional until KIN-147
	StepUp     StepUpRevoker
	Telegram   RecoveryTelegram  // KIN-196: the link an attacker may have added is shown and removed
	Outbox     Outbox            // optional: no Telegram alert without it
	Enrolment  RecoveryEnrolment // KIN-443: a passwordless Owner may enrol a passkey instead; nil: password only
	Tx         TxRunner
	Audit      AuditLog
	Rand       io.Reader
	Now        func() time.Time
	NewID      func() string
}

// Issue creates a recovery link for the Owner with login (empty: the only Owner) and revokes their earlier ones.
// It returns the plaintext token, printed once; nothing else secret is read or returned.
func (s *RecoveryService) Issue(ctx context.Context, login string) (string, domain.RecoveryToken, domain.User, error) {
	u, err := s.owner(ctx, login)
	if err != nil {
		return "", domain.RecoveryToken{}, domain.User{}, err
	}
	plain, hash, err := domain.NewRecoveryToken(s.Rand)
	if err != nil {
		return "", domain.RecoveryToken{}, domain.User{}, err
	}
	now := s.Now()
	t := domain.NewRecovery(s.NewID(), hash, u.ID, now)
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.Recoveries.DeleteBefore(ctx, now.Add(-24*time.Hour)); err != nil {
			return err
		}
		if err := s.Recoveries.RevokePending(ctx, u.ID, now); err != nil {
			return err
		}
		if err := s.Recoveries.Create(ctx, t); err != nil {
			return err
		}
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.Actor{Type: auditapp.System().Type, ID: "host",
			Label: "host shell"}, Kind: KindOwnerRecoveryIssued, Subject: userSubject(u.ID),
			Details: map[string]string{"login": string(u.Login), "expiresAt": t.ExpiresAt.UTC().Format(time.RFC3339)}})
	})
	if err != nil {
		return "", domain.RecoveryToken{}, domain.User{}, err
	}
	return plain, t, u, nil
}

func (s *RecoveryService) owner(ctx context.Context, login string) (domain.User, error) {
	if login != "" {
		l, err := domain.NewLogin(login)
		if err != nil {
			return domain.User{}, err
		}
		u, err := s.Accounts.ByLogin(ctx, l)
		if err != nil {
			return domain.User{}, err
		}
		if u.Role != domain.RoleOwner {
			return domain.User{}, domain.ErrForbidden
		}
		return u, nil
	}
	all, err := s.Accounts.List(ctx)
	if err != nil {
		return domain.User{}, err
	}
	var owners []domain.User
	for _, u := range all {
		if u.Role == domain.RoleOwner {
			owners = append(owners, u)
		}
	}
	switch len(owners) {
	case 0:
		return domain.User{}, ErrNoOwner
	case 1:
		return owners[0], nil
	}
	return domain.User{}, ErrOwnerAmbiguous
}

// RecoveryPreview is what the link holder sees before choosing the new password.
type RecoveryPreview struct {
	Login     domain.Login
	ExpiresAt time.Time
	Passkeys  []PasskeyInfo
	Telegram  *domain.TelegramIdentity // the linked Telegram account, removed on completion unless kept
	// HasPassword: the Owner has a password; recovery replaces it, or clears it when a passkey is enrolled instead
	// (KIN-443).
	HasPassword bool
}

// RecoveryOptions are the link holder's choices on completion. By default recovery removes every sign-in method
// besides the new password, since whoever took the account over may have added their own (KIN-196).
type RecoveryOptions struct {
	KeepPasskeys bool // keep the registered passkeys
	KeepTelegram bool // keep the linked Telegram account
}

// load resolves a presented token to its usable record and Owner.
func (s *RecoveryService) load(ctx context.Context, token string) (domain.RecoveryToken, domain.User, error) {
	if token == "" {
		return domain.RecoveryToken{}, domain.User{}, domain.ErrRecoveryInvalid
	}
	t, err := s.Recoveries.ByTokenHash(ctx, domain.HashRecoveryToken(token))
	if errors.Is(err, domain.ErrNotFound) {
		return domain.RecoveryToken{}, domain.User{}, domain.ErrRecoveryInvalid
	}
	if err != nil {
		return domain.RecoveryToken{}, domain.User{}, err
	}
	if err := t.Usable(s.Now()); err != nil {
		return domain.RecoveryToken{}, domain.User{}, err
	}
	u, err := s.Accounts.ByID(ctx, t.UserID)
	if errors.Is(err, domain.ErrNotFound) || err == nil && u.Role != domain.RoleOwner {
		return domain.RecoveryToken{}, domain.User{}, domain.ErrRecoveryInvalid // no longer an Owner
	}
	if err != nil {
		return domain.RecoveryToken{}, domain.User{}, err
	}
	return t, u, nil
}

// Preview checks a token and returns the Owner's login, passkeys (kept unless revoked on completion) and linked
// Telegram account (removed unless kept).
func (s *RecoveryService) Preview(ctx context.Context, token string) (RecoveryPreview, error) {
	t, u, err := s.load(ctx, token)
	if err != nil {
		return RecoveryPreview{}, err
	}
	p := RecoveryPreview{Login: u.Login, ExpiresAt: t.ExpiresAt, Passkeys: []PasskeyInfo{}, HasPassword: u.HasPassword()}
	if s.Passkeys != nil {
		if p.Passkeys, err = s.Passkeys.ListByUser(ctx, u.ID); err != nil {
			return RecoveryPreview{}, fmt.Errorf("listing passkeys: %w", err)
		}
	}
	switch id, err := s.Telegram.IdentityByUser(ctx, u.ID); {
	case err == nil:
		p.Telegram = &id
	case !errors.Is(err, domain.ErrNotFound):
		return RecoveryPreview{}, fmt.Errorf("loading Telegram link: %w", err)
	}
	return p, nil
}

// unlinkTelegram removes the Owner's Telegram link unless kept, cancels their open link requests and audits the
// removal; it returns the removed Telegram id ("" if none). Telegram sessions end with all the others.
func (s *RecoveryService) unlinkTelegram(ctx context.Context, u domain.User, keep bool, now time.Time) (string, error) {
	if err := s.Telegram.CancelOpenLinkRequests(ctx, u.ID, now); err != nil {
		return "", fmt.Errorf("cancelling Telegram link requests: %w", err)
	}
	if keep {
		return "", nil
	}
	id, err := s.Telegram.IdentityByUser(ctx, u.ID)
	if errors.Is(err, domain.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("loading Telegram link: %w", err)
	}
	if _, err := s.Telegram.DeleteIdentity(ctx, u.ID); err != nil {
		return "", fmt.Errorf("unlinking Telegram: %w", err)
	}
	tgID := strconv.FormatInt(id.TelegramID, 10)
	return tgID, record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.User(u.ID, string(u.Login)), Kind: KindTelegramUnlinked,
		Subject: userSubject(u.ID), Details: map[string]string{"telegramId": tgID, "reason": "owner_recovery"}})
}

// How the Owner proved themselves on recovery, recorded in auth.owner_recovered (KIN-443).
const (
	recoveryByPassword = "password"
	recoveryByPasskey  = "passkey"
)

// Complete spends the token: sets the Owner's new password, ends all their sessions and step-up grants, removes
// their Telegram link and passkeys unless kept, records auth.owner_recovered, queues the alert
// and opens a new session, whose plaintext token is returned. From there the Owner can add any sign-in method. The
// alert's Telegram recipients are resolved after this transaction commits, so a removed chat never gets it.
func (s *RecoveryService) Complete(ctx context.Context, token, newPassword string, opts RecoveryOptions, client string) (string, domain.User, error) {
	_, u, err := s.load(ctx, token)
	if err != nil {
		return "", domain.User{}, err
	}
	if err := domain.ValidatePassword(newPassword, u.Login); err != nil {
		return "", domain.User{}, err
	}
	hash, err := s.Hasher.Hash(ctx, newPassword)
	if err != nil {
		return "", domain.User{}, fmt.Errorf("hashing password: %w", err)
	}
	return s.finish(ctx, token, opts, client, recoveryByPassword, func(ctx context.Context, u domain.User) (map[string]string, error) {
		if err := s.Accounts.SetPassword(ctx, u.ID, hash, false); err != nil {
			return nil, fmt.Errorf("updating password: %w", err)
		}
		return nil, nil
	})
}

// finish spends the token in one transaction: setCredential gives the Owner their new way in (after the old
// passkeys are removed unless kept), then every session and step-up grant ends, a new session opens, the alert
// is queued and auth.owner_recovered records method and the details setCredential returns.
func (s *RecoveryService) finish(ctx context.Context, token string, opts RecoveryOptions, client, method string,
	setCredential func(ctx context.Context, u domain.User) (map[string]string, error)) (string, domain.User, error) {
	var u domain.User
	now := s.Now()
	plain, sess, err := domain.NewSession(s.Rand, "", now)
	if err != nil {
		return "", domain.User{}, err
	}
	sess.Client = sessionClient(ctx) // KIN-176: shown in the sessions list
	if method == recoveryByPasskey {
		sess.Via = domain.ViaPasskey
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		t, u2, err := s.load(ctx, token) // re-checked in the transaction: the token or the role may have changed
		if err != nil {
			return err
		}
		if ok, err := s.Recoveries.Consume(ctx, t.ID, now); err != nil {
			return err
		} else if !ok {
			return domain.ErrRecoveryUsed
		}
		u = u2
		sess.UserID = u.ID
		if err := s.Sessions.DeleteByUser(ctx, u.ID, nil); err != nil {
			return fmt.Errorf("revoking sessions: %w", err)
		}
		if err := revokeCredentials(ctx, s.MCPTokens, u.ID); err != nil {
			return err
		}
		if err := s.StepUp.RevokeByUser(ctx, u.ID); err != nil {
			return fmt.Errorf("revoking step-up grants: %w", err)
		}
		tgID, err := s.unlinkTelegram(ctx, u, opts.KeepTelegram, now)
		if err != nil {
			return err
		}
		revoked := 0
		if !opts.KeepPasskeys && s.Passkeys != nil {
			if revoked, err = s.Passkeys.DeleteByUser(ctx, u.ID); err != nil {
				return fmt.Errorf("revoking passkeys: %w", err)
			}
		}
		extra, err := setCredential(ctx, u)
		if err != nil {
			return err
		}
		if err := s.Sessions.Create(ctx, sess); err != nil {
			return fmt.Errorf("creating session: %w", err)
		}
		if s.Outbox != nil {
			b, err := json.Marshal(OwnerRecoveredEvent{UserID: u.ID, Login: string(u.Login), RecoveryID: t.ID,
				At: now.UTC().Format(time.RFC3339Nano)})
			if err != nil {
				return err
			}
			if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterAlerts, Topic: TopicOwnerRecovered,
				Key: "owner-recovered/" + t.ID, Payload: b}); err != nil {
				return fmt.Errorf("queueing the recovery alert: %w", err)
			}
		}
		details := map[string]string{"ip": client, "passkeysRevoked": strconv.Itoa(revoked),
			"telegramUnlinked": strconv.FormatBool(tgID != ""), "method": method}
		if tgID != "" {
			details["telegramId"] = tgID
		}
		maps.Copy(details, extra)
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.User(u.ID, string(u.Login)), Kind: KindOwnerRecovered,
			Subject: userSubject(u.ID), Details: details})
	})
	if err != nil {
		return "", domain.User{}, err
	}
	u.MustChangePassword = false
	return plain, u, nil
}

package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// Audit event kinds of step-up confirmation (KIN-137).
const (
	KindStepUpGranted = "auth.step_up_granted"
	KindStepUpDenied  = "auth.step_up_denied"
)

// Reasons recorded with auth.step_up_denied.
const (
	denyWrongPassword   = "wrong_password"
	denyTelegramDenied  = "denied_in_telegram"
	denyForeignTelegram = "foreign_telegram_user"
)

// stepUpRetention: expired grants and challenges older than this are purged when a new one is created.
const stepUpRetention = time.Hour

// StepUpRepository stores grants and Telegram challenges; rows disappear with their session.
type StepUpRepository interface {
	CreateGrant(ctx context.Context, g domain.StepUpGrant) error
	// ConsumeGrant atomically marks one usable grant of (session, scope) used; false when there is none.
	ConsumeGrant(ctx context.Context, sessionHash []byte, scope domain.StepUpScope, now time.Time) (bool, error)
	// SessionGrants lists the session's grants that have not expired at now (KIN-440 sensitive reuse).
	SessionGrants(ctx context.Context, sessionHash []byte, now time.Time) ([]domain.StepUpGrant, error)
	CreateChallenge(ctx context.Context, c domain.StepUpChallenge) error
	Challenge(ctx context.Context, id string) (domain.StepUpChallenge, error) // domain.ErrNotFound
	// SaveDecision stores a decided challenge; domain.ErrStepUpChallengeClosed if it was decided already.
	SaveDecision(ctx context.Context, c domain.StepUpChallenge) error
	HasPendingChallenges(ctx context.Context, now time.Time) (bool, error)
	DeleteBefore(ctx context.Context, cutoff time.Time) error
}

// StepUpIdentities finds the user's linked Telegram account.
type StepUpIdentities interface {
	IdentityByUser(ctx context.Context, userID string) (domain.TelegramIdentity, error) // domain.ErrNotFound
}

// StepUpNotifier asks the user in Telegram. It must enqueue durably in the caller's transaction (outbox), never
// call Telegram inline; key is the idempotency key.
type StepUpNotifier interface {
	AskConfirmation(ctx context.Context, key string, chatID int64, p domain.StepUpPrompt, confirmData, denyData string) error
}

// StepUpService implements step-up confirmation of dangerous and sensitive actions: a passkey assertion
// (stepup_passkey.go), password re-entry or a Telegram button, each one turning into a grant bound to the session and
// an action scope — single use for a dangerous scope, reusable for 5 minutes for a sensitive one (KIN-440).
type StepUpService struct {
	Repo      StepUpRepository
	Users     UserRepository
	Telegram  StepUpIdentities
	Vault     BotTokenVault // the bot must be configured for the telegram method
	Passwords PasswordVerifier
	Notifier  StepUpNotifier
	// Passkeys and Assertions enable the passkey method (KIN-152); nil leaves it off.
	Passkeys   StepUpPasskeys
	Assertions PasskeyAssertion
	Tx         TxRunner
	Audit      AuditLog
	Now        func() time.Time
	Rand       io.Reader
	// Wake, if set, is called after a challenge is stored so the Telegram update poller starts listening.
	Wake   func()
	Logger *slog.Logger
}

func (s *StepUpService) logger() *slog.Logger {
	if s.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Logger
}

// Methods lists the step-up methods of userID. The passkey method is listed when the user has a passkey; whether
// the page's address and browser can use it is decided by the caller (HTTP: the relying party; UI: WebAuthn).
func (s *StepUpService) Methods(ctx context.Context, userID string) ([]domain.StepUpMethod, error) {
	u, err := s.Users.ByID(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("loading user: %w", err)
	}
	_, linked, err := s.telegramChat(ctx, userID)
	if err != nil {
		return nil, err
	}
	var available []domain.StepUpMethod
	hasPasskey, err := s.hasPasskey(ctx, userID)
	if err != nil {
		return nil, err
	}
	if hasPasskey {
		available = append(available, domain.StepUpPasskey)
	}
	if u.HasPassword() {
		available = append(available, domain.StepUpPassword)
	}
	if linked {
		available = append(available, domain.StepUpTelegram)
	}
	return domain.StepUpMethods(available...), nil
}

// telegramChat returns the user's Telegram id (= private chat id) when the bot is configured and linked.
func (s *StepUpService) telegramChat(ctx context.Context, userID string) (int64, bool, error) {
	if s.Telegram == nil || s.Vault == nil || s.Notifier == nil {
		return 0, false, nil
	}
	id, err := s.Telegram.IdentityByUser(ctx, userID)
	if errors.Is(err, domain.ErrNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("loading Telegram identity: %w", err)
	}
	if _, err := s.Vault.BotToken(ctx); errors.Is(err, domain.ErrNotFound) {
		return 0, false, nil
	} else if err != nil {
		return 0, false, fmt.Errorf("reading bot token: %w", err)
	}
	return id.TelegramID, true, nil
}

func (s *StepUpService) allowed(ctx context.Context, userID string, m domain.StepUpMethod) error {
	methods, err := s.Methods(ctx, userID)
	if err != nil {
		return err
	}
	for _, x := range methods {
		if x == m {
			return nil
		}
	}
	return domain.ErrStepUpMethodNotAllowed
}

// ConfirmPassword checks the actor's password again and grants scope to the session sessionHash. A wrong password
// is domain.ErrInvalidCredentials and is audited as auth.step_up_denied (the caller applies the login rate limits).
func (s *StepUpService) ConfirmPassword(ctx context.Context, actor auth.Principal, sessionHash []byte, scope, password, client string) (domain.StepUpGrant, error) {
	sc, err := domain.NewStepUpScope(scope)
	if err != nil {
		return domain.StepUpGrant{}, err
	}
	if len(sessionHash) == 0 {
		return domain.StepUpGrant{}, domain.ErrUnauthenticated
	}
	if err := s.allowed(ctx, actor.UserID, domain.StepUpPassword); err != nil {
		return domain.StepUpGrant{}, err
	}
	u, err := s.Users.ByID(ctx, actor.UserID)
	if err != nil {
		return domain.StepUpGrant{}, fmt.Errorf("loading user: %w", err)
	}
	ok, err := s.Passwords.Verify(ctx, u.PasswordHash, password)
	if err != nil {
		return domain.StepUpGrant{}, fmt.Errorf("verifying password: %w", err)
	}
	if !ok {
		if err := s.inTx(ctx, func(ctx context.Context) error {
			return s.recordDenied(ctx, auditapp.UserActor(actor), actor.UserID, domain.StepUpPassword, sc, denyWrongPassword,
				map[string]string{"ip": client})
		}); err != nil {
			s.logger().Error("recording denied step-up", "err", err)
		}
		return domain.StepUpGrant{}, domain.ErrInvalidCredentials
	}
	var g domain.StepUpGrant
	err = s.inTx(ctx, func(ctx context.Context) error {
		var err error
		g, err = s.grant(ctx, auditapp.UserActor(actor), sessionHash, actor.UserID, sc, domain.StepUpPassword,
			map[string]string{"ip": client})
		return err
	})
	return g, err
}

// grant stores a new grant and audits it; runs inside a transaction.
func (s *StepUpService) grant(ctx context.Context, actor auditapp.Actor, sessionHash []byte, userID string, sc domain.StepUpScope,
	m domain.StepUpMethod, details map[string]string) (domain.StepUpGrant, error) {
	id, err := domain.NewStepUpID(s.Rand)
	if err != nil {
		return domain.StepUpGrant{}, err
	}
	now := s.Now()
	if err := s.Repo.DeleteBefore(ctx, now.Add(-stepUpRetention)); err != nil {
		return domain.StepUpGrant{}, err
	}
	g := domain.NewStepUpGrant(id, sessionHash, userID, sc, m, now)
	if err := s.Repo.CreateGrant(ctx, g); err != nil {
		return domain.StepUpGrant{}, err
	}
	d := map[string]string{"method": string(m), "scope": string(sc)}
	for k, v := range details {
		d[k] = v
	}
	return g, record(ctx, s.Audit, auditapp.Entry{Actor: actor, Kind: KindStepUpGranted, Subject: userSubject(userID), Details: d})
}

func (s *StepUpService) recordDenied(ctx context.Context, actor auditapp.Actor, userID string, m domain.StepUpMethod,
	sc domain.StepUpScope, reason string, details map[string]string) error {
	d := map[string]string{"method": string(m), "scope": string(sc), "reason": reason}
	for k, v := range details {
		d[k] = v
	}
	return record(ctx, s.Audit, auditapp.Entry{Actor: actor, Kind: KindStepUpDenied, Subject: userSubject(userID), Details: d})
}

func (s *StepUpService) inTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if s.Tx == nil {
		return errNoAuditLog
	}
	return s.Tx.InTx(ctx, fn)
}

// StartTelegram asks the actor's linked Telegram account to confirm scope for the session sessionHash. The
// message (in lang) goes out through the outbox; the answer arrives as a callback (HandleTelegramCallback).
func (s *StepUpService) StartTelegram(ctx context.Context, actor auth.Principal, sessionHash []byte, scope, lang, client string) (domain.StepUpChallenge, error) {
	sc, err := domain.NewStepUpScope(scope)
	if err != nil {
		return domain.StepUpChallenge{}, err
	}
	if len(sessionHash) == 0 {
		return domain.StepUpChallenge{}, domain.ErrUnauthenticated
	}
	chat, ok, err := s.telegramChat(ctx, actor.UserID)
	if err != nil {
		return domain.StepUpChallenge{}, err
	}
	if !ok {
		return domain.StepUpChallenge{}, domain.ErrStepUpMethodNotAllowed
	}
	id, err := domain.NewStepUpID(s.Rand)
	if err != nil {
		return domain.StepUpChallenge{}, err
	}
	now := s.Now()
	c := domain.NewStepUpChallenge(id, sessionHash, actor.UserID, sc, chat, now)
	err = s.inTx(ctx, func(ctx context.Context) error {
		if err := s.Repo.DeleteBefore(ctx, now.Add(-stepUpRetention)); err != nil {
			return err
		}
		if err := s.Repo.CreateChallenge(ctx, c); err != nil {
			return err
		}
		return s.Notifier.AskConfirmation(ctx, "stepup/"+id, chat, domain.NewStepUpPrompt(lang, sc, actor.Login, client),
			domain.StepUpCallbackData(id, true), domain.StepUpCallbackData(id, false))
	})
	if err != nil {
		return domain.StepUpChallenge{}, err
	}
	if s.Wake != nil {
		s.Wake()
	}
	return c, nil
}

// Challenge returns a challenge of the session sessionHash and its state; another session's challenge is
// domain.ErrNotFound.
func (s *StepUpService) Challenge(ctx context.Context, sessionHash []byte, id string) (domain.StepUpChallenge, domain.ChallengeState, error) {
	c, err := s.Repo.Challenge(ctx, id)
	if err != nil {
		return domain.StepUpChallenge{}, "", err
	}
	if len(sessionHash) == 0 || string(c.SessionHash) != string(sessionHash) {
		return domain.StepUpChallenge{}, "", domain.ErrNotFound
	}
	return c, c.State(s.Now()), nil
}

// HandleTelegramCallback applies an inline-button answer pressed by Telegram user from. It runs in the inbox
// transaction; answers that cannot apply (unknown, decided or expired challenge, other user) change nothing and
// are not errors, so the event is not retried. A press by another Telegram user is audited as denied.
func (s *StepUpService) HandleTelegramCallback(ctx context.Context, from int64, data string) error {
	id, confirm, ok := domain.ParseStepUpCallbackData(data)
	if !ok {
		return nil
	}
	return s.inTx(ctx, func(ctx context.Context) error {
		c, err := s.Repo.Challenge(ctx, id)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		u, err := s.Users.ByID(ctx, c.UserID)
		if err != nil {
			return fmt.Errorf("loading user: %w", err)
		}
		now := s.Now()
		if c.State(now) != domain.ChallengePending {
			return nil // decided or expired: a late press (by anyone) changes and records nothing
		}
		// The Telegram account must still be the one linked to the user; otherwise nobody may decide any more.
		decider := from
		if cur, err := s.Telegram.IdentityByUser(ctx, c.UserID); err != nil || cur.TelegramID != c.TelegramID {
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return fmt.Errorf("loading Telegram identity: %w", err)
			}
			decider = 0
		}
		err = c.Decide(decider, confirm, now)
		switch {
		case errors.Is(err, domain.ErrStepUpForeignUser):
			return s.recordDenied(ctx, auditapp.Anonymous(), c.UserID, domain.StepUpTelegram, c.Scope, denyForeignTelegram,
				map[string]string{"telegramId": strconv.FormatInt(from, 10), "challenge": c.ID})
		case errors.Is(err, domain.ErrStepUpChallengeClosed):
			return nil
		case err != nil:
			return err
		}
		if err := s.Repo.SaveDecision(ctx, c); errors.Is(err, domain.ErrStepUpChallengeClosed) {
			return nil
		} else if err != nil {
			return err
		}
		actor := auditapp.User(u.ID, string(u.Login))
		details := map[string]string{"challenge": c.ID}
		if !confirm {
			return s.recordDenied(ctx, actor, c.UserID, domain.StepUpTelegram, c.Scope, denyTelegramDenied, details)
		}
		_, err = s.grant(ctx, actor, c.SessionHash, c.UserID, c.Scope, domain.StepUpTelegram, details)
		return err
	})
}

// Consume uses the session's grant for scope; domain.ErrStepUpRequired when there is none (KIN-440 policy):
//   - dangerous scope: a grant for exactly that scope, used up atomically (single use, concurrent requests race for it);
//   - sensitive scope: any unexpired sensitive grant of the session, left reusable until it expires (5 min).
func (s *StepUpService) Consume(ctx context.Context, sessionHash []byte, scope string) error {
	sc, err := domain.NewStepUpScope(scope)
	if err != nil {
		return err
	}
	if len(sessionHash) == 0 {
		return domain.ErrStepUpRequired
	}
	now := s.Now()
	if sc.Tier() == domain.TierSensitive {
		grants, err := s.Repo.SessionGrants(ctx, sessionHash, now)
		if err != nil {
			return err
		}
		if len(domain.GrantsCovering(grants, sessionHash, sc, now)) == 0 {
			return domain.ErrStepUpRequired
		}
		return nil
	}
	ok, err := s.Repo.ConsumeGrant(ctx, sessionHash, sc, now)
	if err != nil {
		return err
	}
	if !ok {
		return domain.ErrStepUpRequired
	}
	return nil
}

// Pending reports whether a Telegram challenge waits for an answer (the update poller listens only then).
func (s *StepUpService) Pending(ctx context.Context) (bool, error) {
	return s.Repo.HasPendingChallenges(ctx, s.Now())
}

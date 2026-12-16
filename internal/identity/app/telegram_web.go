package app

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// WebLoginMarks keeps signed Telegram Login results single-use.
type WebLoginMarks interface {
	// UseWebLogin marks a result (by digest) as used until expiresAt, purging marks expired by now; a second use is
	// domain.ErrWebLoginReplayed.
	UseWebLogin(ctx context.Context, digest []byte, expiresAt, now time.Time) error
}

// Telegram sign-in failure reasons recorded with auth.login_failed (method=telegram_web).
const failTelegramReplayed = "telegram_auth_replayed"

const methodTelegramWeb = "telegram_web"

// webOrigin is the HTTPS public origin Telegram Login returns to, or "" when there is none.
func (s *TelegramService) webOrigin() string {
	o := strings.TrimRight(s.PublicOrigin, "/")
	if !strings.HasPrefix(o, "https://") || len(o) == len("https://") {
		return ""
	}
	return o
}

// WebLoginURL is the oauth.telegram.org address of the website's "Sign in with Telegram" button, or "" when Telegram
// Login on the website is unavailable (no bot token or no HTTPS public origin).
func (s *TelegramService) WebLoginURL(ctx context.Context) (string, error) {
	origin := s.webOrigin()
	if origin == "" {
		return "", nil
	}
	token, err := s.botToken(ctx)
	if errors.Is(err, domain.ErrTelegramNotConfigured) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	id, ok := domain.BotIDFromToken(token)
	if !ok {
		return "", nil
	}
	return domain.WebLoginURL(id, origin), nil
}

// validateWeb checks a raw tgAuthResult against the configured bot; markUsed then makes it single-use.
func (s *TelegramService) validateWeb(ctx context.Context, raw string) (domain.WebLogin, error) {
	if s.webOrigin() == "" {
		return domain.WebLogin{}, domain.ErrWebLoginDisabled
	}
	token, err := s.botToken(ctx)
	if errors.Is(err, domain.ErrTelegramNotConfigured) {
		return domain.WebLogin{}, domain.ErrWebLoginDisabled
	}
	if err != nil {
		return domain.WebLogin{}, err
	}
	return domain.ValidateWebLogin(raw, token, s.Now())
}

// markUsed records l as used (domain.ErrWebLoginReplayed if it already was). Called inside the transaction that
// acts on the result, so an unexpected failure leaves it usable for a retry; a refusal burns it in its own.
func (s *TelegramService) markUsed(ctx context.Context, l domain.WebLogin) error {
	return s.WebLogins.UseWebLogin(ctx, l.Digest, l.ExpiresAt(), s.Now())
}

// refuseWeb burns a refused result and returns refusal, or ErrWebLoginReplayed if it was already used.
func (s *TelegramService) refuseWeb(ctx context.Context, l domain.WebLogin, refusal error) error {
	if err := s.Tx.InTx(ctx, func(ctx context.Context) error { return s.markUsed(ctx, l) }); err != nil {
		return err
	}
	return refusal
}

// WebLogin signs in, on the website, the account linked to the Telegram user of a signed Telegram Login result and
// opens a session via telegram_web. Accounts are never created or linked here: an unknown Telegram user is
// domain.ErrTelegramNotLinked, a disabled account domain.ErrInvalidCredentials, a reused result
// domain.ErrWebLoginReplayed. The account needs no password.
func (s *TelegramService) WebLogin(ctx context.Context, raw, client string) (string, domain.User, error) {
	l, err := s.validateWeb(ctx, raw)
	if err != nil {
		return "", domain.User{}, err
	}
	replayed := func(err error) error {
		if errors.Is(err, domain.ErrWebLoginReplayed) {
			s.webLoginFailed(ctx, domain.User{}, failTelegramReplayed, client, l.User.ID)
		}
		return err
	}
	id, err := s.Repo.IdentityByTelegramID(ctx, l.User.ID)
	if errors.Is(err, domain.ErrNotFound) {
		if err := s.refuseWeb(ctx, l, domain.ErrTelegramNotLinked); !errors.Is(err, domain.ErrTelegramNotLinked) {
			return "", domain.User{}, replayed(err)
		}
		s.webLoginFailed(ctx, domain.User{}, failTelegramNotLinked, client, l.User.ID)
		return "", domain.User{}, domain.ErrTelegramNotLinked
	}
	if err != nil {
		return "", domain.User{}, fmt.Errorf("looking up Telegram identity: %w", err)
	}
	u, err := s.Users.ByID(ctx, id.UserID)
	if err != nil {
		return "", domain.User{}, fmt.Errorf("loading user: %w", err)
	}
	if u.Disabled {
		if err := s.refuseWeb(ctx, l, domain.ErrInvalidCredentials); !errors.Is(err, domain.ErrInvalidCredentials) {
			return "", domain.User{}, replayed(err)
		}
		s.webLoginFailed(ctx, u, failDisabled, client, l.User.ID)
		return "", domain.User{}, domain.ErrInvalidCredentials
	}
	plain, sess, err := domain.NewSession(s.Rand, u.ID, s.Now())
	if err != nil {
		return "", domain.User{}, err
	}
	sess.Client = sessionClient(ctx) // KIN-176: shown in the sessions list
	sess.Via = domain.ViaTelegramWeb
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.markUsed(ctx, l); err != nil {
			return err
		}
		if err := s.stillLinked(ctx, l.User.ID, u.ID); err != nil {
			return err
		}
		if err := s.Sessions.Create(ctx, sess); err != nil {
			return fmt.Errorf("creating session: %w", err)
		}
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.User(u.ID, string(u.Login)), Kind: KindLoginSucceeded,
			Subject: userSubject(u.ID), Details: map[string]string{"ip": client, "method": methodTelegramWeb,
				"telegramId": strconv.FormatInt(l.User.ID, 10)}})
	})
	if err != nil {
		return "", domain.User{}, replayed(err)
	}
	return plain, u, nil
}

func (s *TelegramService) webLoginFailed(ctx context.Context, u domain.User, reason, client string, tgID int64) {
	e := auditapp.Entry{Actor: auditapp.Anonymous(), Kind: KindLoginFailed, Details: map[string]string{"ip": client,
		"reason": reason, "method": methodTelegramWeb, "telegramId": strconv.FormatInt(tgID, 10)}}
	if u.ID != "" {
		e.Subject, e.Details["login"] = userSubject(u.ID), string(u.Login)
	}
	if err := record(ctx, s.Audit, e); err != nil {
		s.logger().Error("recording failed Telegram sign-in", "err", err)
	}
}

// RevokeSession ends the session with the plaintext token (a browser's previous session on a new sign-in).
func (s *TelegramService) RevokeSession(ctx context.Context, plain string) error {
	return s.Sessions.Delete(ctx, domain.HashSessionToken(plain))
}

// ScopeTelegramLink is the step-up scope that confirms linking Telegram on the website without a password (KIN-173).
const ScopeTelegramLink = "telegram:link"

// LinkWeb links the Telegram user of a signed Telegram Login result to the signed-in actor: the website alternative
// to the Mini App code flow, with the same uniqueness rules (domain.ErrTelegramTaken / ErrUserHasTelegram) and audit
// event. It is confirmed with the actor's password or, for an account without one (password empty), with the
// session's fresh step-up grant for ScopeTelegramLink (KIN-173: passwordless accounts confirm with a passkey). A password on a passwordless
// account is domain.ErrConfirmPasswordUnavailable, a wrong one domain.ErrConfirmPasswordWrong, a missing grant
// domain.ErrStepUpRequired. The result is checked only after the password; the result and the grant are used up only
// by a successful link.
func (s *TelegramService) LinkWeb(ctx context.Context, actor auth.Principal, sessionHash []byte, raw, password string) (domain.TelegramIdentity, error) {
	u, err := s.Users.ByID(ctx, actor.UserID)
	if err != nil {
		return domain.TelegramIdentity{}, fmt.Errorf("loading user: %w", err)
	}
	confirmedBy := "password"
	switch {
	case u.PasswordHash == "" && password == "" && s.StepUp != nil:
		// Only a passwordless account: with a password, a grant never replaces it. The grant is consumed inside
		// the link transaction below.
		confirmedBy = "step_up"
	case u.PasswordHash == "" || s.Passwords == nil:
		return domain.TelegramIdentity{}, domain.ErrConfirmPasswordUnavailable
	default:
		ok, err := s.Passwords.Verify(ctx, u.PasswordHash, password)
		if err != nil {
			return domain.TelegramIdentity{}, fmt.Errorf("verifying password: %w", err)
		}
		if !ok {
			return domain.TelegramIdentity{}, domain.ErrConfirmPasswordWrong
		}
	}
	l, err := s.validateWeb(ctx, raw)
	if err != nil {
		return domain.TelegramIdentity{}, err
	}
	id := domain.TelegramIdentity{UserID: actor.UserID, TelegramID: l.User.ID, Username: l.User.Username, LinkedAt: s.Now()}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		if confirmedBy == "step_up" {
			if err := s.StepUp.Consume(ctx, sessionHash, ScopeTelegramLink); err != nil {
				return err
			}
		}
		if err := s.markUsed(ctx, l); err != nil {
			return err
		}
		if _, err := s.Repo.IdentityByTelegramID(ctx, id.TelegramID); err == nil {
			return domain.ErrTelegramTaken
		} else if !errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("looking up Telegram identity: %w", err)
		}
		if _, err := s.Repo.IdentityByUser(ctx, actor.UserID); err == nil {
			return domain.ErrUserHasTelegram
		} else if !errors.Is(err, domain.ErrNotFound) {
			return fmt.Errorf("loading Telegram identity: %w", err)
		}
		if err := s.Repo.CreateIdentity(ctx, id); err != nil {
			return err
		}
		if err := s.Repo.CancelOpenLinkRequests(ctx, actor.UserID, id.LinkedAt); err != nil {
			return err
		}
		if err := s.revokeGrants(ctx, actor.UserID); err != nil {
			return err
		}
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindTelegramLinked,
			Subject: userSubject(actor.UserID), Details: map[string]string{
				"telegramId": strconv.FormatInt(id.TelegramID, 10), "telegramUsername": id.Username, "via": methodTelegramWeb,
				"confirmedBy": confirmedBy}})
	})
	if err != nil {
		return domain.TelegramIdentity{}, err
	}
	s.logger().Info("Telegram linked", "user", actor.UserID, "via", methodTelegramWeb)
	return id, nil
}

package app

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// TopicPasskeyCloneSuspected is the Alert Center topic of a suspected cloned passkey (KIN-150).
const TopicPasskeyCloneSuspected = "alerts.passkey_clone_suspected"

// PasskeyCloneSuspectedEvent is the payload of TopicPasskeyCloneSuspected: the Alert Center raises a critical alert
// for the Owners.
type PasskeyCloneSuspectedEvent struct {
	UserID    string `json:"userId"`
	Login     string `json:"login"`
	PasskeyID string `json:"passkeyId"`
	Name      string `json:"name"`
	At        string `json:"at"`
}

// Passkey sign-in failure reasons recorded with auth.login_failed (method=passkey). The client always gets
// domain.ErrPasskeyInvalid.
const (
	methodPasskey             = "passkey"
	failPasskeyChallenge      = "challenge_invalid"
	failPasskeyUnknown        = "unknown_credential"
	failPasskeyAssertion      = "invalid_assertion"
	failPasskeyCloneSuspected = "suspected_clone"
)

// SignIn is what BeginLogin hands the browser: the opaque challenge id and request options.
type SignIn struct {
	ChallengeID string
	Options     json.RawMessage
}

// BeginLogin issues a sign-in challenge bound to no user or session (purpose login, domain.LoginChallengeTTL,
// single use) and the options for a discoverable sign-in.
func (s *PasskeyService) BeginLogin(ctx context.Context, rp domain.RelyingParty) (SignIn, error) {
	now := s.Now()
	if err := s.Repo.DeleteExpiredChallenges(ctx, now); err != nil { // housekeeping must not block sign-in
		s.logger().Warn("purging passkey challenges", "err", err)
	}
	id, ch, err := domain.NewChallenge(s.Rand, domain.PurposeLogin, "", nil, "", now)
	if err != nil {
		return SignIn{}, err
	}
	opts, err := s.Ceremony.RequestOptions(rp, ch.Value, nil)
	if err != nil {
		return SignIn{}, fmt.Errorf("request options: %w", err)
	}
	if err := s.Repo.CreateChallenge(ctx, ch); err != nil {
		return SignIn{}, err
	}
	return SignIn{ChallengeID: id, Options: opts}, nil
}

// FinishLogin consumes the sign-in challenge, verifies the assertion with the passkey its credential id and user
// handle name, applies the signature-counter rule (domain.CheckSignCount, shared with KIN-152 step-up) and opens a
// session via passkey. Every refusal — bad or used
// challenge, unknown credential, foreign user handle, failed verification, disabled account, suspected clone — is
// domain.ErrPasskeyInvalid, so the answer never tells which accounts or credentials exist; the reason goes to the
// audit log only. A counter that does not advance marks the passkey as a suspected clone, audits it and alerts the
// Owners. Passwordless accounts sign in like any other; must_change_password stays on the account.
func (s *PasskeyService) FinishLogin(ctx context.Context, rp domain.RelyingParty, challengeID string, response []byte,
	client string) (string, domain.User, error) {
	now := s.Now()
	ch, err := s.Repo.ConsumeChallenge(ctx, domain.HashChallengeID(challengeID), "", nil, domain.PurposeLogin, now)
	if errors.Is(err, domain.ErrChallengeInvalid) {
		return "", domain.User{}, s.loginFailed(ctx, domain.User{}, domain.Passkey{}, failPasskeyChallenge, client)
	}
	if err != nil {
		return "", domain.User{}, err
	}
	var u domain.User
	var p domain.Passkey
	unknown := false
	find := func(credentialID, userHandle []byte) (PasskeyUser, domain.Passkey, error) {
		found, err := s.Repo.ByCredentialID(ctx, credentialID)
		if err != nil {
			unknown = errors.Is(err, domain.ErrNotFound)
			return PasskeyUser{}, domain.Passkey{}, err
		}
		handle, err := s.Repo.UserHandle(ctx, found.UserID)
		if err != nil {
			unknown = errors.Is(err, domain.ErrNotFound)
			return PasskeyUser{}, domain.Passkey{}, err
		}
		if subtle.ConstantTimeCompare(handle, userHandle) != 1 { // the credential belongs to another account
			unknown = true
			return PasskeyUser{}, domain.Passkey{}, domain.ErrNotFound
		}
		if u, err = s.Users.ByID(ctx, found.UserID); err != nil {
			unknown = errors.Is(err, domain.ErrNotFound)
			return PasskeyUser{}, domain.Passkey{}, err
		}
		p = found
		return PasskeyUser{Handle: handle, Name: string(u.Login)}, found, nil
	}
	a, err := s.Ceremony.VerifyDiscoverable(rp, ch.Value, response, find)
	if errors.Is(err, domain.ErrPasskeyInvalid) {
		if unknown {
			return "", domain.User{}, s.loginFailed(ctx, domain.User{}, domain.Passkey{}, failPasskeyUnknown, client)
		}
		return "", domain.User{}, s.loginFailed(ctx, u, p, failPasskeyAssertion, client)
	}
	if err != nil {
		return "", domain.User{}, err
	}
	if u.Disabled {
		return "", domain.User{}, s.loginFailed(ctx, u, p, failDisabled, client)
	}
	if !p.SuspectedCloneAt.IsZero() {
		return "", domain.User{}, s.loginFailed(ctx, u, p, failPasskeyCloneSuspected, client)
	}
	if err := domain.CheckSignCount(p.SignCount, a.SignCount); err != nil {
		return "", domain.User{}, s.cloneSuspected(ctx, u, p, a.SignCount, client)
	}
	plain, sess, err := domain.NewSession(s.Rand, u.ID, now)
	if err != nil {
		return "", domain.User{}, err
	}
	sess.Client = sessionClient(ctx) // KIN-176: shown in the sessions list
	sess.Via = domain.ViaPasskey
	err = s.inTx(ctx, func(ctx context.Context) error {
		if err := s.Repo.RecordUse(ctx, u.ID, p.ID, a.SignCount, a.BackupState, now); err != nil {
			return err
		}
		if err := s.Sessions.Create(ctx, sess); err != nil {
			return fmt.Errorf("creating session: %w", err)
		}
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.User(u.ID, string(u.Login)), Kind: KindLoginSucceeded,
			Subject: userSubject(u.ID), Details: map[string]string{"ip": client, "method": methodPasskey,
				"passkeyId": p.ID, "name": string(p.Name)}})
	})
	if errors.Is(err, domain.ErrPasskeyCloned) { // a concurrent sign-in advanced the counter past this one
		return "", domain.User{}, s.cloneSuspected(ctx, u, p, a.SignCount, client)
	}
	if err != nil {
		return "", domain.User{}, err
	}
	return plain, u, nil
}

// cloneSuspected marks the passkey, audits auth.passkey_clone_suspected and queues the Owners' alert in one
// transaction (once per passkey), then records the failed sign-in.
func (s *PasskeyService) cloneSuspected(ctx context.Context, u domain.User, p domain.Passkey, received uint32,
	client string) error {
	now := s.Now()
	err := s.inTx(ctx, func(ctx context.Context) error {
		marked, err := s.Repo.MarkSuspectedClone(ctx, p.ID, now)
		if err != nil || !marked {
			return err
		}
		if cur, err := s.Repo.ByCredentialID(ctx, p.CredentialID); err == nil { // the counter a concurrent sign-in stored
			p.SignCount = cur.SignCount
		}
		if s.Outbox != nil {
			b, err := json.Marshal(PasskeyCloneSuspectedEvent{UserID: u.ID, Login: string(u.Login), PasskeyID: p.ID,
				Name: redact.Outbound(string(p.Name)), At: now.UTC().Format(time.RFC3339Nano)})
			if err != nil {
				return err
			}
			if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterAlerts, Topic: TopicPasskeyCloneSuspected,
				Key: "passkey-clone/" + p.ID, Payload: b}); err != nil {
				return fmt.Errorf("queueing the suspected-clone alert: %w", err)
			}
		}
		return record(ctx, s.Audit, passkeyEntry(u, KindPasskeyCloneSuspected, p, map[string]string{"ip": client,
			"storedSignCount": fmt.Sprint(p.SignCount), "receivedSignCount": fmt.Sprint(received)}))
	})
	if err != nil {
		return err
	}
	return s.loginFailed(ctx, u, p, failPasskeyCloneSuspected, client)
}

// loginFailed records a failed passkey sign-in (best-effort, like password sign-in) and returns
// domain.ErrPasskeyInvalid. u and p are zero when the credential is unknown.
func (s *PasskeyService) loginFailed(ctx context.Context, u domain.User, p domain.Passkey, reason, client string) error {
	e := auditapp.Entry{Actor: auditapp.Anonymous(), Kind: KindLoginFailed,
		Details: map[string]string{"ip": client, "reason": reason, "method": methodPasskey}}
	if u.ID != "" {
		e.Subject, e.Details["login"] = userSubject(u.ID), string(u.Login)
	}
	if p.ID != "" {
		e.Details["passkeyId"], e.Details["name"] = p.ID, string(p.Name)
	}
	if err := record(ctx, s.Audit, e); err != nil {
		s.logger().Error("recording failed passkey sign-in", "err", err)
	}
	return domain.ErrPasskeyInvalid
}

// RevokeSession ends the session with the plaintext token (a browser's previous session on a new sign-in).
func (s *PasskeyService) RevokeSession(ctx context.Context, plain string) error {
	return s.Sessions.Delete(ctx, domain.HashSessionToken(plain))
}

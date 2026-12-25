package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

// KindSessionRevoked: the user ended one of their other sessions from the Security page (KIN-176).
const KindSessionRevoked = "auth.session_revoked"

// ScopeSessionsRevoke is the step-up scope a Telegram Mini App session needs to end other sessions (KIN-176, the
// KIN-177 rule: a borrowed or forgotten phone must not lock its owner out of the website).
const ScopeSessionsRevoke = "sessions:revoke"

type sessionClientKey struct{}

// WithSessionClient carries the requesting browser (User-Agent, network hint) to the sign-in use cases, which store
// it with the new session (KIN-176). The HTTP layer sets it for every API request.
func WithSessionClient(ctx context.Context, c domain.SessionClient) context.Context {
	return context.WithValue(ctx, sessionClientKey{}, c)
}

func sessionClient(ctx context.Context) domain.SessionClient {
	c, _ := ctx.Value(sessionClientKey{}).(domain.SessionClient)
	return c
}

// SessionStore is what the sessions list needs from session storage.
type SessionStore interface {
	ByTokenHash(ctx context.Context, hash []byte) (domain.Session, error)
	// ByID finds one of userID's sessions by its public id; another user's is domain.ErrNotFound.
	ByID(ctx context.Context, userID, id string) (domain.Session, error)
	ListByUser(ctx context.Context, userID string) ([]domain.Session, error)
	// Delete removes a session; the step-up grants bound to it go with it (ON DELETE CASCADE, KIN-137).
	Delete(ctx context.Context, hash []byte) error
}

// SessionsService lists the signed-in user's sessions and ends the ones they do not recognise (KIN-176). The
// session that asks is never ended here (that is logout), and session tokens or their hashes never leave it.
type SessionsService struct {
	Sessions SessionStore
	Users    UserRepository
	StepUp   StepUpConsumer // nil: a Mini App session cannot end other sessions (fail closed)
	Tx       TxRunner
	Audit    AuditLog
	Now      func() time.Time
	// MCPTokens are revoked with "end the other sessions": the person is taking the account back (nil: none).
	MCPTokens CredentialRevoker
}

// SessionInfo is one live session of the user; Current marks the one that asked.
type SessionInfo struct {
	domain.Session
	Current bool
}

// List returns the user's live sessions, most recently active first.
func (s *SessionsService) List(ctx context.Context, userID string, current []byte) ([]SessionInfo, error) {
	all, err := s.Sessions.ListByUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	now := s.Now()
	out := make([]SessionInfo, 0, len(all))
	for _, sess := range all {
		if sess.Valid(now) {
			out = append(out, SessionInfo{Session: sess, Current: string(sess.TokenHash) == string(current)})
		}
	}
	return out, nil
}

// Revoke ends the user's session id. The current session is domain.ErrCurrentSession, an unknown or another user's
// session domain.ErrNotFound; from a Mini App session it also uses up a step-up grant for ScopeSessionsRevoke
// (domain.ErrStepUpRequired without one).
func (s *SessionsService) Revoke(ctx context.Context, userID string, current []byte, id string) error {
	return s.inTx(ctx, func(ctx context.Context) error {
		target, err := s.Sessions.ByID(ctx, userID, id)
		if err != nil {
			return err
		}
		if string(target.TokenHash) == string(current) {
			return domain.ErrCurrentSession
		}
		if !target.Valid(s.Now()) {
			return domain.ErrNotFound
		}
		if err := miniAppStepUp(ctx, s.Sessions, s.StepUp, userID, current, ScopeSessionsRevoke); err != nil {
			return err
		}
		return s.revoke(ctx, target)
	})
}

// RevokeOthers ends every live session of the user except the current one and returns how many ended. From a Mini
// App session it needs a step-up grant for ScopeSessionsRevoke, unless there is nothing to end.
func (s *SessionsService) RevokeOthers(ctx context.Context, userID string, current []byte) (int, error) {
	n := 0
	err := s.inTx(ctx, func(ctx context.Context) error {
		list, err := s.List(ctx, userID, current)
		if err != nil {
			return err
		}
		var others []domain.Session
		for _, si := range list {
			if !si.Current {
				others = append(others, si.Session)
			}
		}
		if len(others) > 0 {
			if err := miniAppStepUp(ctx, s.Sessions, s.StepUp, userID, current, ScopeSessionsRevoke); err != nil {
				return err
			}
		}
		if err := revokeCredentials(ctx, s.MCPTokens, userID); err != nil {
			return err
		}
		for _, o := range others {
			if err := s.revoke(ctx, o); err != nil {
				return err
			}
		}
		n = len(others)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

func (s *SessionsService) revoke(ctx context.Context, target domain.Session) error {
	u, err := s.Users.ByID(ctx, target.UserID)
	if err != nil {
		return fmt.Errorf("loading user: %w", err)
	}
	if err := s.Sessions.Delete(ctx, target.TokenHash); err != nil {
		return err
	}
	// "sessionRef", not "sessionId": the audit redactor treats a session id field as a credential.
	d := map[string]string{"sessionRef": target.ID, "via": string(target.Via)}
	if b := target.Client.Browser(); b != "" {
		d["browser"] = b
	}
	if o := target.Client.OS(); o != "" {
		d["os"] = o
	}
	if h := target.Client.AddressHint; h != "" {
		d["network"] = h
	}
	return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.User(u.ID, string(u.Login)), Kind: KindSessionRevoked,
		Subject: userSubject(u.ID), Details: d})
}

func (s *SessionsService) inTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if s.Tx == nil {
		return errNoAuditLog
	}
	return s.Tx.InTx(ctx, fn)
}

// sessionByHash is the part of session storage miniAppStepUp needs.
type sessionByHash interface {
	ByTokenHash(ctx context.Context, hash []byte) (domain.Session, error)
}

// miniAppStepUp consumes the session's step-up grant for scope if the session is a Telegram Mini App session
// (KIN-177; fail closed: an unknown session or no step-up service counts as one without a grant).
func miniAppStepUp(ctx context.Context, sessions sessionByHash, stepUp StepUpConsumer, userID string, sessionHash []byte,
	scope string) error {
	sess, err := sessions.ByTokenHash(ctx, sessionHash)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return domain.ErrStepUpRequired
	case err != nil:
		return fmt.Errorf("loading session: %w", err)
	case sess.UserID != userID:
		return domain.ErrStepUpRequired
	case !sess.MiniApp():
		return nil
	case stepUp == nil:
		return domain.ErrStepUpRequired
	}
	switch err := stepUp.Consume(ctx, sessionHash, scope); {
	case errors.Is(err, domain.ErrStepUpRequired), errors.Is(err, domain.ErrStepUpScope):
		return domain.ErrStepUpRequired
	case err != nil:
		return fmt.Errorf("consuming step-up grant: %w", err)
	}
	return nil
}

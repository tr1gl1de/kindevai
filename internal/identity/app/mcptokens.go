package app

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// Audit kinds of MCP tokens (KIN-644).
const (
	KindMCPTokenCreated = "mcp.token_created" //nolint:gosec // G101: an audit kind
	KindMCPTokenRevoked = "mcp.token_revoked" //nolint:gosec // G101: an audit kind
)

// ErrMCPTokenInvalid covers every reason a presented token is refused: callers must not learn which.
var ErrMCPTokenInvalid = errors.New("identity: invalid MCP token")

// ErrMCPTokenLimit: the user has MaxMCPTokens already.
var ErrMCPTokenLimit = errors.New("identity: too many MCP tokens")

// mcpTouchEvery bounds the writes a busy client causes: last use is recorded at most this often.
const mcpTouchEvery = time.Minute

// MCPTokenRepository stores MCP tokens.
type MCPTokenRepository interface {
	Create(ctx context.Context, t domain.MCPToken) error
	ByHash(ctx context.Context, hash []byte) (domain.MCPToken, error) // domain.ErrNotFound
	ByUser(ctx context.Context, userID string) ([]domain.MCPToken, error)
	Touch(ctx context.Context, id string, at time.Time) error
	Delete(ctx context.Context, userID, id string) error // domain.ErrNotFound
	DeleteByUser(ctx context.Context, userID string) error
}

// MCPProjects lists the projects a user can see now.
type MCPProjects interface {
	Visible(ctx context.Context, p auth.Principal) ([]ProjectRef, error)
}

// MCPTokenService creates, lists, revokes and checks MCP tokens. Every user manages only their own.
type MCPTokenService struct {
	Tokens   MCPTokenRepository
	Users    UserRepository
	Projects MCPProjects
	Tx       TxRunner
	Audit    AuditLog
	Now      func() time.Time
	Rand     io.Reader
}

// MCPTokenInfo is a token with the names of its selected projects the owner can still see.
type MCPTokenInfo struct {
	Token    domain.MCPToken
	Projects []ProjectRef
}

// Create makes a token of p and returns its value, which is not kept.
func (s *MCPTokenService) Create(ctx context.Context, p auth.Principal, spec domain.MCPTokenSpec) (string, MCPTokenInfo, error) {
	value, t, err := domain.NewMCPToken(s.Rand, spec, p.UserID, s.Now())
	if err != nil {
		return "", MCPTokenInfo{}, err
	}
	visible, err := s.Projects.Visible(ctx, p)
	if err != nil {
		return "", MCPTokenInfo{}, fmt.Errorf("listing projects: %w", err)
	}
	info := MCPTokenInfo{Token: t, Projects: selected(t, visible)}
	if !t.AllProjects && len(info.Projects) != len(t.ProjectIDs) {
		return "", MCPTokenInfo{}, &domain.ValidationError{Field: "projectIds", Code: "unknown_project"}
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		had, err := s.Tokens.ByUser(ctx, p.UserID)
		if err != nil {
			return err
		}
		if len(had) >= domain.MaxMCPTokens {
			return ErrMCPTokenLimit
		}
		if err := s.Tokens.Create(ctx, t); err != nil {
			return err
		}
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindMCPTokenCreated,
			Subject: mcpTokenSubject(t.ID), Details: map[string]string{"name": t.Name, "mode": string(t.Mode)}})
	})
	if err != nil {
		return "", MCPTokenInfo{}, err
	}
	return value, info, nil
}

// List returns p's tokens, newest first.
func (s *MCPTokenService) List(ctx context.Context, p auth.Principal) ([]MCPTokenInfo, error) {
	ts, err := s.Tokens.ByUser(ctx, p.UserID)
	if err != nil {
		return nil, err
	}
	visible, err := s.Projects.Visible(ctx, p)
	if err != nil {
		return nil, fmt.Errorf("listing projects: %w", err)
	}
	out := make([]MCPTokenInfo, 0, len(ts))
	for _, t := range ts {
		out = append(out, MCPTokenInfo{Token: t, Projects: selected(t, visible)})
	}
	return out, nil
}

// Revoke deletes p's token at once (domain.ErrNotFound for another user's).
func (s *MCPTokenService) Revoke(ctx context.Context, p auth.Principal, id string) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		ts, err := s.Tokens.ByUser(ctx, p.UserID)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(ts, func(t domain.MCPToken) bool { return t.ID == id })
		if i < 0 {
			return domain.ErrNotFound
		}
		if err := s.Tokens.Delete(ctx, p.UserID, id); err != nil {
			return err
		}
		return record(ctx, s.Audit, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindMCPTokenRevoked,
			Subject: mcpTokenSubject(id), Details: map[string]string{"name": ts[i].Name}})
	})
}

// Authenticate resolves a presented value to the token and its owner as they are now. Any refusal is
// ErrMCPTokenInvalid; other errors are infrastructure.
func (s *MCPTokenService) Authenticate(ctx context.Context, value string) (domain.MCPToken, auth.Principal, error) {
	refuse := func() (domain.MCPToken, auth.Principal, error) {
		return domain.MCPToken{}, auth.Principal{}, ErrMCPTokenInvalid
	}
	if !domain.LooksLikeMCPToken(value) {
		return refuse()
	}
	hash := domain.HashMCPToken(value)
	t, err := s.Tokens.ByHash(ctx, hash)
	if errors.Is(err, domain.ErrNotFound) {
		return refuse()
	}
	if err != nil {
		return domain.MCPToken{}, auth.Principal{}, err
	}
	now := s.Now()
	if subtle.ConstantTimeCompare(hash, t.Hash) != 1 || t.Expired(now) {
		return refuse()
	}
	u, err := s.Users.ByID(ctx, t.UserID)
	if errors.Is(err, domain.ErrNotFound) {
		return refuse()
	}
	if err != nil {
		return domain.MCPToken{}, auth.Principal{}, err
	}
	if u.Disabled || u.MustChangePassword {
		return refuse()
	}
	if t.LastUsedAt == nil || now.Sub(*t.LastUsedAt) >= mcpTouchEvery {
		if err := s.Tokens.Touch(ctx, t.ID, now); err != nil {
			return domain.MCPToken{}, auth.Principal{}, err
		}
	}
	return t, auth.Principal{UserID: u.ID, Login: string(u.Login), Owner: u.Role == domain.RoleOwner, HasPassword: u.HasPassword()}, nil
}

func selected(t domain.MCPToken, visible []ProjectRef) []ProjectRef {
	out := []ProjectRef{}
	for _, v := range visible {
		if slices.Contains(t.ProjectIDs, v.ID) {
			out = append(out, v)
		}
	}
	return out
}

// Not "mcp_token:…": the audit log masks the value of a key named after a token.
func mcpTokenSubject(id string) string { return "mcp:" + id }

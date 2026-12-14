package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	audithttp "github.com/tr1gl1de/kindevai/internal/audit/adapters/httpapi"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	auditdomain "github.com/tr1gl1de/kindevai/internal/audit/domain"
	identityhttp "github.com/tr1gl1de/kindevai/internal/identity/adapters/httpapi"
	identityapp "github.com/tr1gl1de/kindevai/internal/identity/app"
	identitydomain "github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	runnershttp "github.com/tr1gl1de/kindevai/internal/runners/adapters/httpapi"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runnersdomain "github.com/tr1gl1de/kindevai/internal/runners/domain"
	"github.com/tr1gl1de/kindevai/internal/server"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflowdomain "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// newSecurityReview wires the Owner's post-recovery security review (KIN-199): the audit context lists what was
// created and revokes each object through its own context's use case, which checks rights and audits as usual.
func newSecurityReview(audit *auditModule, id *identityModule, modules []server.Module, wf *workflowapp.Service,
	stepUp audithttp.StepUpFunc, logger *slog.Logger) server.Module {
	targets := map[auditdomain.ReviewType]auditapp.ReviewTarget{}
	if id.Accounts != nil {
		targets[auditdomain.ReviewAccount] = reviewAccounts{id.Accounts.Service}
	}
	for _, m := range modules {
		switch h := m.(type) {
		case *identityhttp.InvitationsHandler:
			targets[auditdomain.ReviewInvitation] = reviewInvitations{h.Service}
		case *runnershttp.Handler:
			targets[auditdomain.ReviewEnrollmentToken] = reviewTokens{h.Service}
			targets[auditdomain.ReviewRunner] = reviewRunners{h.Service}
		}
	}
	if wf != nil {
		targets[auditdomain.ReviewShareLink] = reviewShares{wf}
	}
	return &audithttp.ReviewHandler{Handler: &audithttp.Handler{Service: audit.Service, Logger: logger}, StepUp: stepUp, Service: &auditapp.ReviewService{
		Audit: audit.Service, Targets: targets, Now: time.Now, Logger: logger}}
}

// reviewState maps "found" and "not found" to a review state.
func reviewState(active bool, err error, notFound ...error) (auditdomain.ReviewState, error) {
	for _, nf := range notFound {
		if errors.Is(err, nf) {
			return auditdomain.ReviewInactive, nil
		}
	}
	if err != nil {
		return "", err
	}
	if active {
		return auditdomain.ReviewActive, nil
	}
	return auditdomain.ReviewInactive, nil
}

// reviewAccounts: an account is revoked by disabling it (which ends its sessions); an Owner cannot be.
type reviewAccounts struct{ s *identityapp.AccountsService }

func (r reviewAccounts) ReviewState(ctx context.Context, p auth.Principal, id string) (auditdomain.ReviewState, error) {
	u, err := r.s.User(ctx, p, id)
	if err == nil && u.Role == identitydomain.RoleOwner {
		return auditdomain.ReviewProtected, nil
	}
	return reviewState(!u.Disabled, err, identitydomain.ErrNotFound)
}

func (r reviewAccounts) Revoke(ctx context.Context, p auth.Principal, id string) error {
	return r.s.SetDisabled(ctx, p, id, true)
}

type reviewInvitations struct {
	s *identityapp.InvitationsService
}

func (r reviewInvitations) ReviewState(ctx context.Context, p auth.Principal, id string) (auditdomain.ReviewState, error) {
	v, err := r.s.Get(ctx, p, id)
	return reviewState(v.State == identitydomain.InvitationPending, err, identitydomain.ErrNotFound)
}

func (r reviewInvitations) Revoke(ctx context.Context, p auth.Principal, id string) error {
	return r.s.Revoke(ctx, p, id)
}

type reviewTokens struct{ s *runnersapp.Service }

func (r reviewTokens) ReviewState(ctx context.Context, p auth.Principal, id string) (auditdomain.ReviewState, error) {
	v, err := r.s.Token(ctx, p, id)
	return reviewState(v.State == runnersdomain.TokenPending, err, runnersdomain.ErrNotFound)
}

func (r reviewTokens) Revoke(ctx context.Context, p auth.Principal, id string) error {
	return r.s.RevokeToken(ctx, p, id)
}

// reviewRunners: an enrolled runner is revoked (its key is rejected for good); a disabled one still counts as
// active, since it could be re-enabled.
type reviewRunners struct{ s *runnersapp.Service }

func (r reviewRunners) ReviewState(ctx context.Context, p auth.Principal, id string) (auditdomain.ReviewState, error) {
	v, err := r.s.Get(ctx, p, id)
	return reviewState(v.Runner.Status != runnersdomain.StatusRevoked, err, runnersdomain.ErrNotFound)
}

func (r reviewRunners) Revoke(ctx context.Context, p auth.Principal, id string) error {
	_, err := r.s.Revoke(ctx, p, id)
	return err
}

// reviewShares: a share link is revoked (deleted) through the artifact's task, as on the artifact card.
type reviewShares struct{ s *workflowapp.Service }

func (r reviewShares) ReviewState(ctx context.Context, p auth.Principal, id string) (auditdomain.ReviewState, error) {
	_, active, err := r.s.ShareForReview(ctx, p, id)
	return reviewState(active, err, workflowdomain.ErrNotFound, workflowapp.ErrSharesDisabled)
}

func (r reviewShares) Revoke(ctx context.Context, p auth.Principal, id string) error {
	sh, _, err := r.s.ShareForReview(ctx, p, id)
	if err != nil {
		return err
	}
	return r.s.RevokeShare(ctx, p, sh.TaskID, sh.ArtifactID, sh.ID)
}

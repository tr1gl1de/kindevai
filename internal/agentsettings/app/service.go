// Package app holds the agent settings use cases (KIN-425): keeping what the runners report, the panel's view (Owner
// and project admins), the Owner's approval of a repository file's widening lines and its revocation, and the
// approvals an assignment carries.
package app

import (
	"context"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/agentsettings/domain"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// Audit event kinds.
const (
	KindWideningApproved = "agent_settings.widening_approved"
	KindWideningRevoked  = "agent_settings.widening_revoked"
)

// Actor is the caller.
type Actor struct {
	UserID string
	Login  string
	Owner  bool
}

// Store keeps observations (the newest per project, repository and runner) and approvals (one per project, repository
// and file).
type Store interface {
	SaveObservation(ctx context.Context, o domain.Observation) error
	Observations(ctx context.Context, projectID string, limit int) ([]domain.Observation, error)
	Approvals(ctx context.Context, projectID string) ([]domain.Approval, error)
	SaveApproval(ctx context.Context, a domain.Approval) error
	DeleteApproval(ctx context.Context, projectID, repository, path string) (bool, error)
}

// Projects answers whether the actor manages the project (the Owner or a project admin); domain.ErrNotFound for a
// project the actor cannot see.
type Projects interface {
	Manages(ctx context.Context, a Actor, projectID string) (bool, error)
}

// Audit records audit events in the caller's transaction.
type Audit interface {
	Record(ctx context.Context, e auditapp.Entry) error
}

// Tx runs fn in one transaction.
type Tx interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// Service is the agent settings context.
type Service struct {
	Store    Store
	Projects Projects
	Audit    Audit
	Tx       Tx
	// RunnerNames names runners for the view (id → hostname); nil: ids only.
	RunnerNames func(ctx context.Context) (map[string]string, error)
	Now         func() time.Time
}

func (s *Service) now() time.Time {
	if s.Now == nil {
		return time.Now().UTC()
	}
	return s.Now().UTC()
}

// Observe keeps what a runner reported of an attempt's agent settings (cleaned: runner data is untrusted). An
// observation that cannot be kept is ignored.
func (s *Service) Observe(ctx context.Context, o domain.Observation) error {
	o.SeenAt = s.now()
	c, ok := masked(o).Clean()
	if !ok {
		return nil
	}
	return s.Store.SaveObservation(ctx, c)
}

// masked is o with every line passed through the Control Plane's own redaction (the runner masks first; this holds for
// any runner): a changed line keeps the redaction's mark (domain.Masked) and is shown, never approved.
func masked(o domain.Observation) domain.Observation {
	m := func(ls []string) []string {
		out := make([]string, 0, len(ls))
		for _, l := range ls {
			out = append(out, redact.Text(l))
		}
		return out
	}
	layer := func(l domain.Layer) domain.Layer {
		l.Allow, l.Deny, l.Ask = m(l.Allow), m(l.Deny), m(l.Ask)
		return l
	}
	o.Repo, o.Machine, o.Dropped, o.Approved = layer(o.Repo), layer(o.Machine), m(o.Dropped), m(o.Approved)
	return o
}

// View is the panel's view of a project.
type View struct {
	Repositories []domain.RepositoryView
	Runners      []domain.RunnerView
	RunnerNames  map[string]string
	CanApprove   bool // the Owner
}

func (s *Service) manages(ctx context.Context, a Actor, projectID string) error {
	ok, err := s.Projects.Manages(ctx, a, projectID)
	if err != nil {
		return err
	}
	if !ok {
		return domain.ErrForbidden
	}
	return nil
}

// View returns the project's effective agent settings (Owner and project admins).
func (s *Service) View(ctx context.Context, a Actor, projectID string) (View, error) {
	if err := s.manages(ctx, a, projectID); err != nil {
		return View{}, err
	}
	obs, err := s.Store.Observations(ctx, projectID, domain.MaxObservations)
	if err != nil {
		return View{}, err
	}
	aps, err := s.Store.Approvals(ctx, projectID)
	if err != nil {
		return View{}, err
	}
	v := View{CanApprove: a.Owner}
	v.Repositories, v.Runners = domain.View(obs, aps)
	if s.RunnerNames != nil && len(v.Runners) > 0 {
		if v.RunnerNames, err = s.RunnerNames(ctx); err != nil {
			return View{}, fmt.Errorf("naming runners: %w", err)
		}
	}
	return v, nil
}

// ApproveRequest is the Owner's approval of lines of a repository settings file with exactly the hash SHA256.
type ApproveRequest struct {
	Repository string
	Path       string
	SHA256     string
	Allow      []string
}

// CheckApprove refuses what Approve would refuse, without changing anything: the API runs it before the step-up, so a
// refused request never uses up a grant.
func (s *Service) CheckApprove(ctx context.Context, a Actor, projectID string, r ApproveRequest) (domain.Approval, error) {
	if err := s.manages(ctx, a, projectID); err != nil {
		return domain.Approval{}, err
	}
	if !a.Owner {
		return domain.Approval{}, domain.ErrForbidden
	}
	ap, err := domain.NewApproval(projectID, r.Repository, r.Path, r.SHA256, r.Allow)
	if err != nil {
		return domain.Approval{}, err
	}
	obs, err := s.Store.Observations(ctx, projectID, domain.MaxObservations)
	if err != nil {
		return domain.Approval{}, err
	}
	if err := ap.Offered(obs); err != nil {
		return domain.Approval{}, err
	}
	return ap, nil
}

// Approve makes the chosen dropped allow lines effective for the file with exactly this hash (Owner only; the API asks
// for a dangerous, single-use step-up bound to the request). It replaces the repository file's previous approval and
// is audited.
func (s *Service) Approve(ctx context.Context, a Actor, projectID string, r ApproveRequest) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		ap, err := s.CheckApprove(ctx, a, projectID, r)
		if err != nil {
			return err
		}
		ap.ByID, ap.By, ap.At = a.UserID, a.Login, s.now()
		if err := s.Store.SaveApproval(ctx, ap); err != nil {
			return err
		}
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.User(a.UserID, a.Login), Kind: KindWideningApproved,
			ProjectID: projectID, Subject: "repository:" + ap.Repository, Details: map[string]string{"path": ap.Path,
				"sha256": ap.SHA256, "lines": fmt.Sprint(len(ap.Allow))}})
	})
}

// Revoke removes the approval of a repository file (Owner only; it only narrows, so no step-up). Audited; revoking
// what is not there is domain.ErrNotFound.
func (s *Service) Revoke(ctx context.Context, a Actor, projectID, repository, path string) error {
	if err := s.manages(ctx, a, projectID); err != nil {
		return err
	}
	if !a.Owner {
		return domain.ErrForbidden
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		ok, err := s.Store.DeleteApproval(ctx, projectID, repository, path)
		if err != nil {
			return err
		}
		if !ok {
			return domain.ErrNotFound
		}
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.User(a.UserID, a.Login), Kind: KindWideningRevoked,
			ProjectID: projectID, Subject: "repository:" + repository, Details: map[string]string{"path": path}})
	})
}

// Sendable are the approvals an assignment in the repository carries: those not known to be stale. The runner checks
// the hash again against the file it reads.
func (s *Service) Sendable(ctx context.Context, projectID, repository string) ([]domain.Approval, error) {
	aps, err := s.Store.Approvals(ctx, projectID)
	if err != nil || len(aps) == 0 {
		return nil, err
	}
	obs, err := s.Store.Observations(ctx, projectID, domain.MaxObservations)
	if err != nil {
		return nil, err
	}
	return domain.Sendable(aps, obs, repository), nil
}

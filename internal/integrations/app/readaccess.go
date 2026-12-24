package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// Reading a project's other repositories (KIN-329, KB KIN-A-21). The Owner's switch is read again every time a credential
// is issued (GitHubService.ReadSource), so turning it off stops every attempt that is sent afterwards.

// Audit event kinds of the switch.
const (
	KindReadAccessOn  = "integration.read_access_on"
	KindReadAccessOff = "integration.read_access_off"
)

// ReadAccessStore keeps the switch; the zero value when it was never set.
type ReadAccessStore interface {
	ReadAccess(ctx context.Context, projectID string) (domain.ReadAccess, error)
	SaveReadAccess(ctx context.Context, projectID string, a domain.ReadAccess) error
}

// ReadAccessRunner is a runner of the project: whether its agent can fetch other repositories for reading, and whether its
// AI CLIs run in the strict sandbox, where the copies are mounted read-only.
type ReadAccessRunner struct {
	ID        string
	Name      string
	Supported bool
	Strict    bool
}

// ReadAccessView is the switch as the Owner sees it.
type ReadAccessView struct {
	domain.ReadAccess
	Repositories int      // registered in the project
	Public       []string // those anyone can read, when others are not: code copied into one of them leaves the project
	Runners      []ReadAccessRunner
}

func (s *Service) readAccessView(ctx context.Context, projectID string) (ReadAccessView, error) {
	a, err := s.Store.ReadAccess(ctx, projectID)
	if err != nil {
		return ReadAccessView{}, err
	}
	rs, err := s.Store.Repositories(ctx, projectID)
	if err != nil {
		return ReadAccessView{}, fmt.Errorf("loading repositories: %w", err)
	}
	v := ReadAccessView{ReadAccess: a, Repositories: len(rs)}
	for _, r := range rs {
		if r.GitHub.Public != nil && *r.GitHub.Public {
			v.Public = append(v.Public, r.FullName())
		}
	}
	if len(v.Public) == len(rs) {
		v.Public = nil
	}
	if s.ReadRunners != nil {
		if v.Runners, err = s.ReadRunners(ctx, projectID); err != nil {
			return ReadAccessView{}, fmt.Errorf("loading the project's runners: %w", err)
		}
	}
	return v, nil
}

// ReadAccess returns the project's switch (Owner only).
func (s *Service) ReadAccess(ctx context.Context, actor auth.Principal, projectID string) (ReadAccessView, error) {
	p, err := s.project(ctx, actor, projectID)
	if err != nil {
		return ReadAccessView{}, err
	}
	return s.readAccessView(ctx, p.ID)
}

// SetReadAccess turns the switch (Owner only; the API asks for a step-up to turn it on). Setting what is already set
// changes and records nothing.
func (s *Service) SetReadAccess(ctx context.Context, actor auth.Principal, projectID string, enabled bool) (ReadAccessView, error) {
	p, err := s.project(ctx, actor, projectID)
	if err != nil {
		return ReadAccessView{}, err
	}
	err = s.inTx(ctx, func(ctx context.Context) error {
		old, err := s.Store.ReadAccess(ctx, p.ID)
		if err != nil || old.Enabled == enabled {
			return err
		}
		if err := s.Store.SaveReadAccess(ctx, p.ID, domain.ReadAccess{Enabled: enabled, ByID: actor.UserID, By: actor.Login, At: s.Now()}); err != nil {
			return err
		}
		kind := KindReadAccessOn
		if !enabled {
			kind = KindReadAccessOff
			if err := s.forgetReads(ctx, p.ID, ""); err != nil {
				return err
			}
		}
		return s.record(ctx, auditapp.UserActor(actor), kind, p.ID, "project:"+p.ID, nil)
	})
	if err != nil {
		return ReadAccessView{}, err
	}
	return s.readAccessView(ctx, p.ID)
}

func (s *Service) forgetReads(ctx context.Context, projectID, repository string) error {
	if s.ForgetReads == nil {
		return nil
	}
	return s.ForgetReads(ctx, projectID, repository)
}

// ReadAccessOf reports the switch, for adapters.
func (s *Service) ReadAccessOf(ctx context.Context, projectID string) (bool, error) {
	a, err := s.Store.ReadAccess(ctx, projectID)
	return a.Enabled, err
}

// ReadSource is where a runner fetches another repository of the project from, for reading only: its integration branch
// and, when the App is installed on it, a token that can read the contents of that one repository and nothing else. The
// switch and the registry are checked here, on every call: domain.ErrReadAccessOff when the project does not allow it,
// domain.ErrNotFound for a repository that is not registered in this project, whoever else it belongs to.
func (s *GitHubService) ReadSource(ctx context.Context, projectID, fullName string) (CheckoutSource, error) {
	a, err := s.Store.ReadAccess(ctx, projectID)
	if err != nil {
		return CheckoutSource{}, err
	}
	if !a.Enabled {
		return CheckoutSource{}, domain.ErrReadAccessOff
	}
	return s.source(ctx, projectID, fullName, s.API.ReadToken)
}

// CommitEvidence implements app.CommitChecker (KIN-477): whether the integration branch of the project's repository
// fullName contains sha and, when asked, the commit's message (bounded), read with a token that can read that one
// repository. domain.ErrNotFound for a repository that is not registered in this project, domain.ErrNotInstalled when
// the App cannot read it. It does not depend on the project's read-access switch: that one is about runners fetching
// other repositories.
func (s *GitHubService) CommitEvidence(ctx context.Context, projectID, fullName, sha string, withMessage bool) (CommitEvidence, error) {
	src, err := s.source(ctx, projectID, fullName, s.API.ReadToken)
	if err != nil {
		return CommitEvidence{}, err
	}
	if src.Token.IsZero() {
		return CommitEvidence{}, domain.ErrNotInstalled
	}
	owner, name, _ := strings.Cut(fullName, "/")
	ev := CommitEvidence{Branch: src.Branch}
	if withMessage {
		msg, ok, err := s.API.CommitMessage(ctx, src.Token, owner, name, sha)
		if err != nil || !ok {
			return ev, err // unknown commit: not on any branch, no message
		}
		ev.Message = clip(msg, domain.MaxTrackerCommitMessage)
	}
	ev.OnBranch, err = s.API.ContainsCommit(ctx, src.Token, owner, name, src.Branch, sha)
	return ev, err
}

// mintFunc mints an installation token restricted to one repository.
type mintFunc func(ctx context.Context, c AppCredentials, installationID int64, repo string) (domain.Secret, error)

// source is a registered repository's integration branch and, when the App is installed on it, a token from mint.
func (s *GitHubService) source(ctx context.Context, projectID, fullName string, mint mintFunc) (CheckoutSource, error) {
	r, err := s.Store.RepositoryByFullName(ctx, fullName)
	if err != nil {
		return CheckoutSource{}, err
	}
	if r.ProjectID != projectID {
		return CheckoutSource{}, domain.ErrNotFound
	}
	src := CheckoutSource{Branch: r.IntegrationBranch}
	tok, err := s.repositoryToken(ctx, r, mint)
	switch {
	case errors.Is(err, domain.ErrNotInstalled), errors.Is(err, domain.ErrInstallationUnknown):
	case err != nil:
		return CheckoutSource{}, err
	default:
		src.Token = tok
	}
	return src, nil
}

func (s *GitHubService) repositoryToken(ctx context.Context, r domain.Repository, mint mintFunc) (domain.Secret, error) {
	// The installation and the App are read together: another App may have taken over since r was loaded (KIN-613).
	var creds AppCredentials
	err := s.inTx(ctx, func(ctx context.Context) error {
		now, err := s.Store.RepositoryByID(ctx, r.ID)
		if err != nil {
			return err
		}
		if r = now; r.GitHub.InstallationID == 0 {
			if r.GitHub.Sync.Running(s.Now()) {
				return domain.ErrInstallationUnknown
			}
			return domain.ErrNotInstalled
		}
		creds, err = s.credentials(ctx)
		return err
	})
	if err != nil {
		return domain.Secret{}, err
	}
	return mint(ctx, creds, r.GitHub.InstallationID, r.Name)
}

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// Creating a repository's missing integration branch (KIN-308). It is a write to the Owner's GitHub, so it happens only
// when the Owner asks, once per request, and only creates: no branch is moved or overwritten, main/master are refused.

type branchPayload struct {
	RepositoryID string `json:"repositoryId"`
	SyncID       string `json:"syncId"` // the read that follows the creation
	Branch       string `json:"branch"`
}

// CreateIntegrationBranch asks for the repository's integration branch to be created on GitHub from the default branch
// (Owner only), through the outbox. branch is the name the Owner saw. domain.ErrBranchChanged unless the last read found
// that branch missing.
func (s *GitHubService) CreateIntegrationBranch(ctx context.Context, actor auth.Principal, projectID, id, branch string) (domain.Repository, error) {
	if err := ownerOnly(actor); err != nil {
		return domain.Repository{}, err
	}
	if _, err := s.Projects.Lookup(ctx, projectID); err != nil {
		return domain.Repository{}, err
	}
	var r domain.Repository
	err := s.inTx(ctx, func(ctx context.Context) error {
		var err error
		if r, err = s.Store.Repository(ctx, projectID, id); err != nil {
			return err
		}
		if _, err := s.Store.GitHubApp(ctx); err != nil {
			return err
		}
		if err := r.MayCreateBranch(branch); err != nil {
			return err
		}
		syncID := s.NewID()
		payload, err := json.Marshal(branchPayload{RepositoryID: r.ID, SyncID: syncID, Branch: branch})
		if err != nil {
			return fmt.Errorf("encoding branch creation: %w", err)
		}
		r.StartSync(syncID, s.Now())
		if err := s.Store.SaveRepository(ctx, r); err != nil {
			return fmt.Errorf("saving repository: %w", err)
		}
		if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterGitHub, Topic: TopicBranchCreate,
			Key: "github-branch/" + syncID, Payload: payload}); err != nil {
			return fmt.Errorf("enqueueing branch creation: %w", err)
		}
		return s.record(ctx, auditapp.UserActor(actor), KindBranchRequested, r.ProjectID, repoSubject(r.ID),
			map[string]string{"repository": r.FullName(), "branch": branch})
	})
	if err != nil {
		return domain.Repository{}, err
	}
	return r, nil
}

// HandleBranchCreate is the outbox handler of TopicBranchCreate: it creates the branch, reads the repository again and
// records both. A failure is a result, not a delivery error: it is never tried again without the Owner. A redelivery
// after a crash finds the branch in place and leaves it.
func (s *GitHubService) HandleBranchCreate(ctx context.Context, d messaging.Delivery) error {
	var p branchPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.RepositoryID == "" || p.SyncID == "" || p.Branch == "" {
		return messaging.Permanent(errors.New("malformed branch creation payload"))
	}
	if err := domain.GuardBranch(p.Branch); err != nil {
		return messaging.Permanent(err)
	}
	r, err := s.Store.RepositoryByID(ctx, p.RepositoryID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil // removed meanwhile
	}
	if err != nil {
		return fmt.Errorf("loading repository: %w", err)
	}
	if r.GitHub.Sync.ID == p.SyncID && r.GitHub.Sync.Status != domain.CheckPending {
		return nil // done and recorded by an earlier delivery
	}
	if !r.GitHub.Sync.Running(s.Now()) || r.GitHub.Sync.ID != p.SyncID || r.IntegrationBranch != p.Branch {
		// Superseded, or so late that the Owner was told it timed out: nothing is sent any more.
		return s.recordBranch(ctx, r, p.Branch, branchResult(branchDropped, d), domain.BranchCreation{})
	}
	var made domain.BranchCreation
	var read domain.SyncResult
	creds, err := s.credentials(ctx)
	switch {
	case errors.Is(err, domain.ErrNotConfigured), errors.Is(err, domain.ErrSecretNotSet):
		made.Code, read.Code = "not_configured", "not_configured"
	case err != nil:
		return err
	default:
		tok, err := s.API.InstallationToken(ctx, creds, r.GitHub.InstallationID, r.Name)
		if err != nil {
			made.Code = branchTokenCode(err)
		} else {
			made = s.API.CreateBranch(ctx, tok, r.Owner, r.Name, p.Branch)
		}
		read = s.API.ReadRepository(ctx, creds, r.Owner, r.Name, p.Branch)
	}
	made.CheckResult, read.CheckResult = scrub(made.CheckResult), scrub(read.CheckResult)
	result := branchFailed
	switch {
	case made.Created:
		result = branchCreated
	case made.OK:
		result = branchResult(branchExists, d)
	}
	// The write has happened (or not) whatever became of the repository meanwhile: it is always audited.
	err = s.inTx(ctx, func(ctx context.Context) error {
		now, err := s.Store.RepositoryByID(ctx, p.RepositoryID)
		switch {
		case errors.Is(err, domain.ErrNotFound): // removed meanwhile
		case err != nil:
			return fmt.Errorf("loading repository: %w", err)
		case now.FinishBranchCreation(p.SyncID, made, read, s.Now()):
			if err := s.Store.SaveRepository(ctx, now); err != nil {
				return fmt.Errorf("saving repository: %w", err)
			}
		}
		return s.recordBranch(ctx, r, p.Branch, result, made)
	})
	if err == nil {
		s.logger().Info("integration branch", "repository", r.FullName(), "branch", p.Branch, "result", result, "code", made.Code)
	}
	return err
}

// Outcomes of a requested branch in the audit log.
const (
	branchCreated = "created"
	branchExists  = "exists"  // it was there already and was left as it is
	branchFailed  = "failed"  // code says why
	branchDropped = "dropped" // nothing was sent to GitHub
	// branchUnconfirmed: an earlier delivery was cut short after it may have created the branch.
	branchUnconfirmed = "unconfirmed"
)

// branchResult is result, unless an earlier delivery of d may have created the branch without recording it.
func branchResult(result string, d messaging.Delivery) string {
	if d.Attempt > 1 {
		return branchUnconfirmed
	}
	return result
}

func (s *GitHubService) recordBranch(ctx context.Context, r domain.Repository, branch, result string, made domain.BranchCreation) error {
	return s.record(ctx, auditapp.System(), KindBranchCreated, r.ProjectID, repoSubject(r.ID), map[string]string{
		"repository": r.FullName(), "branch": branch, "result": result, "code": made.Code, "from": made.From, "sha": made.SHA})
}

// branchTokenCode is the stable code of a token that could not be had.
func branchTokenCode(err error) string {
	switch {
	case errors.Is(err, domain.ErrGitHubPermissionMissing):
		return "permission_missing"
	case errors.Is(err, domain.ErrGitHubUnauthorized):
		return "unauthorized"
	case errors.Is(err, domain.ErrGitHubForbidden):
		return "forbidden"
	case errors.Is(err, domain.ErrGitHubNotFound), errors.Is(err, domain.ErrNotInstalled):
		return "not_installed"
	}
	return installationsCode(err)
}

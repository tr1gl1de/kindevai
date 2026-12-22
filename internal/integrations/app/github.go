package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

// GitHub App use cases (KIN-28): the Owner configures the App (ID, private key, webhook secret), tests it and reads
// each registered repository from GitHub (installation, default branch, main/master protection) through the outbox;
// webhooks are verified, scoped to registered repositories and stored in the inbox; adapters get repository-scoped
// installation tokens through RepositoryToken.

// Audit event kinds of the GitHub App.
const (
	KindGitHubConfigured     = "integration.github_configured"
	KindGitHubDisconnected   = "integration.github_disconnected"
	KindGitHubCheckRequested = "integration.github_check_requested"
	KindGitHubChecked        = "integration.github_checked"
	// A new App or key is tested before it is used (KIN-613); the Owner may give one up that waits for them.
	KindGitHubChangeRequested = "integration.github_change_requested"
	KindGitHubChangeDiscarded = "integration.github_change_discarded"
	KindRepositorySynced      = "integration.repository_synced"
	KindBranchRequested       = "integration.branch_requested" // KIN-308: the Owner asked to create the integration branch
	KindBranchCreated         = "integration.branch_created"   // what came of it: result created, exists, failed, dropped or unconfirmed
)

// Outbox and inbox topics of the GitHub App.
const (
	AdapterGitHub       = "github"
	TopicGitHubCheck    = "github.check_app"
	TopicRepositorySync = "github.sync_repository"
	TopicBranchCreate   = "github.create_branch"
	TopicGitHubEvent    = "github.event"
	SourceGitHub        = "github"
)

// GitHubStore keeps the App connection and the repositories' GitHub state. Every method runs on the caller's
// transaction (db.Conn).
type GitHubStore interface {
	GitHubApp(ctx context.Context) (domain.GitHubApp, error) // domain.ErrNotConfigured
	SaveGitHubApp(ctx context.Context, a domain.GitHubApp) error
	DeleteGitHubApp(ctx context.Context) error
	GitHubCandidateStore

	AllRepositories(ctx context.Context) ([]domain.Repository, error)
	Repository(ctx context.Context, projectID, id string) (domain.Repository, error)      // domain.ErrNotFound
	RepositoryByID(ctx context.Context, id string) (domain.Repository, error)             // domain.ErrNotFound
	RepositoryByFullName(ctx context.Context, fullName string) (domain.Repository, error) // domain.ErrNotFound
	SaveRepository(ctx context.Context, r domain.Repository) error
	ReadAccess(ctx context.Context, projectID string) (domain.ReadAccess, error) // KIN-329
}

// AppCredentials sign the App's JWT. The key is a domain.Secret and never printed.
type AppCredentials struct {
	AppID      int64
	PrivateKey domain.Secret
}

// GitHubAPI is the GitHub client as the use cases need it. Check and read failures are results with stable codes
// ("unauthorized", "not_installed", "unreachable", ...) and short details without credentials or response bodies.
type GitHubAPI interface {
	CheckApp(ctx context.Context, c AppCredentials) domain.CheckResult
	// Installations lists the accounts the App is installed on with what they granted; ForgetRepositories drops the
	// cached repository lists. ConvertManifest trades a one-time manifest code for a new App (KIN-280).
	Installations(ctx context.Context, c AppCredentials) ([]domain.Installation, error)
	ForgetRepositories()
	ConvertManifest(ctx context.Context, code domain.Secret) (domain.AppConversion, error)
	// RepositoryInstallation is the App's installation on the repository; domain.ErrNotInstalled when it has none.
	RepositoryInstallation(ctx context.Context, c AppCredentials, owner, name string) (int64, error)
	// ReadRepository reads the repository's state; branch is its integration branch.
	ReadRepository(ctx context.Context, c AppCredentials, owner, name, branch string) domain.SyncResult
	// CreateBranch creates branch at the head of the repository's default branch; a branch that exists is left as it is
	// (KIN-308).
	CreateBranch(ctx context.Context, tok domain.Secret, owner, name, branch string) domain.BranchCreation
	// StatusToken is InstallationToken with permission to read commit statuses only (KIN-436); an App installed before
	// it asked for that permission gets domain.ErrGitHubPermissionMissing.
	StatusToken(ctx context.Context, c AppCredentials, installationID int64, repo string) (domain.Secret, error)
	// InstallationToken mints (or returns a cached, still valid) installation token restricted to one repository.
	InstallationToken(ctx context.Context, c AppCredentials, installationID int64, repo string) (domain.Secret, error)
	// ContainsCommit reports whether branch contains the commit sha (KIN-477), with a read token of the repository.
	ContainsCommit(ctx context.Context, tok domain.Secret, owner, name, branch, sha string) (bool, error)
	// CommitMessage reads a commit's message (KIN-477); ok is false for an unknown commit.
	CommitMessage(ctx context.Context, tok domain.Secret, owner, name, sha string) (string, bool, error)
	// ReadToken is InstallationToken with permission to read the repository's contents only (KIN-329).
	ReadToken(ctx context.Context, c AppCredentials, installationID int64, repo string) (domain.Secret, error)
	// OpenPullRequest opens in.Head into in.Base with the installation token, or returns the open pull request of
	// the head branch (KIN-36).
	OpenPullRequest(ctx context.Context, tok domain.Secret, owner, name string, in domain.PullRequestInput) (domain.PullRequestRef, error)
	// SetPullRequestSection replaces the platform's section in the body of pull request number (domain.WithSection).
	SetPullRequestSection(ctx context.Context, tok domain.Secret, owner, name string, number int, text string) error
	// CheckRuns lists a commit's latest check runs; PullRequest reads one; MergePullRequest merges it into base
	// (merge commit) only while its head is sha: domain.ErrHeadMoved, domain.ErrNotMergeable (KIN-37).
	CheckRuns(ctx context.Context, tok domain.Secret, owner, name, sha string) (runs []domain.CheckRun, total int, err error)
	// CombinedStatus is the commit's combined legacy status (KIN-436).
	CombinedStatus(ctx context.Context, tok domain.Secret, owner, name, sha string) (domain.CommitStatus, error)
	PullRequest(ctx context.Context, tok domain.Secret, owner, name string, number int) (domain.PullRequestState, error)
	// HasWorkflows reports GitHub Actions workflow files on branch (KIN-291).
	HasWorkflows(ctx context.Context, tok domain.Secret, owner, name, branch string) (bool, error)
	MergePullRequest(ctx context.Context, tok domain.Secret, owner, name string, number int, sha, base string) (string, error)
	// Unreleased compares head with the repository's main or master; SaveReleasePullRequest opens the pull request
	// between them or updates the text of the open one the platform wrote (KIN-292).
	Unreleased(ctx context.Context, tok domain.Secret, owner, name, head string) (domain.Unreleased, error)
	SaveReleasePullRequest(ctx context.Context, tok domain.Secret, owner, name string, in domain.PullRequestInput) (domain.PullRequestRef, error)
}

// Inbox stores verified webhook deliveries durably, deduplicated by delivery id (messaging.Inbox).
type Inbox interface {
	Receive(ctx context.Context, e messaging.InboundEvent) (bool, error)
}

// GitHubEventHandler consumes a processed webhook event of a registered repository. It runs inside the inbox
// transaction, so it must be quick and must not call external systems (enqueue to the outbox instead).
type GitHubEventHandler func(ctx context.Context, repo domain.Repository, e domain.GitHubEvent) error

// GitHubService implements the GitHub App use cases.
type GitHubService struct {
	Vault    *Vault
	Store    GitHubStore
	Projects Projects
	Tx       TxRunner
	Audit    AuditLog
	Outbox   Outbox
	Inbox    Inbox
	API      GitHubAPI
	Now      func() time.Time
	NewID    func() string
	Logger   *slog.Logger
	// Handlers receive webhook events of registered repositories (CI handling, PR tracking of later tasks).
	Handlers []GitHubEventHandler
	// PlatformCI takes a completed check suite on a branch of a registered repository (in the inbox transaction) and
	// reports whether the platform published that branch: its CI then belongs to the execution (KIN-37), not the
	// Alert Center. nil: every branch is someone else's.
	PlatformCI func(ctx context.Context, repository, branch, headSHA, delivery string) (bool, error)
	// IntegrationMoved takes a push to a registered repository's integration branch (KIN-389, in the inbox
	// transaction): the workflow checks its open pull requests into that branch for conflicts.
	IntegrationMoved func(ctx context.Context, repository, branch, headSHA, delivery string) error
	// PullRequestMerged takes a pull request that was merged on GitHub (KIN-611, in the inbox transaction).
	PullRequestMerged func(ctx context.Context, repository, branch string, number int, delivery string) error
	// Manifests is the one-click way to create the App (KIN-280); the zero value leaves only the manual way.
	Manifests ManifestConfig
	// InstallationsRead runs in the transaction that stores a successful App test: the list of repositories the App
	// reaches is refreshed (ghrunners). nil: nothing follows.
	InstallationsRead func(ctx context.Context) error
	// Health is what the outbox knows about GitHub; an App that takes over starts without the failures of the replaced
	// one. nil: nothing is tracked.
	Health AdapterHealth
	// InstallationsChanged runs in the transaction in which another App takes over: every repository known by name gets the
	// new App's installation on it, 0 while that is unknown (ghrunners keeps its own list, KIN-613).
	InstallationsChanged func(ctx context.Context, on func(fullName string) int64) error
	// RunnerRepositories are the repositories that GitHub Actions runners of the platform serve (ghrunners): they lose
	// their runners with an App that does not reach them (KIN-613). nil: there are none.
	RunnerRepositories func(ctx context.Context) ([]domain.AppUse, error)
}

// GitHubView is the App as the Owner sees it: credentials only as metadata.
type GitHubView struct {
	App           domain.GitHubApp
	PrivateKey    domain.SecretMeta
	WebhookSecret domain.SecretMeta
	// Candidate is a new App or key that is being tested, waits for the Owner or was refused (KIN-613); nil when there is
	// none. App is in use until then.
	Candidate *GitHubCandidateView
}

// GitHubInput configures the App; an empty PrivateKey or WebhookSecret keeps the stored one.
type GitHubInput struct {
	AppID         string
	PrivateKey    string
	WebhookSecret string
}

// WebhookDelivery is one POST from GitHub, before verification.
type WebhookDelivery struct {
	ID        string // X-GitHub-Delivery
	Event     string // X-GitHub-Event
	Signature string // X-Hub-Signature-256
	Body      []byte
}

// WebhookOutcome tells the webhook endpoint what happened to a verified delivery.
type WebhookOutcome string

const (
	WebhookAccepted  WebhookOutcome = "accepted"  // stored in the inbox
	WebhookDuplicate WebhookOutcome = "duplicate" // the delivery id was already stored
	WebhookIgnored   WebhookOutcome = "ignored"   // an event the platform does not process, or an unregistered repository
)

const githubSubject = "integration:github"

func (s *GitHubService) logger() *slog.Logger {
	if s.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Logger
}

func (s *GitHubService) inTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if s.Audit == nil || s.Tx == nil || s.Outbox == nil {
		return errNotConfigured
	}
	return s.Tx.InTx(ctx, fn)
}

func (s *GitHubService) record(ctx context.Context, actor auditapp.Actor, kind, projectID, subject string, details map[string]string) error {
	return s.Audit.Record(ctx, auditapp.Entry{Actor: actor, Kind: kind, ProjectID: projectID, Subject: subject, Details: details})
}

func (s *GitHubService) view(ctx context.Context) (*GitHubView, error) {
	a, err := s.Store.GitHubApp(ctx)
	if errors.Is(err, domain.ErrNotConfigured) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("loading github app: %w", err)
	}
	v := &GitHubView{App: a}
	if v.PrivateKey, err = s.Vault.Meta(ctx, domain.SecretGitHubAppPrivateKey); err != nil {
		return nil, fmt.Errorf("loading private key metadata: %w", err)
	}
	if v.WebhookSecret, err = s.Vault.Meta(ctx, domain.SecretGitHubWebhookSecret); err != nil {
		return nil, fmt.Errorf("loading webhook secret metadata: %w", err)
	}
	v.App.Check = a.Check.At(s.Now())
	if v.Candidate, err = s.candidateView(ctx, a); err != nil {
		return nil, err
	}
	return v, nil
}

// GitHub returns the App connection (Owner only); nil when none is configured.
func (s *GitHubService) GitHub(ctx context.Context, actor auth.Principal) (*GitHubView, error) {
	if err := ownerOnly(actor); err != nil {
		return nil, err
	}
	return s.view(ctx)
}

// CheckConfigureGitHub refuses GitHub App credentials before a step-up (KIN-441): not the Owner, a bad app id, key
// or webhook secret. Which of them a first configuration requires is checked by ConfigureGitHub.
func (s *GitHubService) CheckConfigureGitHub(actor auth.Principal, in GitHubInput) error {
	_, _, _, err := parseGitHub(actor, in)
	return err
}

func parseGitHub(actor auth.Principal, in GitHubInput) (appID int64, key, hook domain.Secret, err error) {
	if err = ownerOnly(actor); err != nil {
		return 0, key, hook, err
	}
	if appID, err = domain.NewAppID(in.AppID); err != nil {
		return 0, key, hook, err
	}
	if in.PrivateKey != "" {
		if key, err = domain.NewPrivateKey(in.PrivateKey); err != nil {
			return 0, key, hook, err
		}
	}
	if in.WebhookSecret != "" {
		if hook, err = domain.NewWebhookSecret(in.WebhookSecret); err != nil {
			return 0, key, hook, err
		}
	}
	return appID, key, hook, nil
}

// CheckDisconnectGitHub refuses disconnecting GitHub before a step-up (KIN-441): not the Owner, or nothing to
// disconnect (domain.ErrNotConfigured).
func (s *GitHubService) CheckDisconnectGitHub(ctx context.Context, actor auth.Principal) error {
	if err := ownerOnly(actor); err != nil {
		return err
	}
	_, err := s.Store.GitHubApp(ctx)
	return err
}

// ConfigureGitHub sets the App ID and replaces the credentials that are given (Owner only). The first configuration
// needs both; a new App ID needs its private key again. A new App or key for a connection that may work is only tested
// (KIN-613): it takes over once GitHub accepts it (HandleGitHubCandidateCheck), with the webhook secret given beside it.
// A webhook secret alone, which GitHub offers no test for, and settings for a connection known to be broken apply at once.
// A key that takes effect re-reads every registered repository.
func (s *GitHubService) ConfigureGitHub(ctx context.Context, actor auth.Principal, in GitHubInput) (GitHubView, error) {
	appID, key, hook, err := parseGitHub(actor, in)
	if err != nil {
		return GitHubView{}, err
	}
	var view *GitHubView
	staged, sameApp := false, true
	err = s.inTx(ctx, func(ctx context.Context) error {
		now := s.Now()
		a, err := s.Store.GitHubApp(ctx)
		switch {
		case errors.Is(err, domain.ErrNotConfigured):
			if key.IsZero() {
				return &domain.ValidationError{Field: "privateKey", Code: "required"}
			}
			if hook.IsZero() {
				return &domain.ValidationError{Field: "webhookSecret", Code: "required"}
			}
			a = domain.NewGitHubApp(appID, now)
		case err != nil:
			return fmt.Errorf("loading github app: %w", err)
		default:
			if a.AppID != appID && key.IsZero() { // a key belongs to one App
				return &domain.ValidationError{Field: "privateKey", Code: "key_required_for_app"}
			}
			if !key.IsZero() { // a new App ID comes with a key
				if staged = a.MayWork(); staged {
					if err := s.stageCandidate(ctx, domain.GitHubCandidate{App: domain.NewGitHubApp(appID, now)}, key, hook, actor.UserID); err != nil {
						return err
					}
					if err := s.record(ctx, auditapp.UserActor(actor), KindGitHubChangeRequested, "", githubSubject, map[string]string{
						"appId": strconv.FormatInt(appID, 10), "replacesAppId": strconv.FormatInt(a.AppID, 10),
						"webhookSecretChanged": strconv.FormatBool(!hook.IsZero())}); err != nil {
						return err
					}
					view, err = s.view(ctx)
					return err
				}
				a.Check = domain.Check{Status: domain.CheckNone}
				if err := s.dropCandidate(ctx); err != nil {
					return err
				}
			}
			if sameApp = a.AppID == appID; !sameApp {
				old := a
				a.AppID, a.Slug, a.Installations = appID, "", nil
				a.Replace(old)
			}
			a.AppID, a.UpdatedAt = appID, now
		}
		if !key.IsZero() {
			if err := s.Vault.Put(ctx, domain.SecretGitHubAppPrivateKey, key, actor.UserID); err != nil {
				return err
			}
		}
		if !hook.IsZero() {
			if err := s.Vault.Put(ctx, domain.SecretGitHubWebhookSecret, hook, actor.UserID); err != nil {
				return err
			}
		}
		if err := s.Store.SaveGitHubApp(ctx, a); err != nil {
			return fmt.Errorf("saving github app: %w", err)
		}
		if !key.IsZero() {
			if sameApp {
				err = s.resyncRepositories(ctx, func(r domain.Repository) int64 { return r.GitHub.InstallationID })
			} else {
				err = s.moveRepositories(ctx, unknownInstallation)
			}
			if err != nil {
				return err
			}
		}
		if view, err = s.view(ctx); err != nil {
			return err
		}
		return s.record(ctx, auditapp.UserActor(actor), KindGitHubConfigured, "", githubSubject, map[string]string{
			"appId": strconv.FormatInt(appID, 10), "privateKeyChanged": strconv.FormatBool(!key.IsZero()),
			"webhookSecretChanged": strconv.FormatBool(!hook.IsZero())})
	})
	if err != nil {
		return GitHubView{}, err
	}
	if staged {
		s.logger().Info("new github app settings are tested before use", "app_id", appID, "by", actor.UserID)
		return *view, nil
	}
	if !key.IsZero() {
		s.appReplaced()
	}
	s.logger().Info("github app configured", "app_id", appID, "private_key_changed", !key.IsZero(),
		"webhook_secret_changed", !hook.IsZero(), "by", actor.UserID)
	return *view, nil
}

// DisconnectGitHub removes the App and its credentials (Owner only); the repository registry stays.
func (s *GitHubService) DisconnectGitHub(ctx context.Context, actor auth.Principal) error {
	if err := ownerOnly(actor); err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context) error {
		if _, err := s.Store.GitHubApp(ctx); err != nil {
			return err
		}
		if err := s.Store.DeleteGitHubApp(ctx); err != nil {
			return fmt.Errorf("deleting github app: %w", err)
		}
		for _, name := range []domain.SecretName{domain.SecretGitHubAppPrivateKey, domain.SecretGitHubWebhookSecret} {
			if err := s.Vault.Delete(ctx, name); err != nil {
				return fmt.Errorf("deleting %s: %w", name, err)
			}
		}
		if err := s.dropCandidate(ctx); err != nil {
			return err
		}
		return s.record(ctx, auditapp.UserActor(actor), KindGitHubDisconnected, "", githubSubject, nil)
	})
}

// CheckGitHub starts an App test (Owner only) through the outbox; HandleGitHubCheck runs it.
func (s *GitHubService) CheckGitHub(ctx context.Context, actor auth.Principal) (GitHubView, error) {
	if err := ownerOnly(actor); err != nil {
		return GitHubView{}, err
	}
	var view *GitHubView
	err := s.inTx(ctx, func(ctx context.Context) error {
		a, err := s.Store.GitHubApp(ctx)
		if err != nil {
			return err
		}
		testing, err := s.settleCandidate(ctx) // the result of new settings comes first
		if err != nil {
			return err
		}
		if !testing && !a.Check.Running(s.Now()) {
			if err := s.startCheck(ctx, &a); err != nil {
				return err
			}
			if err := s.record(ctx, auditapp.UserActor(actor), KindGitHubCheckRequested, "", githubSubject, map[string]string{"checkId": a.Check.ID}); err != nil {
				return err
			}
		}
		view, err = s.view(ctx)
		return err
	})
	if err != nil {
		return GitHubView{}, err
	}
	return *view, nil
}

// startCheck saves the App with a pending test and enqueues it, in the caller's transaction.
func (s *GitHubService) startCheck(ctx context.Context, a *domain.GitHubApp) error {
	id := s.NewID()
	a.Check.Start(id, s.Now())
	if err := s.Store.SaveGitHubApp(ctx, *a); err != nil {
		return fmt.Errorf("saving github app: %w", err)
	}
	return enqueueCheck(ctx, s.Outbox, AdapterGitHub, TopicGitHubCheck, githubCheckKey, id)
}

// unknownInstallation: the reads that follow find the installations of another App (domain.ErrInstallationUnknown until
// then); the replaced App's are never used with the new key.
func unknownInstallation(string) int64 { return 0 }

// moveRepositories gives every repository the installation of the App that takes over, in the caller's transaction, and
// reads it again.
func (s *GitHubService) moveRepositories(ctx context.Context, on func(fullName string) int64) error {
	if s.InstallationsChanged != nil {
		if err := s.InstallationsChanged(ctx, on); err != nil {
			return fmt.Errorf("moving repositories to the new app: %w", err)
		}
	}
	return s.resyncRepositories(ctx, func(r domain.Repository) int64 { return on(r.FullName()) })
}

// resyncRepositories reads every registered repository from GitHub again, in the caller's transaction; installation is
// the App's installation on it until then.
func (s *GitHubService) resyncRepositories(ctx context.Context, installation func(domain.Repository) int64) error {
	repos, err := s.Store.AllRepositories(ctx)
	if err != nil {
		return fmt.Errorf("listing repositories: %w", err)
	}
	for _, r := range repos {
		r.GitHub.InstallationID = installation(r)
		if err := s.startSync(ctx, &r); err != nil {
			return err
		}
	}
	return nil
}

// credentials loads the App ID and private key for a call to GitHub, together: a key signs for its own App only.
func (s *GitHubService) credentials(ctx context.Context) (AppCredentials, error) {
	var c AppCredentials
	err := s.inTx(ctx, func(ctx context.Context) error {
		a, err := s.Store.GitHubApp(ctx)
		if err != nil {
			return err
		}
		c.AppID = a.AppID
		c.PrivateKey, err = s.Vault.Credential(ctx, domain.SecretGitHubAppPrivateKey)
		return err
	})
	if err != nil {
		return AppCredentials{}, err
	}
	return c, nil
}

// AppCredentials loads the App's credentials for a trusted adapter acting on its own (the ghrunners outbox workers,
// KIN-214); domain.ErrNotConfigured when no App is connected. Never pass them to a request handler.
func (s *GitHubService) AppCredentials(ctx context.Context) (AppCredentials, error) {
	return s.credentials(ctx)
}

// scrub is a safety net: the client must not put credentials into results; mask anything that looks like one.
func scrub(r domain.CheckResult) domain.CheckResult {
	r.Detail, r.Code = redact.Text(r.Detail), redact.Text(r.Code)
	return r
}

// checkApp authenticates as the App and, when that works, reads where it is installed.
func (s *GitHubService) checkApp(ctx context.Context, creds AppCredentials) (domain.CheckResult, []domain.InstallationState) {
	res := s.API.CheckApp(ctx, creds)
	if !res.OK {
		return res, nil
	}
	list, err := s.API.Installations(ctx, creds)
	if err != nil {
		return domain.CheckResult{Code: installationsCode(err)}, nil
	}
	out := make([]domain.InstallationState, 0, len(list))
	for _, i := range list {
		out = append(out, i.State())
	}
	s.API.ForgetRepositories()
	return res, out
}

func installationsCode(err error) string {
	switch {
	case errors.Is(err, domain.ErrGitHubRateLimited):
		return "rate_limited"
	case errors.Is(err, domain.ErrGitHubUnavailable):
		return "unavailable"
	case errors.Is(err, domain.ErrGitHubAnswerTooLarge):
		return "too_large"
	}
	return "unexpected_status"
}

// HandleGitHubCheck is the outbox handler of TopicGitHubCheck: it authenticates as the App, reads its installations and
// records the result.
// A superseded or finished test is dropped; a failed test is a result, not a delivery error.
func (s *GitHubService) HandleGitHubCheck(ctx context.Context, d messaging.Delivery) error {
	var p checkPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.CheckID == "" {
		return messaging.Permanent(errors.New("malformed app test payload"))
	}
	a, err := s.Store.GitHubApp(ctx)
	if errors.Is(err, domain.ErrNotConfigured) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("loading github app: %w", err)
	}
	if a.Check.Status != domain.CheckPending || a.Check.ID != p.CheckID {
		return nil
	}
	var res domain.CheckResult
	var installations []domain.InstallationState
	creds, err := s.credentials(ctx)
	switch {
	case errors.Is(err, domain.ErrNotConfigured):
		return nil
	case errors.Is(err, domain.ErrSecretNotSet):
		res = domain.CheckResult{Code: "not_configured"}
	case err != nil:
		return err
	default:
		res, installations = s.checkApp(ctx, creds)
	}
	res = scrub(res)
	var applied bool
	err = s.inTx(ctx, func(ctx context.Context) error {
		a, err := s.Store.GitHubApp(ctx)
		if errors.Is(err, domain.ErrNotConfigured) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("loading github app: %w", err)
		}
		if applied = a.Check.Finish(p.CheckID, res, s.Now()); !applied {
			return nil
		}
		if res.OK {
			a.Installations = installations
			if domain.ValidAppSlug(res.Detail) {
				a.Slug = res.Detail
			}
		}
		if err := s.Store.SaveGitHubApp(ctx, a); err != nil {
			return fmt.Errorf("saving github app: %w", err)
		}
		if res.OK && s.InstallationsRead != nil {
			if err := s.InstallationsRead(ctx); err != nil {
				return err
			}
		}
		return s.record(ctx, auditapp.System(), KindGitHubChecked, "", githubSubject,
			map[string]string{"checkId": p.CheckID, "status": string(a.Check.Status), "code": a.Check.Code})
	})
	if err == nil && applied {
		s.logger().Info("github app tested", "check", p.CheckID, "ok", res.OK, "code", res.Code)
	}
	return err
}

type syncPayload struct {
	RepositoryID string `json:"repositoryId"`
	SyncID       string `json:"syncId"`
}

// startSync marks a read of r from GitHub as pending and enqueues it, in the caller's transaction.
func (s *GitHubService) startSync(ctx context.Context, r *domain.Repository) error {
	id := s.NewID()
	payload, err := json.Marshal(syncPayload{RepositoryID: r.ID, SyncID: id})
	if err != nil {
		return fmt.Errorf("encoding repository read: %w", err)
	}
	r.StartSync(id, s.Now())
	if err := s.Store.SaveRepository(ctx, *r); err != nil {
		return fmt.Errorf("saving repository: %w", err)
	}
	if err := s.Outbox.Enqueue(ctx, messaging.Message{Adapter: AdapterGitHub, Topic: TopicRepositorySync,
		Key: "github-sync/" + id, Payload: payload}); err != nil {
		return fmt.Errorf("enqueueing repository read: %w", err)
	}
	return nil
}

// RepositoryAdded reads a newly registered repository from GitHub when the App is configured. Service calls it
// inside the registration's transaction.
func (s *GitHubService) RepositoryAdded(ctx context.Context, r domain.Repository) error {
	if _, err := s.Store.GitHubApp(ctx); errors.Is(err, domain.ErrNotConfigured) {
		return nil
	} else if err != nil {
		return fmt.Errorf("loading github app: %w", err)
	}
	return s.startSync(ctx, &r)
}

// SyncRepository reads a project's repository from GitHub again (Owner only): installation, default branch and
// main/master protection.
func (s *GitHubService) SyncRepository(ctx context.Context, actor auth.Principal, projectID, id string) (domain.Repository, error) {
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
		if r.GitHub.Sync.Running(s.Now()) {
			return nil
		}
		return s.startSync(ctx, &r)
	})
	if err != nil {
		return domain.Repository{}, err
	}
	r.GitHub.Sync = r.GitHub.Sync.At(s.Now())
	return r, nil
}

// HandleRepositorySync is the outbox handler of TopicRepositorySync.
func (s *GitHubService) HandleRepositorySync(ctx context.Context, d messaging.Delivery) error {
	var p syncPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.RepositoryID == "" || p.SyncID == "" {
		return messaging.Permanent(errors.New("malformed repository read payload"))
	}
	r, err := s.Store.RepositoryByID(ctx, p.RepositoryID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil // removed meanwhile
	}
	if err != nil {
		return fmt.Errorf("loading repository: %w", err)
	}
	if r.GitHub.Sync.Status != domain.CheckPending || r.GitHub.Sync.ID != p.SyncID {
		return nil
	}
	var res domain.SyncResult
	creds, err := s.credentials(ctx)
	switch {
	case errors.Is(err, domain.ErrNotConfigured), errors.Is(err, domain.ErrSecretNotSet):
		res.Code = "not_configured"
	case err != nil:
		return err
	default:
		res = s.API.ReadRepository(ctx, creds, r.Owner, r.Name, r.IntegrationBranch)
	}
	res.CheckResult = scrub(res.CheckResult)
	var applied bool
	err = s.inTx(ctx, func(ctx context.Context) error {
		r, err := s.Store.RepositoryByID(ctx, p.RepositoryID)
		if errors.Is(err, domain.ErrNotFound) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("loading repository: %w", err)
		}
		if applied = r.FinishSync(p.SyncID, res, s.Now()); !applied {
			return nil
		}
		if err := s.Store.SaveRepository(ctx, r); err != nil {
			return fmt.Errorf("saving repository: %w", err)
		}
		return s.record(ctx, auditapp.System(), KindRepositorySynced, r.ProjectID, repoSubject(r.ID), map[string]string{
			"repository": r.FullName(), "status": string(r.GitHub.Sync.Status), "code": r.GitHub.Sync.Code,
			"protection": string(r.GitHub.Protection), "unprotected": strings.Join(r.GitHub.Unprotected, ",")})
	})
	if err == nil && applied {
		s.logger().Info("repository read from github", "repository", r.FullName(), "ok", res.OK, "code", res.Code)
	}
	return err
}

// MaxDeliveryIDLen bounds X-GitHub-Delivery (a UUID in practice).
const MaxDeliveryIDLen = 100

// ReceiveWebhook verifies a delivery with the webhook secret (HMAC-SHA256, constant time), drops events the
// platform does not process and events of unregistered repositories, and stores the rest in the inbox in compact
// form, deduplicated by delivery id. domain.ErrNotConfigured without a webhook secret, domain.ErrBadSignature for a
// forged or corrupted delivery.
func (s *GitHubService) ReceiveWebhook(ctx context.Context, d WebhookDelivery) (WebhookOutcome, error) {
	secret, err := s.Vault.Credential(ctx, domain.SecretGitHubWebhookSecret)
	if errors.Is(err, domain.ErrSecretNotSet) {
		return "", domain.ErrNotConfigured
	}
	if err != nil {
		return "", err
	}
	if !domain.VerifySignature(secret, d.Body, d.Signature) {
		return "", domain.ErrBadSignature
	}
	if d.ID == "" || len(d.ID) > MaxDeliveryIDLen || strings.ContainsFunc(d.ID, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return "", &domain.ValidationError{Field: "X-GitHub-Delivery", Code: "delivery_id_format"}
	}
	if !domain.SupportedEvent(d.Event) {
		return WebhookIgnored, nil
	}
	e, err := domain.ParseGitHubEvent(d.Event, d.Body)
	if err != nil {
		return "", err
	}
	if e.Event != domain.EventPing {
		// Scope: only registered repositories reach the platform; anything else the App sees is dropped.
		r, err := s.Store.RepositoryByFullName(ctx, e.Repository)
		if errors.Is(err, domain.ErrNotFound) {
			return WebhookIgnored, nil
		}
		if err != nil {
			return "", fmt.Errorf("looking up repository: %w", err)
		}
		// A repository read from GitHub belongs to one installation; a delivery naming another is not ours.
		if r.GitHub.InstallationID != 0 && e.InstallationID != 0 && r.GitHub.InstallationID != e.InstallationID {
			return WebhookIgnored, nil
		}
	}
	payload, err := json.Marshal(e)
	if err != nil {
		return "", fmt.Errorf("encoding event: %w", err)
	}
	fresh, err := s.Inbox.Receive(ctx, messaging.InboundEvent{Source: SourceGitHub, DeliveryID: d.ID, Topic: TopicGitHubEvent, Payload: payload})
	if err != nil {
		return "", fmt.Errorf("storing webhook delivery: %w", err)
	}
	if !fresh {
		return WebhookDuplicate, nil
	}
	return WebhookAccepted, nil
}

// HandleGitHubEvent is the inbox handler of TopicGitHubEvent (inside the inbox transaction): it records the
// delivery on the App and hands events of still-registered repositories to the Handlers.
func (s *GitHubService) HandleGitHubEvent(ctx context.Context, in messaging.InboundEvent) error {
	var e domain.GitHubEvent
	if err := json.Unmarshal(in.Payload, &e); err != nil || e.Event == "" {
		return messaging.Permanent(errors.New("malformed github event"))
	}
	e.Delivery = in.DeliveryID
	a, err := s.Store.GitHubApp(ctx)
	switch {
	case errors.Is(err, domain.ErrNotConfigured):
		return nil // disconnected meanwhile
	case err != nil:
		return fmt.Errorf("loading github app: %w", err)
	}
	a.Delivered(e.Event, s.Now())
	if err := s.Store.SaveGitHubApp(ctx, a); err != nil {
		return fmt.Errorf("saving github app: %w", err)
	}
	if e.Event == domain.EventPing {
		return nil
	}
	r, err := s.Store.RepositoryByFullName(ctx, e.Repository)
	if errors.Is(err, domain.ErrNotFound) {
		return nil // unregistered meanwhile
	}
	if err != nil {
		return fmt.Errorf("loading repository: %w", err)
	}
	for _, h := range s.Handlers {
		if err := h(ctx, r, e); err != nil {
			return err
		}
	}
	s.logger().Debug("github event", "event", e.Event, "action", e.Action, "repository", r.FullName(), "delivery", in.DeliveryID)
	return nil
}

// CheckoutSource is where a runner checks a repository out from (KIN-29).
type CheckoutSource struct {
	Branch string        // the integration branch: the base of the attempt's work branch
	Token  domain.Secret // zero when the App is not (known to be) installed on the repository (public repositories)
	// BotName and BotEmail are the App's bot as a commit identity (KIN-438): the runner's fallback when its operator set
	// none. Empty while the App's slug is not known.
	BotName, BotEmail string
}

// CheckoutSource returns the registered repository's integration branch and, when the App is installed on it, a
// token for that repository only. A repository not registered for the project is domain.ErrNotFound.
func (s *GitHubService) CheckoutSource(ctx context.Context, projectID, fullName string) (CheckoutSource, error) {
	src, err := s.source(ctx, projectID, fullName, s.API.InstallationToken)
	if err != nil {
		return src, err
	}
	if a, err := s.Store.GitHubApp(ctx); err == nil {
		src.BotName, src.BotEmail = domain.AppBotIdentity(a.Slug)
	}
	return src, nil
}

// RepositoryToken returns an installation token that can reach only the given repository, for adapters acting
// for a project (no actor: callers are trusted adapters). A repository not registered for that project is
// domain.ErrNotFound, so one project's work never gets a token for another project's repository.
// domain.ErrNotInstalled when the App is not installed on it (as of the last read); domain.ErrInstallationUnknown
// while the read that would tell is pending. The token is minted on demand and cached in memory only, by the API
// client, for less than its lifetime.
func (s *GitHubService) RepositoryToken(ctx context.Context, projectID, fullName string) (domain.Secret, error) {
	r, err := s.Store.RepositoryByFullName(ctx, fullName)
	if err != nil {
		return domain.Secret{}, err
	}
	if r.ProjectID != projectID {
		return domain.Secret{}, domain.ErrNotFound
	}
	return s.repositoryToken(ctx, r, s.API.InstallationToken)
}

// PullRequestInput asks to open the pull request of Head (a feature/ branch) of the project's Repository
// ("owner/name") into its integration branch (KIN-36).
type PullRequestInput struct {
	ProjectID  string
	Repository string
	Head       string
	Title      string
	Body       string
}

// OpenPullRequest opens the pull request of a published branch into the registered repository's integration branch,
// or returns the open one of that branch (idempotent). The base is never main/master (domain.ErrProtectedBranch,
// checked before GitHub is called) and the head must be a feature/ branch; a repository not registered for the
// project is domain.ErrNotFound, an App not installed on it domain.ErrNotInstalled (domain.ErrInstallationUnknown
// while that is still being read: try again).
func (s *GitHubService) OpenPullRequest(ctx context.Context, in PullRequestInput) (domain.PullRequestRef, error) {
	if !strings.HasPrefix(in.Head, "feature/") || domain.IsProtectedBranch(in.Head) {
		return domain.PullRequestRef{}, fmt.Errorf("head %q is not a feature branch: %w", in.Head, domain.ErrProtectedBranch)
	}
	r, err := s.Store.RepositoryByFullName(ctx, in.Repository)
	if err != nil {
		return domain.PullRequestRef{}, err
	}
	if r.ProjectID != in.ProjectID {
		return domain.PullRequestRef{}, domain.ErrNotFound
	}
	base := r.IntegrationBranch
	if base == "" {
		base = domain.DefaultIntegrationBranch
	}
	if err := domain.GuardBranch(base); err != nil {
		return domain.PullRequestRef{}, fmt.Errorf("integration branch %q: %w", base, err)
	}
	tok, err := s.RepositoryToken(ctx, in.ProjectID, in.Repository)
	if err != nil {
		return domain.PullRequestRef{}, err
	}
	// KIN-438: signed, so a later round's text replaces it only while nobody edited it.
	return s.API.OpenPullRequest(ctx, tok, r.Owner, r.Name, domain.PullRequestInput{Base: base, Head: in.Head,
		Title: in.Title, Body: domain.SignPullText(in.Title, in.Body)})
}

// SetPullRequestSection writes the platform's section of a pull request of the project's registered repository (KIN-326).
func (s *GitHubService) SetPullRequestSection(ctx context.Context, projectID, repository string, number int, text string) error {
	r, err := s.projectRepository(ctx, projectID, repository)
	if err != nil {
		return err
	}
	tok, err := s.RepositoryToken(ctx, projectID, repository)
	if err != nil {
		return err
	}
	return s.API.SetPullRequestSection(ctx, tok, r.Owner, r.Name, number, text)
}

// CIResult is the combined CI state of a commit: State, the failed checks named in Detail, and their output for a
// CI fix round (KIN-106; untrusted, bounded).
type CIResult struct {
	State, Detail, Output string
}

// CIStatus is the combined CI state of commit sha of the project's registered repository (KIN-37): its latest check
// runs, domain.CombineChecks, and the failed checks' output (domain.FailedOutput).
func (s *GitHubService) CIStatus(ctx context.Context, projectID, repository, sha string) (CIResult, error) {
	r, err := s.projectRepository(ctx, projectID, repository)
	if err != nil {
		return CIResult{}, err
	}
	tok, err := s.RepositoryToken(ctx, projectID, repository)
	if err != nil {
		return CIResult{}, err
	}
	runs, total, err := s.API.CheckRuns(ctx, tok, r.Owner, r.Name, sha)
	if err != nil {
		return CIResult{}, err
	}
	res := CIResult{}
	res.State, res.Detail = domain.CombineChecks(runs, total)
	if res.State == domain.CIStateNone {
		// KIN-436: no check run is not yet "no CI": a CI that reports commit statuses only is CI too. An App installed
		// before it asked for "statuses: read" cannot tell; the pull request's mergeable state ("unstable") still holds
		// a merge without CI there.
		st, err := s.commitStatus(ctx, projectID, repository, r.Owner, r.Name, sha)
		if errors.Is(err, domain.ErrGitHubPermissionMissing) || errors.Is(err, domain.ErrGitHubForbidden) {
			return res, nil
		}
		if err != nil {
			return CIResult{}, err
		}
		res.State, res.Detail = domain.CombineStatus(st)
		return res, nil
	}
	if res.State == domain.CIStateFailed {
		res.Output = domain.FailedOutput(runs)
	}
	return res, nil
}

// commitStatus reads the head's combined commit status with a token that may read statuses only.
func (s *GitHubService) commitStatus(ctx context.Context, projectID, repository, owner, name, sha string) (domain.CommitStatus, error) {
	r, err := s.Store.RepositoryByFullName(ctx, repository)
	if err != nil {
		return domain.CommitStatus{}, err
	}
	if r.ProjectID != projectID {
		return domain.CommitStatus{}, domain.ErrNotFound
	}
	tok, err := s.repositoryToken(ctx, r, s.API.StatusToken)
	if err != nil {
		return domain.CommitStatus{}, err
	}
	return s.API.CombinedStatus(ctx, tok, owner, name, sha)
}

// PullRequestCheck is GitHub's own view of a pull request before a merge nobody approved (KIN-291): Clean means
// nothing on it is failing, pending or missing; NotGreen that a check or a commit status is not green (commit
// statuses are not check runs, so CIStatus does not see them); Unknown that GitHub is still working it out; HasCI that
// the integration branch, which the pull request cannot change, has check runs on its tip or GitHub Actions workflows.
type PullRequestCheck struct {
	Clean, NotGreen, Unknown, HasCI bool
	// Conflict with the base; Blocked by a rule (a required review or check that has not passed); Behind its base where
	// the repository wants it up to date, or a Draft (KIN-436); Merged by somebody.
	Conflict, Blocked, Behind, Draft, Merged bool
	// Closed without a merge, or targeting another branch than the integration branch now (KIN-528).
	Closed, BaseChanged bool
}

// CheckPullRequest reads that view for the pull request while its head is HeadSHA (else domain.ErrHeadMoved).
func (s *GitHubService) CheckPullRequest(ctx context.Context, in MergeInput) (PullRequestCheck, error) {
	r, err := s.projectRepository(ctx, in.ProjectID, in.Repository)
	if err != nil {
		return PullRequestCheck{}, err
	}
	tok, err := s.RepositoryToken(ctx, in.ProjectID, in.Repository)
	if err != nil {
		return PullRequestCheck{}, err
	}
	pr, err := s.API.PullRequest(ctx, tok, r.Owner, r.Name, in.Number)
	if err != nil {
		return PullRequestCheck{}, err
	}
	if pr.Merged { // KIN-611: whatever its head is; MergedPullRequest tells who merged what
		return PullRequestCheck{Merged: true}, nil
	}
	if pr.HeadSHA != in.HeadSHA {
		return PullRequestCheck{}, fmt.Errorf("pull request #%d: %w", in.Number, domain.ErrHeadMoved)
	}
	out := PullRequestCheck{Clean: pr.MergeableState == "clean" || pr.MergeableState == "has_hooks",
		NotGreen: pr.MergeableState == "unstable", Unknown: pr.MergeableState == "unknown" || pr.MergeableState == "",
		Conflict: pr.MergeableState == "dirty",
		Blocked:  pr.MergeableState == "blocked", Behind: pr.MergeableState == "behind", Draft: pr.MergeableState == "draft"}
	base := r.IntegrationBranch
	if base == "" {
		base = domain.DefaultIntegrationBranch
	}
	out.Closed, out.BaseChanged = pr.State == "closed", pr.Base != "" && pr.Base != base
	_, total, err := s.API.CheckRuns(ctx, tok, r.Owner, r.Name, base)
	if err != nil {
		return PullRequestCheck{}, err
	}
	if out.HasCI = total > 0; !out.HasCI {
		// CI that runs on pull requests only leaves nothing on the branch: an agent could delete it in its own.
		if out.HasCI, err = s.API.HasWorkflows(ctx, tok, r.Owner, r.Name, base); err != nil {
			return PullRequestCheck{}, err
		}
	}
	return out, nil
}

// MergedPullRequest reads whether the pull request is merged on GitHub, by whom, at which head and into which branch
// (KIN-611). One call to GitHub.
func (s *GitHubService) MergedPullRequest(ctx context.Context, in MergeInput) (domain.PullRequestMerge, error) {
	r, err := s.projectRepository(ctx, in.ProjectID, in.Repository)
	if err != nil {
		return domain.PullRequestMerge{}, err
	}
	tok, err := s.RepositoryToken(ctx, in.ProjectID, in.Repository)
	if err != nil {
		return domain.PullRequestMerge{}, err
	}
	pr, err := s.API.PullRequest(ctx, tok, r.Owner, r.Name, in.Number)
	if err != nil {
		return domain.PullRequestMerge{}, err
	}
	base := r.IntegrationBranch
	if base == "" {
		base = domain.DefaultIntegrationBranch
	}
	return s.mergeOf(ctx, pr, base)
}

// mergeOf is the merge of a pull request that was read; not merged without a merge commit.
func (s *GitHubService) mergeOf(ctx context.Context, pr domain.PullRequestState, integration string) (domain.PullRequestMerge, error) {
	m := domain.PullRequestMerge{HeadSHA: pr.HeadSHA, Base: pr.Base, URL: pr.URL, Integration: integration}
	if !pr.Merged || pr.MergeCommitSHA == "" {
		return m, nil
	}
	m.Merged, m.Commit, m.By = true, pr.MergeCommitSHA, pr.MergedBy
	if !pr.MergedByBot {
		return m, nil
	}
	a, err := s.Store.GitHubApp(ctx)
	if err != nil {
		return domain.PullRequestMerge{}, fmt.Errorf("loading github app: %w", err)
	}
	m.ByPlatform = a.IsBot(pr.MergedBy)
	return m, nil
}

// mergedAlready is the result of a merge asked for a pull request that is merged: its commit when the platform's App
// merged it as asked (or GitHub does not say who did), else a *domain.MergedOnGitHub.
func (s *GitHubService) mergedAlready(ctx context.Context, pr domain.PullRequestState, in MergeInput, base string) (string, error) {
	m, err := s.mergeOf(ctx, pr, base)
	switch {
	case err != nil:
		return "", err
	case !m.Merged:
		return "", fmt.Errorf("pull request #%d is merged, but GitHub does not name the merge commit yet", in.Number)
	case m.HeadSHA == in.HeadSHA && m.Base == base && (m.ByPlatform || m.By == ""):
		return m.Commit, nil
	}
	return "", &domain.MergedOnGitHub{Merge: m}
}

// lasting reports a failed read that asking again does not mend.
func lasting(err error) bool {
	return errors.Is(err, domain.ErrGitHubPermissionMissing) || errors.Is(err, domain.ErrGitHubForbidden) ||
		errors.Is(err, domain.ErrGitHubNotFound)
}

// MergeInput asks to merge pull request Number of the project's Repository while its head is HeadSHA (KIN-37).
type MergeInput struct {
	ProjectID  string
	Repository string
	Number     int
	HeadSHA    string
}

// MergePullRequest merges a platform pull request into the repository's integration branch with a merge commit and
// returns the merge commit. It reads the pull request first and merges only when it is open, its head is a
// feature/ branch at HeadSHA (else domain.ErrHeadMoved) and its base is the integration branch, never main/master
// (domain.ErrProtectedBranch; another base is domain.ErrNotMergeable). A pull request the App already merged at HeadSHA
// returns its merge commit (an outbox redelivery), also when GitHub refused the merge because another one of the
// same pull request was faster (KIN-301); one that somebody else merged is a *domain.MergedOnGitHub (KIN-611).
func (s *GitHubService) MergePullRequest(ctx context.Context, in MergeInput) (string, error) {
	r, err := s.projectRepository(ctx, in.ProjectID, in.Repository)
	if err != nil {
		return "", err
	}
	base := r.IntegrationBranch
	if base == "" {
		base = domain.DefaultIntegrationBranch
	}
	if err := domain.GuardBranch(base); err != nil {
		return "", fmt.Errorf("integration branch %q: %w", base, err)
	}
	tok, err := s.RepositoryToken(ctx, in.ProjectID, in.Repository)
	if err != nil {
		return "", err
	}
	pr, err := s.API.PullRequest(ctx, tok, r.Owner, r.Name, in.Number)
	if err != nil {
		return "", err
	}
	switch {
	case pr.Merged:
		return s.mergedAlready(ctx, pr, in, base)
	case domain.IsProtectedBranch(pr.Base):
		return "", fmt.Errorf("pull request #%d into %q: %w", in.Number, pr.Base, domain.ErrProtectedBranch)
	case pr.HeadSHA != in.HeadSHA:
		return "", fmt.Errorf("pull request #%d is at %s, not %s: %w", in.Number, short(pr.HeadSHA), short(in.HeadSHA), domain.ErrHeadMoved)
	case pr.State != "open":
		return "", &domain.MergeRefusal{Reason: domain.MergeRefusedClosed, Message: fmt.Sprintf("pull request #%d is %s", in.Number, pr.State)}
	case pr.Base != base:
		return "", &domain.MergeRefusal{Reason: domain.MergeRefusedBaseChanged,
			Message: domain.BoundMergeMessage(fmt.Sprintf("pull request #%d targets %q, not the integration branch %q", in.Number, pr.Base, base))}
	case !strings.HasPrefix(pr.HeadRef, "feature/"):
		return "", fmt.Errorf("pull request #%d head %q is no feature branch: %w", in.Number, pr.HeadRef, domain.ErrNotMergeable)
	}
	sha, err := s.API.MergePullRequest(ctx, tok, r.Owner, r.Name, in.Number, in.HeadSHA, pr.Base)
	if errors.Is(err, domain.ErrNotMergeable) || errors.Is(err, domain.ErrHeadMoved) {
		now, rerr := s.API.PullRequest(ctx, tok, r.Owner, r.Name, in.Number)
		if rerr != nil {
			if lasting(rerr) {
				return "", err // nothing to read the pull request with any more: the refusal stands (KIN-528)
			}
			return "", rerr // not known to be refused: retried
		}
		if now.Merged {
			return s.mergedAlready(ctx, now, in, base)
		}
	}
	return sha, err
}

// releaseRepository is the project's repository with its integration branch and a token (KIN-292).
func (s *GitHubService) releaseRepository(ctx context.Context, projectID, repository string) (domain.Repository, string, domain.Secret, error) {
	r, err := s.projectRepository(ctx, projectID, repository)
	if err != nil {
		return r, "", domain.Secret{}, err
	}
	head := r.IntegrationBranch
	if head == "" {
		head = domain.DefaultIntegrationBranch
	}
	if err := domain.GuardBranch(head); err != nil {
		return r, "", domain.Secret{}, fmt.Errorf("integration branch %q: %w", head, err)
	}
	tok, err := s.RepositoryToken(ctx, projectID, repository)
	return r, head, tok, err
}

// Unreleased is what the project's repository has in its integration branch and not in main/master. The branches are
// the registry's and GitHub's; no caller names them.
func (s *GitHubService) Unreleased(ctx context.Context, projectID, repository string) (domain.Unreleased, error) {
	r, head, tok, err := s.releaseRepository(ctx, projectID, repository)
	if err != nil {
		return domain.Unreleased{}, err
	}
	return s.API.Unreleased(ctx, tok, r.Owner, r.Name, head)
}

// ReleaseInput is the release pull request's text; Base is what Unreleased returned.
type ReleaseInput struct {
	ProjectID, Repository, Base, Title, Body string
}

// SaveReleasePullRequest opens or updates the pull request of the integration branch into Base (main or master). It
// never merges: nothing in the platform can.
func (s *GitHubService) SaveReleasePullRequest(ctx context.Context, in ReleaseInput) (domain.PullRequestRef, error) {
	if !domain.IsProtectedBranch(in.Base) {
		return domain.PullRequestRef{}, fmt.Errorf("release pull request into %q: %w", in.Base, domain.ErrNotMergeable)
	}
	r, head, tok, err := s.releaseRepository(ctx, in.ProjectID, in.Repository)
	if err != nil {
		return domain.PullRequestRef{}, err
	}
	return s.API.SaveReleasePullRequest(ctx, tok, r.Owner, r.Name, domain.PullRequestInput{Base: in.Base, Head: head,
		Title: in.Title, Body: domain.SignReleaseText(in.Title, in.Body)})
}

// projectRepository returns the registered repository ("owner/name") of the project (domain.ErrNotFound otherwise).
func (s *GitHubService) projectRepository(ctx context.Context, projectID, repository string) (domain.Repository, error) {
	r, err := s.Store.RepositoryByFullName(ctx, repository)
	if err != nil {
		return r, err
	}
	if r.ProjectID != projectID {
		return domain.Repository{}, domain.ErrNotFound
	}
	return r, nil
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

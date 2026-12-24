package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	identityapp "github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	integrationshttp "github.com/tr1gl1de/kindevai/internal/integrations/adapters/httpapi"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/server"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// integrationsModule is the integrations context: credentials vault, YouTrack connection, project bindings and
// repository registry. Service is the port later adapters (KIN-27/28/30/39) read settings and credentials from.
type integrationsModule struct {
	Service *integrationsapp.Service
	GitHub  *integrationsapp.GitHubService // GitHub App (KIN-28): RepositoryToken for later adapters
	HTTP    server.Module
}

// newIntegrations wires the integrations context and registers its outbox handlers; call it before msg.start.
func newIntegrations(inst *bootstrap.Installation, msg *messagingModule, audit *auditModule, githubAPI string, logger *slog.Logger) *integrationsModule {
	repo := integrationsdb.New(inst.DB)
	svc := &integrationsapp.Service{
		Vault:          &integrationsapp.Vault{Store: repo, Cipher: inst.Box, Now: time.Now},
		Store:          repo,
		Projects:       integrationProjects{&projectsapp.Service{Repo: projectsdb.New(inst.DB)}},
		Tx:             db.Transactor{DB: inst.DB},
		Audit:          audit.Service,
		Outbox:         msg.Outbox,
		Health:         msg.Outbox.Health(),
		Probe:          &youtrack.Probe{},
		YouTrackLister: &youtrack.Client{},
		Now:            time.Now,
		NewID:          rand.Text,
		Logger:         logger,
	}
	msg.Outbox.Handle(integrationsapp.TopicYouTrackCheck, svc.HandleYouTrackCheck)
	msg.Outbox.Handle(integrationsapp.TopicYouTrackCandidateCheck, svc.HandleYouTrackCandidateCheck) // KIN-589
	msg.Outbox.Handle(integrationsapp.TopicYouTrackProjects, svc.HandleYouTrackProjects)             // KIN-321
	gh := &integrationsapp.GitHubService{
		Vault:    svc.Vault,
		Store:    repo,
		Projects: svc.Projects,
		Tx:       svc.Tx,
		Audit:    audit.Service,
		Outbox:   msg.Outbox,
		Inbox:    msg.Inbox,
		API:      &github.Client{BaseURL: githubAPI},
		Health:   msg.Outbox.Health(),
		Now:      time.Now,
		NewID:    rand.Text,
		Logger:   logger,
	}
	gh.Handlers = append(gh.Handlers, gh.CIAlerts) // KIN-60: CI outcomes become alerts
	svc.RepositoryAdded = gh.RepositoryAdded
	msg.Outbox.Handle(integrationsapp.TopicGitHubCheck, gh.HandleGitHubCheck)
	msg.Outbox.Handle(integrationsapp.TopicGitHubCandidateCheck, gh.HandleGitHubCandidateCheck) // KIN-613
	msg.Outbox.Handle(integrationsapp.TopicRepositorySync, gh.HandleRepositorySync)
	msg.Outbox.Handle(integrationsapp.TopicBranchCreate, gh.HandleBranchCreate) // KIN-308
	msg.Inbox.Handle(integrationsapp.TopicGitHubEvent, gh.HandleGitHubEvent)
	return &integrationsModule{Service: svc, GitHub: gh, HTTP: &integrationshttp.Handler{Service: svc, GitHub: gh, Logger: logger,
		// KIN-635: 600 a minute per address, far above GitHub's own pace.
		WebhookLimiter: ratelimit.New(ratelimit.Config{Burst: 600, Every: 100 * time.Millisecond, MaxKeys: 10_000}, time.Now)}}
}

// start ends overdue tests of new YouTrack (KIN-589) and GitHub (KIN-613) settings until ctx ends; the returned func
// stops it and waits.
func (m *integrationsModule) start(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { m.Service.RunCandidateExpiry(ctx) })
	wg.Go(func() { m.GitHub.RunCandidateExpiry(ctx) })
	return func() { cancel(); wg.Wait() }
}

// workflowRepositories implements the workflow context's port Projects.Repositories (KIN-21 plan validation) with
// the integrations repository registry: a project's repositories as "owner/name", workflow's ErrNotFound for an
// unknown project. The served workflow context uses it (newApprovals).
type workflowRepositories struct {
	projects *projectsapp.Service
	repos    *integrationsapp.Service
}

var _ workflowapp.Projects = workflowRepositories{}

func (w workflowRepositories) Repositories(ctx context.Context, projectID string) ([]string, error) {
	if _, err := w.projects.Lookup(ctx, projectID); errors.Is(err, projects.ErrNotFound) {
		return nil, workflow.ErrNotFound
	} else if err != nil {
		return nil, err
	}
	rs, err := w.repos.RepositoriesOf(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rs))
	for _, r := range rs {
		out = append(out, r.FullName())
	}
	return out, nil
}

var _ workflowapp.RepositoryCatalog = workflowRepositories{}

// RepositoryInfo describes the project's repositories, in the order of Repositories (KIN-325).
func (w workflowRepositories) RepositoryInfo(ctx context.Context, projectID string) ([]workflow.RepositoryInfo, error) {
	if _, err := w.projects.Lookup(ctx, projectID); errors.Is(err, projects.ErrNotFound) {
		return nil, workflow.ErrNotFound
	} else if err != nil {
		return nil, err
	}
	rs, err := w.repos.RepositoriesOf(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := make([]workflow.RepositoryInfo, 0, len(rs))
	for _, r := range rs {
		out = append(out, workflow.RepositoryInfo{Name: r.FullName(), Role: string(r.Role), Description: r.Description(), Main: r.Main,
			Public: r.GitHub.Public})
	}
	return out, nil
}

var _ workflowapp.TestCommands = workflowRepositories{}

// TestCommand is the registered repository's test command (KIN-35); "" for a repository the registry does not know.
func (w workflowRepositories) TestCommand(ctx context.Context, projectID, repository string) (string, error) {
	rs, err := w.repos.RepositoriesOf(ctx, projectID)
	if err != nil {
		return "", err
	}
	for _, r := range rs {
		if strings.EqualFold(r.FullName(), repository) {
			return r.TestCommand, nil
		}
	}
	return "", nil
}

// integrationProjects gives the integrations context the projects context's app API, translating its errors.
type integrationProjects struct{ svc *projectsapp.Service }

func (c integrationProjects) Lookup(ctx context.Context, id string) (integrationsapp.ProjectRef, error) {
	p, err := c.svc.Lookup(ctx, id)
	if errors.Is(err, projects.ErrNotFound) {
		return integrationsapp.ProjectRef{}, integrations.ErrNotFound
	}
	if err != nil {
		return integrationsapp.ProjectRef{}, err
	}
	return integrationsapp.ProjectRef{ID: p.ID, Name: string(p.Name)}, nil
}

// wirePasswordGuard rejects a YouTrack token equal to the saver's own password (KIN-388): identity's Argon2id hasher
// (shared concurrency cap) does the comparison, and every comparison is charged on limiters of its own with the
// sign-in limits (20 a minute per address, 10 per account).
func wirePasswordGuard(integ *integrationsModule, id *identityModule, inst *bootstrap.Installation) {
	perMinute := func(burst int) *ratelimit.Limiter {
		return ratelimit.New(ratelimit.Config{Burst: burst, Every: time.Minute, MaxKeys: 10_000}, time.Now)
	}
	integ.Service.Passwords = integrationsapp.LimitedPasswordMatcher{
		Next:    identityapp.PasswordMatcher{Users: identitydb.NewUserRepository(inst.DB), Passwords: id.Hasher},
		Account: perMinute(10),
		Client:  perMinute(20),
	}
}

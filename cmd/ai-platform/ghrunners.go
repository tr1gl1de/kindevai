package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"

	"time"

	ghrunnersgh "github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/github"
	ghrunnershttp "github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/httpapi"
	ghrunnersdb "github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/sqlite"
	ghrunnersapp "github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	ghrunners "github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// ghrunnersModule is the GitHub Actions runners context (KIN-214): its service, HTTP module and sync loop.
type ghrunnersModule struct {
	Service *ghrunnersapp.Service
	HTTP    *ghrunnershttp.Handler
}

// wireGHRunners wires the ghrunners context: the agents' workloads messages on the runner gateway (which makes
// runner.authorized grant "workloads"), the live sessions for just-in-time token and labels answers, the GitHub
// outbox workers and the Owner API. Call it before msg.start and before the gateway serves.
func wireGHRunners(inst *bootstrap.Installation, msg *messagingModule, audit *auditModule, integ *integrationsModule,
	hub *runnersapp.Hub, ch *runnersapp.Channel, gw *runnersgw.Handler, stepUp ghrunnershttp.StepUpFunc,
	logger *slog.Logger) *ghrunnersModule {
	var api ghrunnersgh.API
	if c, ok := integ.GitHub.API.(*github.Client); ok {
		api = c
	}
	svc := &ghrunnersapp.Service{
		Repo:     ghrunnersdb.New(inst.DB),
		Nodes:    ghrunnerNodes{repo: runnersdb.New(inst.DB), hub: hub},
		Commands: ch,
		Outbox:   msg.Outbox,
		Tx:       db.Transactor{DB: inst.DB},
		Audit:    audit.Service,
		Now:      time.Now,
		NewID:    rand.Text,
		Logger:   logger,
	}
	if api != nil {
		svc.GitHub = &ghrunnersgh.Adapter{API: api, Credentials: integ.GitHub.AppCredentials, Now: time.Now}
	} else {
		svc.GitHub = noGitHub{}
	}
	integ.GitHub.InstallationsRead = svc.SyncRepositories                                        // KIN-280: a tested App refreshes the repository list
	integ.GitHub.InstallationsChanged = svc.AppReplaced                                          // KIN-613
	integ.GitHub.RunnerRepositories = func(ctx context.Context) ([]integrations.AppUse, error) { // KIN-613
		served, err := svc.ServedRepositories(ctx)
		out := make([]integrations.AppUse, 0, len(served))
		for _, r := range served {
			out = append(out, integrations.AppUse{FullName: r.FullName, InstallationID: r.InstallationID, Runners: true})
		}
		return out, err
	}
	msg.Outbox.Handle(ghrunnersapp.TopicToken, svc.HandleToken)
	msg.Outbox.Handle(ghrunnersapp.TopicLabels, svc.HandleLabels)
	msg.Outbox.Handle(ghrunnersapp.TopicSync, svc.HandleSync)
	// A sync runs every 5 minutes: a lasting failure is one dead letter per cause, gone once a sync works (KIN-630).
	msg.Outbox.Coalesce(ghrunnersapp.TopicSync, ghrunnersapp.SyncCause)
	msg.Outbox.Handle(ghrunnersapp.TopicDeleteRunner, svc.HandleDeleteRunner)
	if gw.Messages == nil {
		gw.Messages = map[string]runnersgw.MessageFunc{}
	}
	gw.Messages = mergeMessages(gw.Messages, runnersgw.WorkloadsMessages(svc, logger))
	gw.Sessions = append(gw.Sessions, func(ctx context.Context, s runnersapp.Session) {
		detach := svc.Attach(s.RunnerID, s.ID, s.Send)
		<-ctx.Done()
		detach()
	})
	return &ghrunnersModule{Service: svc, HTTP: &ghrunnershttp.Handler{Service: svc, StepUp: stepUp, Logger: logger}}
}

// start runs the 5-minute GitHub sync scheduler until ctx ends; the returned stop waits for it.
func (m *ghrunnersModule) start(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); m.Service.RunSync(ctx) }()
	return func() { cancel(); <-done }
}

// ghrunnerNodes reads nodes from the runners context: approval, live link, Capabilities.Workloads and the hardware
// of its latest runner.metrics (KIN-209).
type ghrunnerNodes struct {
	repo *runnersdb.Repository
	hub  *runnersapp.Hub
}

func (n ghrunnerNodes) Node(ctx context.Context, id string) (ghrunnersapp.NodeInfo, error) {
	r, err := n.repo.Runner(ctx, id)
	if errors.Is(err, runners.ErrNotFound) {
		return ghrunnersapp.NodeInfo{}, ghrunners.ErrNotFound
	}
	if err != nil {
		return ghrunnersapp.NodeInfo{}, err
	}
	info := ghrunnersapp.NodeInfo{ID: id, Hostname: r.Metadata.Hostname, Approved: r.Status == runners.StatusApproved,
		Online: n.hub.Online(id)}
	tel, err := n.repo.Telemetry(ctx)
	if err != nil {
		return ghrunnersapp.NodeInfo{}, err
	}
	if c := tel[id].Capabilities; c != nil && c.Workloads != nil {
		info.Workloads, info.Modes = true, c.Workloads.Modes
	}
	m, err := n.repo.NodeMetrics(ctx, id)
	if err != nil {
		return ghrunnersapp.NodeInfo{}, err
	}
	if m != nil && m.Hardware != nil {
		info.Threads, info.MemoryBytes = m.Hardware.Threads, m.Hardware.MemoryBytes
	}
	return info, nil
}

// noGitHub stands in when the GitHub client is not the real one (tests, demo): every call is "not set up".
type noGitHub struct{}

func (noGitHub) App(context.Context) (int64, error) { return 0, ghrunnersapp.ErrGitHubNotSetUp }

func (noGitHub) Repositories(context.Context) ([]ghrunners.Repository, ghrunners.Suspensions, error) {
	return nil, nil, ghrunnersapp.ErrGitHubNotSetUp
}

func (noGitHub) Runners(context.Context, ghrunners.Repository) ([]ghrunnersapp.GitHubRunner, error) {
	return nil, ghrunnersapp.ErrGitHubNotSetUp
}

func (noGitHub) Token(context.Context, ghrunners.Repository, string) (string, time.Time, error) {
	return "", time.Time{}, ghrunnersapp.ErrGitHubNotSetUp
}

func (noGitHub) SetLabels(context.Context, ghrunners.Repository, int64, []string) error {
	return ghrunnersapp.ErrGitHubNotSetUp
}

func (noGitHub) RemoveLabels(context.Context, ghrunners.Repository, int64) error {
	return ghrunnersapp.ErrGitHubNotSetUp
}

func (noGitHub) DeleteRunner(context.Context, ghrunners.Repository, int64) error {
	return ghrunnersapp.ErrGitHubNotSetUp
}

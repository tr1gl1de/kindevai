package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"sync"
	"time"

	alertsevents "github.com/tr1gl1de/kindevai/internal/alerts/adapters/events"
	alertshttp "github.com/tr1gl1de/kindevai/internal/alerts/adapters/httpapi"
	alertsdb "github.com/tr1gl1de/kindevai/internal/alerts/adapters/sqlite"
	alertstg "github.com/tr1gl1de/kindevai/internal/alerts/adapters/telegram"
	alertsapp "github.com/tr1gl1de/kindevai/internal/alerts/app"
	alerts "github.com/tr1gl1de/kindevai/internal/alerts/domain"
	approvalsdb "github.com/tr1gl1de/kindevai/internal/approvals/adapters/sqlite"
	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	approvals "github.com/tr1gl1de/kindevai/internal/approvals/domain"
	ghrunnersapp "github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	identityapp "github.com/tr1gl1de/kindevai/internal/identity/app"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	networkapp "github.com/tr1gl1de/kindevai/internal/network/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	routingapp "github.com/tr1gl1de/kindevai/internal/routing/app"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	terminalapp "github.com/tr1gl1de/kindevai/internal/runners/terminal/app"
	"github.com/tr1gl1de/kindevai/internal/server"
	trackernotify "github.com/tr1gl1de/kindevai/internal/tracker/adapters/notify"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
	workflownotify "github.com/tr1gl1de/kindevai/internal/workflow/adapters/notify"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// newAlerts wires the Alert Center (KIN-40): the monitors' and approvals' outbox events become alerts and
// Telegram notifications; telegram.send delivers them with the Bot API at telegramAPI ("" = api.telegram.org).
// Call it before msg.start; dead messages that waited for these handlers are requeued by msg.start's caller.
func newAlerts(inst *bootstrap.Installation, msg *messagingModule, audit *auditModule, users identityapp.AccountRepository,
	telegramAPI string, logger *slog.Logger) server.Module {
	_, h := newAlertCenter(inst, msg, audit, users, telegramAPI, logger, time.Now, rand.Text)
	return h
}

// newAlertCenter is newAlerts on a given clock and ID source (the demo seed's, KIN-154); it also returns the service.
func newAlertCenter(inst *bootstrap.Installation, msg *messagingModule, audit *auditModule, users identityapp.AccountRepository,
	telegramAPI string, logger *slog.Logger, now func() time.Time, newID func() string) (*alertsapp.Service, server.Module) {
	projectsSvc := &projectsapp.Service{Repo: projectsdb.New(inst.DB), Users: userDirectory{users}}
	tgRepo := identitydb.NewTelegramRepository(inst.DB)
	docs := artifactDocs{repo: workflowdb.New(inst.DB), files: attachfs.Store{Root: inst.Dir.Join(ArtifactsDir)}}
	svc := &alertsapp.Service{
		Repo:      alertsdb.New(inst.DB),
		Projects:  alertProjects{projectsSvc},
		People:    alertPeople{users: users, telegram: tgRepo},
		Approvals: pendingApprovals{approvalsdb.New(inst.DB)},
		Tx:        db.Transactor{DB: inst.DB},
		Audit:     audit.Service,
		Outbox:    msg.Outbox,
		Notices:   alertsdb.New(inst.DB),                                                       // KIN-144 grouped task notifications
		Artifacts: docs,                                                                        // KIN-134 returned files sent as documents
		Names:     alertNames{runners: runnersdb.New(inst.DB), tasks: workflowdb.New(inst.DB)}, // KIN-179
		Now:       now,
		NewID:     newID,
	}
	wireAnalysisTasks(inst, msg, svc) // KIN-61
	ev := alertsevents.Handlers{Svc: svc}
	msg.Outbox.Handle(runnersapp.TopicRunnerUnreachable, ev.RunnerUnreachable)
	msg.Outbox.Handle(runnersapp.TopicRunnerRecovered, ev.RunnerRecovered)
	msg.Outbox.Handle(runnersapp.TopicStorageLevel, ev.StorageLevel)
	// KIN-60 sources.
	msg.Outbox.Handle(runnersapp.TopicStorageRecovered, ev.StorageRecovered)
	msg.Outbox.Handle(ghrunnersapp.TopicAlertRaised, ev.GHRunnerRaised)   // KIN-214
	msg.Outbox.Handle(ghrunnersapp.TopicAlertCleared, ev.GHRunnerCleared) // KIN-214
	msg.Outbox.Handle(networkapp.TopicEgressCheckFailed, ev.EgressCheckFailed)
	msg.Outbox.Handle(networkapp.TopicEgressCheckPassed, ev.EgressCheckPassed)
	msg.Outbox.Handle(integrationsapp.TopicCIFailed, ev.CIFailed)
	msg.Outbox.Handle(integrationsapp.TopicCIPassed, ev.CIPassed)
	msg.Outbox.Handle(alertsapp.TopicCircuitOpen, ev.CircuitOpen)
	msg.Outbox.Handle(alertsapp.TopicCircuitClosed, ev.CircuitClosed)
	msg.Outbox.Handle(workflowapp.TopicTaskBlocked, ev.TaskBlocked)
	msg.Outbox.Handle(workflowapp.TopicTaskUnblocked, ev.TaskUnblocked)
	msg.Outbox.Handle(runnersapp.TopicRunnerOutputFull, ev.RunnerOutputFull)           // KIN-59
	msg.Outbox.Handle(runnersapp.TopicRunnerOutputRecovered, ev.RunnerOutputRecovered) // KIN-59
	msg.Outbox.Handle(approvalsapp.TopicApprovalRequested, ev.ApprovalRequested)
	msg.Outbox.Handle(workflownotify.TopicTaskFinished, ev.TaskFinished)                      // KIN-62 (queued before KIN-144)
	msg.Outbox.Handle(workflownotify.TopicTaskEvent, ev.TaskEvent)                            // KIN-144
	msg.Outbox.Handle(routingapp.TopicCLIHeld, ev.CLIHeld)                                    // KIN-83
	msg.Outbox.Handle(routingapp.TopicCLIReady, ev.CLIReady)                                  // KIN-83
	msg.Outbox.Handle(integrationsapp.TopicYouTrackWriteFailed, ev.YouTrackWriteFailed)       // KIN-107
	msg.Outbox.Handle(integrationsapp.TopicYouTrackWritePublished, ev.YouTrackWritePublished) // KIN-107
	msg.Outbox.Handle(identityapp.TopicOwnerRecovered, ev.OwnerRecovered)                     // KIN-149
	msg.Outbox.Handle(runnersapp.TopicCLIUsageLimitHit, ev.CLIUsageLimitHit)                  // KIN-142
	msg.Outbox.Handle(runnersapp.TopicCLIUsageHigh, ev.CLIUsageLimitHit)                      // KIN-142 (optional notice)
	msg.Outbox.Handle(runnersapp.TopicCLIUsageReset, ev.CLIUsageReset)                        // KIN-142
	msg.Outbox.Handle(terminalapp.TopicTerminalOpened, ev.TerminalOpened)                     // KIN-139
	msg.Outbox.Handle(identityapp.TopicPasskeyCloneSuspected, ev.PasskeyCloneSuspected)       // KIN-150
	bot := alertBot{
		vault:    botTokenVault{&integrationsapp.Vault{Store: integrationsdb.New(inst.DB), Cipher: inst.Box, Now: time.Now}},
		settings: tgRepo,
	}
	sender := &alertstg.Sender{Bot: bot, Chats: alertPeople{users: users, telegram: tgRepo}, APIBase: telegramAPI, Logger: logger,
		Messages: alertsdb.New(inst.DB), // KIN-498 decision messages are edited when their request closes
		// Messages, edits and files go through the proxy the Owner saved, the one the poller uses.
		Transport: msg.telegram(inst, audit, logger).alertsTransport}
	msg.Outbox.Handle(alertsapp.TopicTelegramSend, sender.Deliver)
	msg.Outbox.Handle(alertsapp.TopicTelegramEditDecision, sender.EditDecision)
	// KIN-134: returned files, paced with the messages; a dead one gets a link into the app and an alert.
	msg.Outbox.Handle(alertsapp.TopicTelegramSendDocument,
		(&alertstg.DocumentSender{Sender: sender, Files: docs, Recipients: svc}).Deliver)
	msg.Outbox.OnDead(alertsapp.TopicTelegramSendDocument, svc.DocumentDead)
	return svc, &alertshttp.Handler{Service: svc, Logger: logger}
}

// alertsPublicURL gives the Alert Center the first --public-url origin for the "Open in browser" buttons (KIN-144).
func alertsPublicURL(alerts server.Module, publicURL string) {
	alerts.(*alertshttp.Handler).Service.PublicURL = taskLinkBase(publicURL)
}

// wireCardNotices tells people about a card's new blocker in Telegram (KIN-249): the tracker announces it through the
// outbox, the Alert Center groups it with the task notices and drops it when the blocker is already gone.
func wireCardNotices(trk *trackerapp.Service, msg *messagingModule, alerts server.Module) {
	svc := alerts.(*alertshttp.Handler).Service
	svc.Cards, trk.Notifier = trk, trackernotify.Notifier{Outbox: msg.Outbox}
	msg.Outbox.Handle(trackernotify.TopicCardBlocked, alertsevents.Handlers{Svc: svc}.CardBlocked)
}

// alertRetentionPause lets other writers in between alert retention batches.
const alertRetentionPause = 10 * time.Millisecond

// startAlertMonitors runs the integration circuit monitor and the retention of closed alerts (KIN-60), and the
// flusher of grouped task notifications (KIN-144) of the Alert Center alerts, until ctx ends; the returned stop
// waits for the loops.
func startAlertMonitors(ctx context.Context, inst *bootstrap.Installation, msg *messagingModule, alerts server.Module,
	logger *slog.Logger) (stop func()) {
	circuits := &alertsapp.CircuitMonitor{Health: msg.Outbox.Health(), Outbox: msg.Outbox, Now: time.Now, Logger: logger}
	retention := &alertsapp.Retention{Repo: alertsdb.New(inst.DB), Now: time.Now, Logger: logger, Pause: alertRetentionPause}
	notices := &alertsapp.NoticeFlusher{Svc: alerts.(*alertshttp.Handler).Service, Logger: logger}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { circuits.Run(ctx) })
	wg.Go(func() { retention.Run(ctx) })
	wg.Go(func() { notices.Run(ctx) })
	return func() { cancel(); wg.Wait() }
}

// alertNames names the runners (hostname) and tasks (title) of the alert list (KIN-179) with one batched query
// each (KIN-181); a removed one stays unnamed. Only the Owner's list asks for runner names (alerts app, KIN-14).
type alertNames struct {
	runners *runnersdb.Repository
	tasks   *workflowdb.Repository
}

func (n alertNames) RunnerNames(ctx context.Context, ids []string) (map[string]string, error) {
	return n.runners.Hostnames(ctx, ids)
}

func (n alertNames) TaskTitles(ctx context.Context, ids []string) (map[string]string, error) {
	return n.tasks.TaskTitles(ctx, ids)
}

// alertProjects gives the alerts context the projects context's app API.
type alertProjects struct{ svc *projectsapp.Service }

func (c alertProjects) Visible(ctx context.Context, p auth.Principal) ([]alertsapp.ProjectRef, error) {
	ps, err := c.svc.List(ctx, projects.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner})
	if err != nil {
		return nil, err
	}
	out := make([]alertsapp.ProjectRef, 0, len(ps))
	for _, v := range ps {
		out = append(out, alertsapp.ProjectRef{ID: v.Project.ID, Name: string(v.Project.Name), Role: v.MyRole})
	}
	return out, nil
}

func (c alertProjects) Name(ctx context.Context, id string) (string, error) {
	p, err := c.svc.Lookup(ctx, id)
	if errors.Is(err, projects.ErrNotFound) {
		return "", alerts.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return string(p.Name), nil
}

// system is the notifier reading memberships on behalf of the platform.
var system = projects.Actor{Login: "system", Owner: true}

func (c alertProjects) Members(ctx context.Context, id string) ([]string, error) {
	ms, err := c.svc.Members(ctx, system, id)
	if errors.Is(err, projects.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ms))
	for _, m := range ms {
		out = append(out, m.UserID)
	}
	return out, nil
}

// Admins lists the user ids of the project's admins.
func (c alertProjects) Admins(ctx context.Context, id string) ([]string, error) {
	ms, err := c.svc.Members(ctx, system, id)
	if errors.Is(err, projects.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range ms {
		if m.Role == alertsapp.RoleProjectAdmin {
			out = append(out, m.UserID)
		}
	}
	return out, nil
}

// alertPeople gives the notifier the Owners and the linked Telegram accounts of enabled users.
type alertPeople struct {
	users    identityapp.AccountRepository
	telegram *identitydb.TelegramRepository
}

func (c alertPeople) Owners(ctx context.Context) ([]string, error) {
	us, err := c.users.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, u := range us {
		if u.Role == identity.RoleOwner && !u.Disabled {
			out = append(out, u.ID)
		}
	}
	return out, nil
}

func (c alertPeople) TelegramChat(ctx context.Context, userID string) (int64, bool, error) {
	u, err := c.users.ByID(ctx, userID)
	if errors.Is(err, identity.ErrNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if u.Disabled {
		return 0, false, nil
	}
	id, err := c.telegram.IdentityByUser(ctx, userID)
	if errors.Is(err, identity.ErrNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id.TelegramID, true, nil // a private chat's id is the user's Telegram id
}

// ChatLinked reports whether the private chat (= Telegram user id) is linked to an enabled user (KIN-196).
func (c alertPeople) ChatLinked(ctx context.Context, chat int64) (bool, error) {
	id, err := c.telegram.IdentityByTelegramID(ctx, chat)
	if errors.Is(err, identity.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, linked, err := c.TelegramChat(ctx, id.UserID)
	return linked, err
}

// alertBot gives the Telegram sender the bot token (vault slot telegram.bot_token) and the Mini App links.
type alertBot struct {
	vault    botTokenVault
	settings *identitydb.TelegramRepository
}

func (b alertBot) Token(ctx context.Context) (string, error) {
	t, err := b.vault.BotToken(ctx)
	if errors.Is(err, identity.ErrNotFound) {
		return "", alertstg.ErrNotConfigured
	}
	return t, err
}

func (b alertBot) MiniAppLink(ctx context.Context, startParam string) (string, bool, error) {
	s, _, err := b.settings.Settings(ctx)
	if errors.Is(err, identity.ErrNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return s.LinkURL(startParam), true, nil
}

// pendingApprovals tells the notifier whether an approval still waits for a decision.
type pendingApprovals struct{ repo *approvalsdb.Repository }

func (p pendingApprovals) Pending(ctx context.Context, id string) (bool, error) {
	a, err := p.repo.Get(ctx, id)
	if errors.Is(err, approvals.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return a.State == approvals.StatePending, nil
}

// wireAnalysisTasks lets the Alert Center suggest analysis tasks (KIN-61): a confirmed suggestion enqueues
// youtrack.create_issue, whose handler creates the issue and stores it on the alert.
func wireAnalysisTasks(inst *bootstrap.Installation, msg *messagingModule, svc *alertsapp.Service) {
	repo := integrationsdb.New(inst.DB)
	conn := &integrationsapp.Service{Vault: &integrationsapp.Vault{Store: repo, Cipher: inst.Box, Now: time.Now}, Store: repo,
		Tx: db.Transactor{DB: inst.DB}}
	w := &integrationsapp.IssueWriter{Connection: conn, Client: &youtrack.Client{}, Outbox: msg.Outbox,
		OnCreated: func(ctx context.Context, key, issueID, issueURL string) error {
			if id, _, ok := alertsapp.ParseAnalysisKey(key); ok {
				return svc.AnalysisCreated(ctx, id, issueID, issueURL)
			}
			return nil // another context's issue
		},
		OnFailed: func(ctx context.Context, key, code string) error {
			if id, attempt, ok := alertsapp.ParseAnalysisKey(key); ok {
				return svc.AnalysisFailed(ctx, id, attempt, code)
			}
			return nil
		}}
	svc.Tracker = alertTracker{w}
	msg.Outbox.Handle(integrationsapp.TopicYouTrackCreateIssue, w.HandleCreateIssue)
}

// alertTracker gives the Alert Center the YouTrack issue writer.
type alertTracker struct{ w *integrationsapp.IssueWriter }

func (t alertTracker) Configured(ctx context.Context) (bool, error) { return t.w.Configured(ctx) }

func (t alertTracker) Binding(ctx context.Context, projectID string) (string, error) {
	return t.w.Binding(ctx, projectID)
}

func (t alertTracker) RequestIssue(ctx context.Context, r alertsapp.IssueRequest) error {
	return t.w.RequestIssue(ctx, integrationsapp.IssueRequest(r))
}

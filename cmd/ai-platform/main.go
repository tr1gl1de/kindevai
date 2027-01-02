// Command ai-platform is the AI Development Platform Control Plane.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	identitydomain "github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	chatops "github.com/tr1gl1de/kindevai/internal/operations/adapters/chat"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runnersdomain "github.com/tr1gl1de/kindevai/internal/runners/domain"
	"github.com/tr1gl1de/kindevai/internal/server"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/web"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

// routesServed is nil in production; tests set it to learn the routes each served Control Plane registers, by data
// directory (KIN-461).
var routesServed func(dataDir string, patterns []string)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Stderr, nil); err != nil {
		fmt.Fprintln(os.Stderr, "ai-platform:", err)
		os.Exit(1)
	}
}

const usage = `usage: ai-platform <command> [flags]

commands:
  serve     run the Control Plane (default 127.0.0.1:8080, data in ./data)
  health    check a running Control Plane (used by the Docker HEALTHCHECK)
  setup-token  print the one-time first-run setup token (needs access to the data directory)
  recover-owner  print a one-time link that sets a new Owner password (needs access to the data directory)
  export    write a consistent backup archive of the installation (works while serving)
  import    restore a backup archive into an empty data directory
  demo      seed a new, empty data directory with a fake demo dataset and serve it (default data/demo)
  version   print the version
`

// run executes a subcommand. ready, if non-nil, receives the bound address once serving.
func run(ctx context.Context, args []string, stdout, stderr io.Writer, ready chan<- net.Addr) error {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return errors.New("missing command")
	}
	switch args[0] {
	case "serve":
		return serve(ctx, args[1:], stderr, ready)
	case "setup-token":
		return setupToken(args[1:], stdout, stderr)
	case "health":
		return health(ctx, args[1:], stderr)
	case "recover-owner":
		return recoverOwnerCmd(ctx, args[1:], stdout, stderr)
	case "export":
		return exportCmd(ctx, args[1:], stdout, stderr)
	case "import":
		return importCmd(ctx, args[1:], stdout, stderr)
	case "demo":
		return demoCmd(ctx, args[1:], stdout, stderr, ready)
	case "version":
		fmt.Fprintln(stdout, version)
		return nil
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return nil
	default:
		fmt.Fprint(stderr, usage)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func serve(ctx context.Context, args []string, stderr io.Writer, ready chan<- net.Addr) error {
	fset := flag.NewFlagSet("serve", flag.ContinueOnError)
	fset.SetOutput(stderr)
	addr := fset.String("addr", "127.0.0.1:8080", "listen address")
	dataDir := fset.String("data-dir", defaultDataDir(), "data directory (SQLite, keys, artifacts); created if missing")
	keyFile := fset.String("key-file", "", "encryption key file (default <data-dir>/secrets/master.key)")
	proxies := fset.String("trusted-proxies", os.Getenv("KINDEV_TRUSTED_PROXIES"),
		"comma-separated CIDRs of reverse proxies whose X-Forwarded-* headers are trusted (e.g. 127.0.0.1/32,::1/128 for "+
			"one on this host); default none")
	plainPeers := fset.String("runner-plain-ws-peers", os.Getenv("KINDEV_RUNNER_PLAIN_WS_PEERS"),
		"comma-separated CIDRs treated as this host for plain ws:// runner connections besides loopback "+
			"(e.g. the Docker network when the port is published on 127.0.0.1 only); remote runners need wss://")
	publicURL := fset.String("public-url", os.Getenv("KINDEV_PUBLIC_URL"),
		"comma-separated public origins of the Control Plane (e.g. https://kindevai.example.com); when set, runner "+
			"connections for any other host are refused")
	githubAPI := fset.String("github-api-url", envOr("KINDEV_GITHUB_API_URL", github.DefaultBaseURL),
		"GitHub REST API base URL (GitHub Enterprise Server: https://<host>/api/v3)")
	retFlags := addRetentionFlags(fset, os.Getenv)  // KIN-52
	attFlags := addAttachmentFlags(fset, os.Getenv) // KIN-123
	artFlags := addArtifactFlags(fset, os.Getenv)   // KIN-131
	usageNotice := fset.Bool("cli-usage-high-notice", os.Getenv("KINDEV_CLI_USAGE_HIGH_NOTICE") == "true",
		"also notify the Owner (info alert) when a runner's AI CLI uses 90% or more of a limit window (KIN-142); "+
			"the limit-hit alert is always on")
	liveThinking := fset.String("live-thinking", envOr("KINDEV_LIVE_THINKING", "true"),
		"show what the agent of a running attempt thinks (KIN-371): live only, kept in memory until the attempt ends; false: "+
			"runners neither send it nor ask the AI CLIs for it")
	liveAnswer := fset.String("live-answer", envOr("KINDEV_LIVE_ANSWER", "true"),
		"show a task chat answer while the AI CLI writes it (KIN-420), apart from the thinking: live only, kept in memory "+
			"while the turn runs; false: the answer shows when it is complete")
	termFlags := addTerminalFlags(fset, os.Getenv) // KIN-139
	backupsKeep := fset.String("pre-migration-backups", envOr("KINDEV_PRE_MIGRATION_BACKUPS", "3"),
		"database backups taken before pending migrations to keep in <data-dir>/backups (KIN-230); 0 takes none")
	slotCeilingEnv, slotCeilingErr := slotCeilingFromEnv()
	slotCeiling := fset.Int("runner-slot-ceiling", slotCeilingEnv,
		"ceiling of parallel workflow steps per runner (KIN-537): the Owner's per-runner limit and the scheduler never "+
			"exceed it; 1..64, default 6")
	demoPace := fset.Duration("demo-pace", defaultDemoPace,
		"demo mode only (KIN-169): the pause of each phase the in-process demo runner plays")
	if err := fset.Parse(args); err != nil {
		return err
	}
	if slotCeilingErr != nil {
		return slotCeilingErr
	}
	if err := runnersdomain.ValidateParallelCeiling(*slotCeiling); err != nil {
		src := "--runner-slot-ceiling"
		if os.Getenv("KINDEV_RUNNER_SLOT_CEILING") != "" && *slotCeiling == slotCeilingEnv {
			src = "KINDEV_RUNNER_SLOT_CEILING"
		}
		return fmt.Errorf("%s %d: must be 1..%d", src, *slotCeiling, runnersdomain.MaxParallelSteps)
	}
	if *demoPace < 0 || *demoPace > maxDemoPace {
		return fmt.Errorf("--demo-pace: must be 0..%s", maxDemoPace)
	}
	showThinking, err := strconv.ParseBool(*liveThinking)
	if err != nil {
		return errors.New("--live-thinking (KINDEV_LIVE_THINKING): must be true or false")
	}
	showAnswers, err := strconv.ParseBool(*liveAnswer)
	if err != nil {
		return errors.New("--live-answer (KINDEV_LIVE_ANSWER): must be true or false")
	}
	retention, err := retFlags.policy()
	if err != nil {
		return err
	}
	keepBackups, err := preMigrationBackups(*backupsKeep)
	if err != nil {
		return err
	}
	if err := termFlags.validate(); err != nil {
		return err
	}
	attLimits, err := attFlags.limits()
	if err != nil {
		return err
	}
	artCfg, err := artFlags.config()
	if err != nil {
		return err
	}
	audiences, err := parseAudiences(*publicURL)
	if err != nil {
		return err
	}
	passkeyRP, err := identitydomain.NewRelyingParty(*publicURL) // KIN-147: RP ID and origins only from --public-url
	if err != nil {
		return err
	}
	ghURL, err := integrations.NewBaseURL(*githubAPI)
	if err != nil {
		return fmt.Errorf("--github-api-url: %w", err)
	}
	trusted, err := httpx.ParseTrustedProxies(*proxies)
	if err != nil {
		return err
	}
	localPeers, err := httpx.ParseTrustedProxies(*plainPeers)
	if err != nil {
		return fmt.Errorf("runner-plain-ws-peers: %w", err)
	}
	logger := slog.New(slog.NewTextHandler(stderr, nil))

	if keepBackups < 0 {
		logger.Warn("pre-migration database backups are disabled (--pre-migration-backups 0)")
	}
	inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: *dataDir, KeyFile: *keyFile, PreMigrationBackups: keepBackups})
	if err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	}
	if inst.PreMigrationBackup != "" {
		logger.Info("database backed up before applying migrations", "path", inst.PreMigrationBackup)
	}
	if inst.PreMigrationBackupWarning != nil {
		logger.Warn("pre-migration backups", "err", inst.PreMigrationBackupWarning)
	}
	defer func() {
		if cerr := inst.Close(); cerr != nil {
			logger.Error("closing installation", "err", cerr)
		}
	}()
	demo, err := checkDemoMarker(inst.Dir.Path(), inst.ID) // KIN-154
	if err != nil {
		return err
	}
	if err := checkDemoServe(demo, *addr, *publicURL, *proxies); err != nil { // KIN-197: before anything starts
		return err
	}
	if demo != nil {
		logger.Warn(demoDescription(demo))
	}
	if inst.Fresh {
		logger.Info("new installation created", "data_dir", inst.Dir.Path(), "installation_id", inst.ID)
	} else {
		logger.Info("installation loaded", "data_dir", inst.Dir.Path(), "installation_id", inst.ID)
	}

	audit := newAudit(inst, logger)
	msg := newMessaging(inst, logger)
	identity, err := newIdentity(ctx, inst, audit, msg.Outbox, logger)
	if err != nil {
		return err
	}
	identity.Telegram.PublicOrigin = taskLinkBase(*publicURL) // KIN-148 Telegram Login returns to the first origin
	identity.SetupGuide.PublicURL = taskLinkBase(*publicURL)  // KIN-162: the Telegram Mini App address
	passkeysHTTP := newPasskeys(inst, identity, audit, passkeyRP, logger)
	identity.Modules = append(identity.Modules, passkeysHTTP) // KIN-147
	hub := runnersapp.NewHub()
	tel := newTelemetry(inst, msg, logger)
	tel.SlotCeiling = *slotCeiling // KIN-537
	projectModules, projectsSvc := newProjects(inst, identity, audit, hub, tel, logger)
	modules := append(identity.Modules, projectModules...)
	integ := newIntegrations(inst, msg, audit, ghURL, logger)
	wirePasswordGuard(integ, identity, inst) // KIN-388
	intake := newYouTrackIntake(inst, msg, integ, identity, logger)
	apv := newApprovals(inst, msg, audit, integ, logger)
	modules = append(modules, msg.HTTP, audit.HTTP, integ.HTTP, intake.HTTP, apv.HTTP, apv.Tasks)
	orchHTTP, orchSvc := newOrchestrator(inst.DB, projectsSvc, audit, logger) // KIN-531 project chat
	modules = append(modules, orchHTTP)
	apv.Workflow.Chat = orchestratorFinishPoster{orchSvc}                         // KIN-541 finish summaries into the project chat
	trk := newTracker(inst, identity, audit, logger)                              // KIN-241 local tracker (wired to the workflow below, KIN-242)
	modules = append(modules, trk.HTTP, wireTrackerImport(trk, inst, msg, integ)) // KIN-252 import of YouTrack issues
	integ.Service.Trackers = integrationTrackers{trk.Service}                     // KIN-248: the intake follows the project's tracker
	tgAPI := telegramAPIBase(inst.Dir.Path())
	alerts := newAlerts(inst, msg, audit, identity.Users, tgAPI, logger) // KIN-40
	alertsPublicURL(alerts, *publicURL)                                  // KIN-144 "Open in browser"
	modules = append(modules, alerts)
	wireCardNotices(trk.Service, msg, alerts)                      // KIN-249 a card's new blocker in Telegram
	stepUp := newStepUp(inst, msg, audit, identity, tgAPI, logger) // KIN-137
	stepUp.HTTP.RP = passkeyRP                                     // KIN-152: passkey step-up uses the same RP
	passkeysHTTP.Service.StepUp = stepUp.Service                   // KIN-171: a step-up grant re-authenticates registration
	passkeysHTTP.StepUp = stepUp.HTTP                              // KIN-177: Mini App passkey removal asks for step-up
	// … and the Owner's Telegram update mode and proxy, guarded by the same step-up.
	modules = append(modules, stepUp.HTTP, stepUp.Connection)
	apv.HTTP.StepUp = stepUp.HTTP.RequireStepUp                                                     // KIN-291 loosening the agents' autonomy
	wireProjectStepUp(modules, stepUp.HTTP.RequireStepUp)                                           // KIN-384 letting members start agents
	wireGitHubManifest(inst, msg, integ, stepUp.HTTP.RequireStepUp, ghURL, *publicURL, demo != nil) // KIN-280 one-click GitHub App
	// KIN-199: the Owner's post-recovery review of what was created, revoked through each context.
	modules = append(modules, newSecurityReview(audit, identity, modules, apv.Workflow, stepUp.HTTP.RequireStepUp, logger))
	modules = append(modules, newInsights(inst, tel, logger, demoClockFor(demo))) // KIN-158 Overview dashboard
	gateway := newRunnerGateway(inst, hub, tel, localPeers, audiences, logger)
	channel := newRunnerChannel(inst, apv.Workflow, retention, logger)
	attachRunnerChannel(gateway, channel)
	// KIN-59: stored runner output in the Storage Overview, "output storage full" alerts.
	reportOutputStorage(inst, msg, tel, channel, retention)
	wireExecution(apv.Workflow, channel, gateway, tel, hub, logger) // KIN-23 scheduler, leases, reconciliation
	wireAttemptLog(apv.Workflow, inst)                              // KIN-25 attempt events in the task UI
	// KIN-371/420: what the agents think and the chat answers while they are written, live only, each with its flag.
	wireThoughts(apv.Workflow, gateway, channel, logger, showThinking, showAnswers)
	wireRunnerRelease(modules, apv.Workflow)                                                                                 // KIN-63 disable/revoke end the runner's attempts
	netSvc, netHTTP := newNetwork(inst, audit, integ, channel, stepUp.HTTP.RequireStepUp, logger)                            // KIN-30 network profiles
	netSvc.Outbox = msg.Outbox                                                                                               // KIN-60 egress check alerts
	wireReadAccess(inst, integ, netSvc, apv.Workflow, channel)                                                               // KIN-329 reading a project's other repositories
	attachCheckoutSource(channel, integ.GitHub, runnerReads(inst))                                                           // KIN-29 worktree base + repository token
	attachScopeCheck(channel, apv.Approvals, apv.Workflow)                                                                   // KIN-51 changed files vs the approved scope
	startOrchestratorRuns := wireOrchestratorRuns(inst.DB, identity.Users, orchSvc, orchHTTP, apv.Workflow, channel, logger) // KIN-539 the orchestrator's runs
	wireOrchestratorAnswers(gateway, orchHTTP.Runs, logger)                                                                  // KIN-700 the reply while it is written
	wirePlanner(apv.Workflow, inst, msg, integ)                                                                              // KIN-34 planner runs and their context package
	files, err := wireAttachments(apv.Workflow, inst, attLimits, channel, logger)                                            // KIN-123/124 plan chat attachments
	if err != nil {
		return err
	}
	modules = append(modules, files)
	wireSessionPurge(apv.Workflow, inst, channel)        // KIN-239 finished tasks' CLI sessions on the runners
	wireCardAttachments(trk.Service, apv.Workflow, inst) // KIN-250 card attachments through the plan chat's rules
	// The files of the orchestrator's chat messages, through the same rules and the same delivery to runners.
	wireOrchestratorAttachments(orchSvc, orchHTTP.Runs, apv.Workflow, inst, files)
	// KIN-133 artifact share links at /s/{token}.
	if err := wireShares(apv.Workflow, inst, identity.Users, apv.Tasks, artCfg.Shares, *publicURL); err != nil {
		return err
	}
	// KIN-498: an agent's decision request answered from its Telegram message (signed option buttons).
	if err := wireDecisionButtons(inst, msg, apv.Workflow, alerts, stepUp, logger); err != nil {
		return err
	}

	wireArtifacts(apv.Workflow, inst, artCfg, channel, files, tel)       // KIN-131 agent artifacts
	wirePublishing(apv.Workflow, inst, msg, integ.GitHub)                // KIN-36 push, change set, pull request into dev
	wireCI(apv.Workflow, apv.Gate, msg, integ.GitHub)                    // KIN-37 CI fix loop, policy-gated merge into dev
	tracker := wireWriteBack(apv.Workflow, inst, msg, integ, *publicURL) // KIN-38 YouTrack write-back and KB sections
	intake.planWith(apv.Workflow)                                        // KIN-85 intake tasks auto-planned (per project)
	attachNetwork(gateway, netSvc, logger)
	wireStrictEgress(apv.Workflow, netSvc) // KIN-31 strict steps only on verified runners, KIN-289 egress address check
	// KIN-154: no outbound GitHub calls in demo mode; KIN-169: the in-process demo runner plays live mock runs.
	demoGH, err := wireDemoMode(ctx, demo, apv.Workflow)
	if err != nil {
		return err
	}
	wireDemoWriteBack(demo, apv.Workflow) // KIN-195: the write-back goes to the demo's YouTrack, a no-op
	// KIN-242: write-back and planner context routed by the issue's provider; Run with agent, auto-run column.
	modules = append(modules, wireTrackerWorkflow(trk, apv.Workflow, logger))
	wireSampleTask(identity.SetupGuide, trk, workflowdb.New(inst.DB), apv.Workflow, apv.Approvals) // KIN-282 the setup guide's first task
	modules = append(modules, netHTTP)
	routingSvc, routingHTTP := newRouting(inst, audit, apv.Workflow, logger) // KIN-33 CLI switches, role bindings, routing
	modules = append(modules, routingHTTP)
	queues := newAgentQueues(inst.DB, apv.Workflow, tel, hub, logger)                                                             // KIN-243 agent queues
	blockers := wireBlockers(inst.DB, trk, apv, runnerDirectory{tel: tel, online: hub.Online})                                    // KIN-244 blockers
	modules = append(modules, queues, blockers, newYouTrackBoards(inst, msg, integ, trk, apv.Workflow, intake, tel.CLIs, logger)) // KIN-378 the boards of YouTrack projects
	wireOrchestratorTracker(orchHTTP.Runs, orchSvc, trk, integ)                                                                   // KIN-650 the chat sees and changes the tracker
	wireOrchestratorTools(orchHTTP.Runs, channel, runnerCommands(inst), *publicURL, logger)                                       // KIN-654 the runs' panel tools
	agentTools := &workflowapp.AgentTools{Runs: apv.Workflow}
	wireAgentTools(agentTools, apv.Workflow, channel, runnerCommands(inst), strictReaches(netSvc), *publicURL, logger)                    // KIN-655
	wireReportTools(files.Signer, channel, runnerCommands(inst), strictReaches(netSvc), apv.Workflow.ReportOfAttempt, *publicURL, logger) // KIN-701
	runActors := orchestratorActors{shareAccounts{identity.Users}}
	// KIN-142 CLI usage limits: snapshots, refresh, routing preference and hold, limit alerts.
	cliUsage := wireCLIUsage(inst, msg, audit, tel, channel, routingSvc, apv.Workflow, modules, *usageNotice)
	maint, err := newMaintenance(ctx, inst, audit, apv.Workflow, logger) // KIN-41 maintenance mode
	if err != nil {
		return err
	}
	modules = append(modules, maint)
	// KIN-644: MCP tokens and the panel's MCP server at /mcp.
	extensions := append(panelExtensions(trk, integ), chatops.New(orchHTTP.Runs, logger, time.Now).Extensions()...) // KIN-702 the project chat
	extensions = append(extensions, saveDocumentTool(apv.Workflow))                                                 // KIN-701 a report's own tool
	modules = append(modules, newMCP(inst, identity, audit, projectsSvc, apv.Workflow, extensions,
		stepUp.HTTP.RequireStepUp, func() bool { return maint.Service.Mode().Enabled }, *publicURL, logger,
		runToolSubject(orchestratorToolSubject(orchHTTP.Runs), agentToolSubject(agentTools, runActors),
			reportToolSubject(files.Signer, apv.Workflow, runActors)))...)
	term, err := newTerminal(ctx, inst, msg, audit, gateway, stepUp.HTTP.RequireStepUp, termFlags, audiences, logger) // KIN-139/140
	if err != nil {
		return err
	}
	wireMirrors(inst, audit, hub, channel, gateway, stepUp.HTTP.RequireStepUp, modules, logger) // KIN-168 mirror sizes and prune
	wireCLIInstalls(inst, audit, hub, channel, tel, gateway, modules, logger)                   // KIN-290 install Claude Code / Codex from the panel (after wireMirrors: its step-up)
	wireAgentUpdates(inst, audit, channel, tel, stepUp.HTTP.RequireStepUp, modules, logger)     // KIN-232 update agents from the panel
	if err := wireRunnerInstall(modules, *publicURL, version); err != nil {                     // KIN-266 the install command of Add runner
		return err
	}
	prov, err := newProvisioning(ctx, inst, audit, stepUp.HTTP.RequireStepUp, modules, *publicURL, logger) // KIN-210 SSH provisioning
	if err != nil {
		return err
	}
	ghr := wireGHRunners(inst, msg, audit, integ, hub, channel, gateway, stepUp.HTTP.RequireStepUp, logger) // KIN-214
	modules = append(modules, term.HTTP, gateway, prov, ghr.HTTP)
	wireSettingsStepUp(modules, stepUp.HTTP) // KIN-452 the remaining security settings

	defer msg.start(ctx)() // deferred after inst.Close, so the dispatchers stop before the database closes
	if demo == nil {
		defer intake.start(ctx)() // the YouTrack poller stops first
		defer integ.start(ctx)()
	}
	defer startTelemetry(ctx, tel, inst.Dir.Path())()
	defer startCLIUsage(ctx, cliUsage)()                       // KIN-142 usage alerts resolved after the reset
	defer startAlertMonitors(ctx, inst, msg, alerts, logger)() // KIN-60, KIN-144
	defer stepUp.start(ctx)()                                  // KIN-137 Telegram step-up answers
	defer term.start(ctx, logger)()                            // KIN-139 terminal limits, recording retention
	defer startOrchestratorRuns(ctx)()                         // KIN-539, only now: it places runs through the whole workflow
	if demo == nil {
		// KIN-592: actions left accepted.
		defer startOrchestratorRecovery(ctx, orchSvc, identity.Users, apv.Workflow.Pause, orchestratorRecoveryEvery, orchestratorRecoveryRetry, logger)()
		defer startScheduler(ctx, apv.Workflow, DefaultSchedulerInterval, logger)()
		defer startCIReconciler(ctx, apv.Workflow, ciReconcileEvery, logger)() // KIN-37
		defer ghr.start(ctx)()                                                 // KIN-214 GitHub runners sync
		defer startRetention(ctx, inst, apv.Workflow, retention, logger)()     // KIN-52
		logKeptAttachments(ctx, apv.Workflow, logger)                          // KIN-297
		defer startAttachmentSweep(ctx, attachmentSweepEvery, logger, apv.Workflow.SweepAttachments, trk.Service.SweepAttachments,
			orchSvc.SweepAttachments, apv.Workflow.SweepSessions, recheckOnly(tracker.Recheck), apv.Workflow.SweepDecisions)() // KIN-123, KIN-250, KIN-239, KIN-477 (tracker actions awaiting a merge), KIN-480 (expired decision requests)
		defer startArtifactSweep(ctx, apv.Workflow, artifactSweepEvery, logger)() // KIN-131
	} else { // KIN-154: the demo dataset stays as seeded, whatever the date (KIN-253); its online runners stay online
		wireDemoReadModels(demo, apv.Workflow, queues, blockers) // KIN-247: … and the queue and blockers read it so
		defer keepDemoRunnersOnline(ctx, tel, demo.OnlineRunners, logger)()
		defer startDemoRunner(ctx, demo, apv.Workflow, demoGH, *demoPace, logger)()
		defer startDemoTerminal(ctx, demo, term.broker)() // KIN-183: a simulated shell, never a process
	}

	assets, built := web.Assets()
	if !built {
		logger.Warn("web UI not built into this binary; serving placeholder page")
	}
	srv := &http.Server{
		Handler: server.New(server.Options{
			Version: version, Demo: demo != nil, Assets: assets, Logger: logger, Modules: modules, Routes: routeRecorder(inst.Dir.Path()),
			Middleware: func(h http.Handler) http.Handler {
				return trusted.Middleware(httpx.PublicOrigins(audiences).Middleware(identity.Middleware(maint.ReadOnly(h))))
			},
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
	srv.RegisterOnShutdown(hub.Shutdown) // hijacked runner WebSockets are not closed by srv.Shutdown itself
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", *addr)
	if err != nil {
		return fmt.Errorf("listening on %s: %w", *addr, err)
	}
	if err := checkDemoListener(demo, ln.Addr()); err != nil {
		_ = ln.Close()
		return err
	}
	logger.Info("control plane listening", "addr", ln.Addr().String(), "version", version)
	if ready != nil {
		ready <- ln.Addr()
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	var lostErr error
	select {
	case err := <-errc:
		return fmt.Errorf("serving: %w", err)
	case <-ctx.Done():
	case <-inst.Lost(): // KIN-41: another instance owns the database now; stop writing to it
		logger.Error("instance record lost: another Control Plane instance may be using this database; stopping")
		lostErr = bootstrap.ErrInstanceActive
	}
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutting down: %w", err)
	}
	// Runner WebSockets are hijacked, so Shutdown does not wait for them; the hub already sent them "going away".
	if err := gateway.Wait(shutdownCtx); err != nil {
		logger.Warn("runner connections still open at shutdown", "count", gateway.Live())
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serving: %w", err)
	}
	return lostErr
}

// health exits non-zero unless the Control Plane answers 200 on its health endpoint.
func health(ctx context.Context, args []string, stderr io.Writer) error {
	fset := flag.NewFlagSet("health", flag.ContinueOnError)
	fset.SetOutput(stderr)
	url := fset.String("url", "http://127.0.0.1:8080/api/health", "health endpoint")
	timeout := fset.Duration("timeout", 3*time.Second, "request timeout")
	if err := fset.Parse(args); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, *url, nil)
	if err != nil {
		return fmt.Errorf("health: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("health: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health: status %d", resp.StatusCode)
	}
	return nil
}

// setupToken prints the current setup token. Reading the data directory is the trusted local channel, so this
// works on the host (`ai-platform setup-token`) and in the distroless container (`docker compose exec cp
// ai-platform setup-token`), which has no shell or cat.
func setupToken(args []string, stdout, stderr io.Writer) error {
	fset := flag.NewFlagSet("setup-token", flag.ContinueOnError)
	fset.SetOutput(stderr)
	dataDir := fset.String("data-dir", defaultDataDir(), "data directory")
	if err := fset.Parse(args); err != nil {
		return err
	}
	b, err := os.ReadFile(filepath.Join(*dataDir, "secrets", "setup-token"))
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New("no setup token: setup is completed, or the Control Plane has not started yet")
	}
	if err != nil {
		return fmt.Errorf("reading setup token: %w", err)
	}
	_, err = fmt.Fprintln(stdout, strings.TrimSpace(string(b)))
	return err
}

// defaultDataDir is /data inside the container image, ./data elsewhere.
func defaultDataDir() string {
	if v := os.Getenv("KINDEV_DATA_DIR"); v != "" {
		return v
	}
	return "./data"
}

// envOr returns the environment variable, or def when it is unset or empty.
func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// slotCeilingFromEnv returns KINDEV_RUNNER_SLOT_CEILING as an integer, the default when it is unset, and an error naming it when it is set
// but not a number (an empty value counts as set: a typo must not silently become the default).
func slotCeilingFromEnv() (int, error) {
	const name, def = "KINDEV_RUNNER_SLOT_CEILING", runnersdomain.DefaultParallelSteps
	v, ok := os.LookupEnv(name)
	if !ok {
		return def, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return def, fmt.Errorf("%s=%q: must be a whole number 1..%d", name, v, runnersdomain.MaxParallelSteps)
	}
	return n, nil
}

// routeRecorder is the server.Options.Routes hook for the data directory dir, nil unless a test asked for it.
func routeRecorder(dir string) func([]string) {
	if routesServed == nil {
		return nil
	}
	return func(patterns []string) { routesServed(dir, patterns) }
}

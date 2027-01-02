package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	audithttp "github.com/tr1gl1de/kindevai/internal/audit/adapters/httpapi"
	auditdb "github.com/tr1gl1de/kindevai/internal/audit/adapters/sqlite"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/tokenfile"
	"github.com/tr1gl1de/kindevai/internal/identity/app"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	messaginghttp "github.com/tr1gl1de/kindevai/internal/platform/messaging/httpapi"
	"github.com/tr1gl1de/kindevai/internal/platform/password"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	projectshttp "github.com/tr1gl1de/kindevai/internal/projects/adapters/httpapi"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	runnershttp "github.com/tr1gl1de/kindevai/internal/runners/adapters/httpapi"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	"github.com/tr1gl1de/kindevai/internal/server"
	trackerdb "github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
)

// messagingModule is the durable outbox/inbox. Bounded contexts register their handlers on Outbox/Inbox while
// being wired, before start runs the dispatchers.
type messagingModule struct {
	Outbox *messaging.Outbox
	Inbox  *messaging.Inbox
	HTTP   server.Module
	logger *slog.Logger

	tgOnce sync.Once
	tg     *telegramRuntime // the Telegram connection setting and transport, see telegram
}

func newMessaging(inst *bootstrap.Installation, logger *slog.Logger) *messagingModule {
	return newMessagingWorkers(inst, logger, 0)
}

// newMessagingWorkers is newMessaging with workers concurrent outbox deliveries (0: the default). The demo seed
// delivers one at a time (KIN-189): handlers draw IDs from one deterministic sequence, so concurrent deliveries
// would hand them out in a different order on every seed.
func newMessagingWorkers(inst *bootstrap.Installation, logger *slog.Logger, workers int) *messagingModule {
	cfg := messaging.Config{Logger: logger, Workers: workers,
		// KIN-134: a returned file (≤ 50 MiB) uploaded to Telegram needs more than the default 30 s on a slow uplink.
		TopicTimeouts: topicTimeouts()}
	m := &messagingModule{Outbox: messaging.NewOutbox(inst.DB, cfg), Inbox: messaging.NewInbox(inst.DB, cfg), logger: logger}
	m.HTTP = &messaginghttp.Handler{Outbox: m.Outbox, Inbox: m.Inbox, Logger: logger}
	return m
}

// start runs the dispatchers until ctx ends; the returned stop cancels them and waits, so call it before the
// database closes.
func (m *messagingModule) start(ctx context.Context) (stop func()) {
	// Messages that went dead only because their handler did not exist yet (e.g. alerts emitted before KIN-40)
	// are delivered now that every handler is registered.
	if n, err := m.Outbox.RetryUnhandled(ctx); err != nil {
		m.logger.Error("requeueing unhandled outbox messages", "err", err)
	} else if n > 0 {
		m.logger.Info("requeued outbox messages whose handler now exists", "count", n)
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { _ = m.Outbox.Run(ctx) })
	wg.Go(func() { _ = m.Inbox.Run(ctx) })
	return func() { cancel(); wg.Wait() }
}

// auditModule is the append-only audit log. Other contexts record through Service inside their own transactions.
type auditModule struct {
	Service *auditapp.Service
	HTTP    server.Module
}

func newAudit(inst *bootstrap.Installation, logger *slog.Logger) *auditModule {
	svc := &auditapp.Service{Repo: auditdb.New(inst.DB), Now: time.Now, Names: newAuditNames(inst.DB)} // KIN-204
	return &auditModule{Service: svc, HTTP: &audithttp.Handler{Service: svc, Logger: logger}}
}

// identityModule is the wired identity bounded context.
type identityModule struct {
	Modules    []server.Module
	Middleware func(http.Handler) http.Handler
	Users      app.AccountRepository    // for other contexts, via the adapters below
	Hasher     *password.Hasher         // shared so the Argon2id concurrency cap is global
	Telegram   *app.TelegramService     // Mini App sign-in; also links Telegram on invitation acceptance
	Auth       *httpapi.AuthHandler     // its sign-in rate limiters also guard step-up password re-entry (KIN-137)
	Methods    *httpapi.MethodsHandler  // the login page's methods; passkeys plug in after the RP is known (KIN-150)
	Outbox     app.Outbox               // alerts raised by identity (Owner recovery, suspected passkey clone)
	Accounts   *httpapi.AccountsHandler // step-up is attached by newStepUp (KIN-170 first password)
	// TelegramHTTP gets step-up from newStepUp (KIN-173 website link without a password).
	TelegramHTTP *httpapi.TelegramHandler
	SetupGuide   *app.SetupGuideService   // main gives it the --public-url origin (KIN-162)
	Sessions     *httpapi.SessionsHandler // KIN-176 active sessions; step-up is attached by newStepUp
	Recovery     *httpapi.RecoveryHandler // KIN-443: newPasskeys attaches passkey enrolment on recovery
}

// newIdentity wires the identity bounded context and prepares setup mode.
func newIdentity(ctx context.Context, inst *bootstrap.Installation, audit *auditModule, outbox app.Outbox,
	logger *slog.Logger) (*identityModule, error) {
	hasher := password.New(password.DefaultParams)
	tokenPath := filepath.Join(inst.Dir.Path(), "secrets", "setup-token")
	setup := &app.SetupService{
		Repo:    sqlite.NewSetupRepository(inst.DB),
		Hasher:  hasher,
		Channel: tokenfile.New(tokenPath),
		Audit:   audit.Service,
		Now:     time.Now,
		Rand:    rand.Reader,
		NewID:   rand.Text,
		Logger:  logger,
	}
	required, err := setup.Prepare(ctx)
	if err != nil {
		return nil, fmt.Errorf("setup: %w", err)
	}
	if required {
		// The token itself is never logged; the operator reads it from the 0600 file on the host/container.
		logger.Warn("setup required: open the dashboard and enter the one-time setup token",
			"token_file", tokenPath, "show_with", "ai-platform setup-token", "valid_for", "1h, renewed when expired")
	}
	perMinute := func(burst int) *ratelimit.Limiter {
		return ratelimit.New(ratelimit.Config{Burst: burst, Every: time.Minute, MaxKeys: 10_000}, time.Now)
	}
	status := ratelimit.New(ratelimit.Config{Burst: 30, Every: time.Second, MaxKeys: 10_000}, time.Now)
	authn := &httpapi.AuthHandler{
		Service: &app.AuthService{
			Users:     sqlite.NewUserRepository(inst.DB),
			Sessions:  sqlite.NewSessionRepository(inst.DB),
			Passwords: hasher,
			Tx:        db.Transactor{DB: inst.DB},
			Audit:     audit.Service,
			Now:       time.Now,
			Rand:      rand.Reader,
			Logger:    logger,
		},
		IPLimiter:    perMinute(20),
		LoginLimiter: perMinute(10),
		Logger:       logger,
	}
	accounts := &httpapi.AccountsHandler{
		Service: &app.AccountsService{
			Accounts: sqlite.NewUserRepository(inst.DB),
			Sessions: sqlite.NewSessionRepository(inst.DB),
			Tx:       db.Transactor{DB: inst.DB},
			Audit:    audit.Service,
			Hasher:   hasher,
			Rand:     rand.Reader,
			Now:      time.Now,
			NewID:    rand.Text,
			Guard:    signInGuard(inst.DB), // KIN-151: the password is removed only while another method remains
			// KIN-440: a password change or removal revokes the user's step-up grants.
			GrantRevoker: sqlite.NewStepUpRepository(inst.DB),
		},
		Limiter: perMinute(10),
		Logger:  logger,
	}
	telegram := &app.TelegramService{
		Repo:     sqlite.NewTelegramRepository(inst.DB),
		Vault:    botTokenVault{&integrationsapp.Vault{Store: integrationsdb.New(inst.DB), Cipher: inst.Box, Now: time.Now}},
		Users:    sqlite.NewUserRepository(inst.DB),
		Sessions: sqlite.NewSessionRepository(inst.DB),
		Tx:       db.Transactor{DB: inst.DB},
		Audit:    audit.Service,
		Now:      time.Now,
		Rand:     rand.Reader,
		NewID:    rand.Text,
		Logger:   logger,
		Guard:    signInGuard(inst.DB), // KIN-147: passkeys count as a sign-in method on unlink
		// KIN-148 Telegram Login on the website; PublicOrigin is set from --public-url in main.
		WebLogins: sqlite.NewTelegramRepository(inst.DB),
		Passwords: hasher,
		// KIN-440: linking or unlinking Telegram revokes the user's step-up grants.
		GrantRevoker: sqlite.NewStepUpRepository(inst.DB),
	}
	methods := &httpapi.MethodsHandler{Telegram: telegram, Logger: logger}
	telegramHTTP := &httpapi.TelegramHandler{Service: telegram, Limiter: perMinute(20), WebLimiter: perMinute(20),
		AccountLimiter: perMinute(10), Logger: logger}
	sessions := &httpapi.SessionsHandler{Service: &app.SessionsService{Sessions: sqlite.NewSessionRepository(inst.DB),
		Users: sqlite.NewUserRepository(inst.DB), Tx: db.Transactor{DB: inst.DB}, Audit: audit.Service, Now: time.Now},
		Logger: logger}
	guide := &app.SetupGuideService{Store: sqlite.NewSetupGuideStore(inst.DB), Tx: db.Transactor{DB: inst.DB},
		Audit: audit.Service, Now: time.Now, Repositories: guideRepository{integrationsdb.New(inst.DB)}, // KIN-146, KIN-162
		Trackers: trackerdb.New(inst.DB)} // KIN-268
	recovery := &httpapi.RecoveryHandler{Service: newRecoveryService(inst.DB, audit.Service, hasher, outbox), // KIN-149
		Limiter: perMinute(10), Logger: logger}
	return &identityModule{
		SetupGuide: guide,
		Recovery:   recovery,
		Modules: []server.Module{
			&httpapi.SetupHandler{Service: setup, Limiter: perMinute(10), StatusLimiter: status, Logger: logger},
			authn,
			accounts,
			telegramHTTP,
			methods,
			sessions,
			&httpapi.SetupGuideHandler{Service: guide, Logger: logger}, // KIN-146
			recovery,
		},
		Telegram:     telegram,
		Auth:         authn,
		Methods:      methods,
		Outbox:       outbox,
		Accounts:     accounts,
		TelegramHTTP: telegramHTTP,
		Sessions:     sessions,
		Middleware:   authn.Middleware,
		Users:        sqlite.NewUserRepository(inst.DB),
		Hasher:       hasher,
	}, nil
}

// newRecoveryService is Owner access recovery (KIN-149), shared by the server (completing a link) and the
// `recover-owner` command (issuing one). Passkeys (KIN-147), step-up grants (KIN-137) and the Telegram link
// (KIN-196) plug in here.
func newRecoveryService(d *sql.DB, audit app.AuditLog, hasher app.PasswordHashVerifier, outbox app.Outbox) *app.RecoveryService {
	return &app.RecoveryService{
		Recoveries: sqlite.NewRecoveryRepository(d),
		Accounts:   sqlite.NewUserRepository(d),
		Sessions:   sqlite.NewSessionRepository(d),
		Hasher:     hasher,
		Outbox:     outbox,
		Tx:         db.Transactor{DB: d},
		Audit:      audit,
		Rand:       rand.Reader,
		Now:        time.Now,
		NewID:      rand.Text,
		Passkeys:   recoveryPasskeys{sqlite.NewPasskeyRepository(d)}, // KIN-147
		StepUp:     sqlite.NewStepUpRepository(d),                    // KIN-137 grants and challenges
		Telegram:   sqlite.NewTelegramRepository(d),                  // KIN-196: the link is shown and removed
	}
}

// newProjects wires the projects bounded context, the identity invitations that grant its memberships and the
// runners context, whose runners are granted projects.
func newProjects(inst *bootstrap.Installation, id *identityModule, audit *auditModule, hub *runnersapp.Hub,
	tel *runnersapp.Telemetry, logger *slog.Logger) ([]server.Module, *projectsapp.Service) {
	users := id.Users
	svc := &projectsapp.Service{
		Repo:  projectsdb.New(inst.DB),
		Users: userDirectory{users},
		Tx:    db.Transactor{DB: inst.DB},
		Audit: audit.Service,
		Now:   time.Now,
		NewID: rand.Text,
	}
	invitations := &httpapi.InvitationsHandler{
		Service: &app.InvitationsService{
			Invitations: sqlite.NewInvitationRepository(inst.DB),
			Accounts:    users,
			Projects:    projectCatalog{svc},
			Tx:          db.Transactor{DB: inst.DB},
			Audit:       audit.Service,
			Hasher:      id.Hasher,
			Rand:        rand.Reader,
			Now:         time.Now,
			NewID:       rand.Text,
			Logger:      logger,
			Telegram:    id.Telegram,
		},
		Limiter:  ratelimit.New(ratelimit.Config{Burst: 10, Every: time.Minute, MaxKeys: 10_000}, time.Now),
		Logger:   logger,
		Telegram: id.Telegram,
	}
	runnerMgmt := &runnershttp.Handler{
		Service: &runnersapp.Service{
			Repo:        runnersdb.New(inst.DB),
			Projects:    runnerProjects{svc},
			Tx:          db.Transactor{DB: inst.DB},
			Audit:       audit.Service,
			Rand:        rand.Reader,
			Now:         time.Now,
			NewID:       rand.Text,
			Logger:      logger,
			Sessions:    hub,             // disable/revoke close the runner's live gateway connection
			SlotCeiling: tel.SlotCeiling, // KIN-537
		},
		Limiter:   ratelimit.New(ratelimit.Config{Burst: 10, Every: time.Minute, MaxKeys: 10_000}, time.Now),
		Logger:    logger,
		Telemetry: tel,         // KIN-20: runner liveness/capabilities and GET /api/storage/overview
		Metrics:   tel.Metrics, // KIN-209: GET /api/runners/{id}/metrics
		CLIs:      tel.CLIs,    // KIN-281: RunnerView.clis
		Version:   version,     // KIN-231: runner agents are compared with this release
	}
	return []server.Module{&projectshttp.Handler{Service: svc, Logger: logger}, invitations, runnerMgmt}, svc
}

// runnerProjects gives the runners context the projects context's app API, translating its errors.
type runnerProjects struct{ svc *projectsapp.Service }

func (c runnerProjects) Lookup(ctx context.Context, id string) (runnersapp.ProjectRef, error) {
	p, err := c.svc.Lookup(ctx, id)
	if errors.Is(err, projects.ErrNotFound) {
		return runnersapp.ProjectRef{}, runners.ErrNotFound
	}
	if err != nil {
		return runnersapp.ProjectRef{}, err
	}
	return runnersapp.ProjectRef{ID: p.ID, Name: string(p.Name)}, nil
}

// projectCatalog gives identity's invitations the projects context's app API, translating its errors.
type projectCatalog struct{ svc *projectsapp.Service }

func (c projectCatalog) Lookup(ctx context.Context, id string) (app.ProjectRef, error) {
	p, err := c.svc.Lookup(ctx, id)
	if errors.Is(err, projects.ErrNotFound) {
		return app.ProjectRef{}, identity.ErrNotFound
	}
	if err != nil {
		return app.ProjectRef{}, err
	}
	return app.ProjectRef{ID: p.ID, Name: string(p.Name)}, nil
}

func (c projectCatalog) ValidateRole(role string) error {
	var ve *projects.ValidationError
	if err := c.svc.ValidateRole(role); errors.As(err, &ve) {
		return &identity.ValidationError{Field: ve.Field, Code: ve.Code}
	} else if err != nil {
		return err
	}
	return nil
}

func (c projectCatalog) Grant(ctx context.Context, projectID, userID, role string) error {
	err := c.svc.Grant(ctx, projectID, userID, role)
	if errors.Is(err, projects.ErrNotFound) {
		return identity.ErrNotFound
	}
	return err
}

// userDirectory lets the projects context resolve accounts through the identity context's port, so it never
// reads identity's tables itself.
type userDirectory struct{ users app.UserRepository }

func (d userDirectory) ByLogin(ctx context.Context, login string) (projectsapp.UserRef, error) {
	l, err := identity.NewLogin(login)
	if err != nil {
		return projectsapp.UserRef{}, projects.ErrUserNotFound
	}
	u, err := d.users.ByLogin(ctx, l)
	if errors.Is(err, identity.ErrNotFound) {
		return projectsapp.UserRef{}, projects.ErrUserNotFound
	}
	if err != nil {
		return projectsapp.UserRef{}, err
	}
	return userRef(u), nil
}

func userRef(u identity.User) projectsapp.UserRef {
	return projectsapp.UserRef{ID: u.ID, Login: string(u.Login), Owner: u.Role == identity.RoleOwner, Disabled: u.Disabled}
}

func (d userDirectory) ByIDs(ctx context.Context, ids []string) (map[string]projectsapp.UserRef, error) {
	out := make(map[string]projectsapp.UserRef, len(ids))
	for _, id := range ids {
		u, err := d.users.ByID(ctx, id)
		if errors.Is(err, identity.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[id] = userRef(u)
	}
	return out, nil
}

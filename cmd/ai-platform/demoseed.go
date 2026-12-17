package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	mrand "math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	alertsapp "github.com/tr1gl1de/kindevai/internal/alerts/app"
	alerts "github.com/tr1gl1de/kindevai/internal/alerts/domain"
	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	approvals "github.com/tr1gl1de/kindevai/internal/approvals/domain"
	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/identity/adapters/tokenfile"
	identityapp "github.com/tr1gl1de/kindevai/internal/identity/app"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	networkdb "github.com/tr1gl1de/kindevai/internal/network/adapters/sqlite"
	network "github.com/tr1gl1de/kindevai/internal/network/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/password"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The demo dataset (KIN-154). Everything goes through the contexts' app services on the real SQLite schema, so it
// always follows the migrations: the Owner signs up through setup, runners enroll with a token, tasks are planned
// by a planner attempt, implemented, reviewed and published by attempts of a runner the seed plays, and pull
// requests, CI and merges go through the outbox to an in-process fake GitHub. The clock is fixed and IDs are
// derived from a counter, so two seeds with the same "now" produce the same dataset.

// demoClock is the seed's settable clock.
type demoClock struct {
	mu sync.Mutex
	at time.Time
}

func (c *demoClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *demoClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = t
}

func (c *demoClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// demoIDs makes IDs shaped like crypto/rand.Text (26 base32 characters) from a counter.
type demoIDs struct {
	mu sync.Mutex
	n  int
}

func (g *demoIDs) Next() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.n++
	sum := sha256.Sum256(fmt.Appendf(nil, "kindevai-demo/%d", g.n))
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:])[:26]
}

// demoSHA is a stable fake git commit id.
func demoSHA(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:20])
}

// demoPool offers the scheduler the runners the seed plays right now.
type demoPool struct{ ids []string }

func (p *demoPool) Candidates(context.Context, string) ([]workflowapp.Candidate, error) {
	out := make([]workflowapp.Candidate, 0, len(p.ids))
	for _, id := range p.ids {
		out = append(out, workflowapp.Candidate{ID: id, Tools: []string{"git", "claude", "codex"}, DiskHeavyAllowed: true})
	}
	return out, nil
}

// demoRouter routes like a typical installation: Claude plans and implements, Codex reviews.
type demoRouter struct{}

func (demoRouter) Route(_ context.Context, _, role, _ string) (workflowapp.AgentRoute, error) {
	switch role {
	case workflowapp.RolePlanner:
		return workflowapp.AgentRoute{Chain: []workflow.AgentChoice{{Agent: "claude", Model: "opus"}}}, nil
	case workflow.StepRoleReviewer:
		return workflowapp.AgentRoute{Chain: []workflow.AgentChoice{{Agent: "codex", Model: "gpt-5-codex"}}}, nil
	}
	return workflowapp.AgentRoute{Chain: []workflow.AgentChoice{{Agent: "claude", Model: "sonnet"}}}, nil
}

// demoDispatcher keeps the assignments the scheduler sends; the seed plays them.
type demoDispatcher struct {
	mu   sync.Mutex
	sent []demoAssign
}

type demoAssign struct {
	Runner string
	workflowapp.Assignment
}

func (d *demoDispatcher) Assign(_ context.Context, runnerID string, a workflowapp.Assignment) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sent = append(d.sent, demoAssign{Runner: runnerID, Assignment: a})
	return nil
}

func (d *demoDispatcher) Cancel(context.Context, string, string, int64, string) error { return nil }

func (d *demoDispatcher) take() []demoAssign {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.sent
	d.sent = nil
	return out
}

// demoIssues gives the planner the "YouTrack issue" text of the seeded tasks (no YouTrack is configured).
type demoIssues map[string]string

func (m demoIssues) IssueContext(_ context.Context, _ string, issue workflow.IssueRef) (workflow.PlanningContext, error) {
	return workflow.PlanningContext{IssueText: m[issue.Key]}, nil
}

// demoProject is a fake customer project.
type demoProject struct {
	Slug, Name string
	Repos      []demoRepo
	Members    []demoMember
}

type demoRepo struct{ Owner, Name, Test, Role, Description string }

type demoMember struct{ Login, Role string }

var demoProjects = []demoProject{
	{Slug: "acme-payments", Name: "Acme Payments", Repos: []demoRepo{
		{"acme-payments", "payments-api", "go test ./...", "backend", "Orders, refunds and the payment providers"}, {"acme-payments", "checkout-web", "npm test", "frontend", "The checkout pages"}},
		Members: []demoMember{{"anna.k", string(projects.RoleProjectAdmin)}, {"ivan.p", string(projects.RoleMember)}}},
	{Slug: "atlas-mobile", Name: "Atlas Mobile", Repos: []demoRepo{{"atlas-mobile", "atlas-app", "npm test", "mobile", "The iOS and Android app"}},
		Members: []demoMember{{"li.wei", string(projects.RoleProjectAdmin)}, {"ivan.p", string(projects.RoleMember)}}},
	{Slug: "nimbus-data", Name: "Nimbus Data", Repos: []demoRepo{{"nimbus-data", "ingest-pipeline", "pytest -q", "service", "Loads partner data into the warehouse"}},
		Members: []demoMember{{"sofia.m", string(projects.RoleProjectAdmin)}}},
}

// demoRunner is a fake runner machine.
type demoRunner struct {
	Host, OS, Arch string
	WSL            bool
	State          string // online, offline, pending
	Tools          []runners.Tool
	Total, Avail   int64 // workspaces volume, bytes (none for the offline machine: an old report would read as stale)
	Terminal       bool  // the operator allowed the admin terminal (KIN-183: the demo answers it with a simulated shell)
	Mirrors        bool  // measures its space consumers, mirrors included (KIN-168)
	CIWorkloads    bool  // started with --ci-workloads: runs GitHub runners in every Docker mode (KIN-221)
	Usage          []demoCLIUsage
}

// demoCLIUsage is a CLI's subscription limits on a demo runner (KIN-143): how full each window is and how long until
// it resets, counted from the moment the runner reports. No window is used up, so the demo never holds a CLI.
type demoCLIUsage struct {
	CLI, Account, Status, Source string
	Windows                      []demoWindow
}

type demoWindow struct {
	Kind     string
	Percent  float64
	ResetsIn time.Duration
	Minutes  int
}

// demoUsage is what runner id reports about its CLIs at now (observed age ago).
func demoUsage(id string, r demoRunner, now time.Time, age time.Duration) ([]runners.UsageSnapshot, error) {
	out := make([]runners.UsageSnapshot, 0, len(r.Usage))
	for _, u := range r.Usage {
		ws := make([]runners.UsageWindow, 0, len(u.Windows))
		for _, w := range u.Windows {
			at := now.Add(w.ResetsIn)
			ws = append(ws, runners.UsageWindow{Kind: w.Kind, UsedPercent: w.Percent, ResetsAt: &at, WindowMinutes: w.Minutes})
		}
		sn, err := runners.NewUsageSnapshot(id, u.CLI, u.Account, ws, u.Status, u.Source, int64(age/time.Second), now)
		if err != nil {
			return nil, err
		}
		out = append(out, sn)
	}
	return out, nil
}

// demoOnlineHosts lists the runners the served demo keeps online, in demoInfo.OnlineRunners order.
func demoOnlineHosts() []demoRunner {
	var out []demoRunner
	for _, r := range demoRunners {
		if r.State == "online" {
			out = append(out, r)
		}
	}
	return out
}

const (
	fiveHours = 300
	week      = 7 * 24 * 60
)

const gib = int64(1) << 30

var demoRunners = []demoRunner{
	{Host: "build-01", OS: "linux", Arch: "amd64", State: "online", Total: 512 * gib, Avail: 341 * gib, Terminal: true,
		Mirrors: true, CIWorkloads: true,
		Tools: []runners.Tool{{Name: "claude", Version: "2.0.14"}, {Name: "codex", Version: "0.46.0"}, {Name: "git", Version: "2.47.1"},
			{Name: "docker", Version: "27.3.1"}}, // KIN-218: the Servers pages show Docker
		Usage: []demoCLIUsage{
			{CLI: "claude", Status: "allowed", Source: "stream", Windows: []demoWindow{
				{"five_hour", 42, 2*time.Hour + 14*time.Minute, fiveHours},
				{"seven_day", 63, 3*day + 5*time.Hour, week},
				{"seven_day_opus", 18, 3*day + 5*time.Hour, week}}},
			{CLI: "codex", Account: "pro", Status: "allowed", Source: "rollout", Windows: []demoWindow{
				{"primary", 27, 3*time.Hour + 10*time.Minute, fiveHours},
				{"secondary", 55, 4*day + 2*time.Hour, week}}},
		}},
	{Host: "anna-macbook", OS: "darwin", Arch: "arm64", State: "online", Total: 1000 * gib, Avail: 88 * gib, Mirrors: true,
		Tools: []runners.Tool{{Name: "claude", Version: "2.0.14"}, {Name: "codex", Version: "0.46.0"}, {Name: "git", Version: "2.46.0"}},
		Usage: []demoCLIUsage{
			{CLI: "claude", Status: "allowed_warning", Source: "stream", Windows: []demoWindow{
				{"five_hour", 86, 47 * time.Minute, fiveHours},
				{"seven_day", 91, day + 6*time.Hour, week},
				{"seven_day_opus", 96, day + 6*time.Hour, week}}},
			{CLI: "codex", Account: "plus", Status: "allowed", Source: "rollout", Windows: []demoWindow{
				{"primary", 12, 4*time.Hour + 32*time.Minute, fiveHours},
				{"secondary", 34, 5 * day, week}}},
		}},
	{Host: "win-ws-07", OS: "linux", Arch: "amd64", WSL: true, State: "offline", CIWorkloads: true,
		Tools: []runners.Tool{{Name: "claude", Version: "2.0.9"}, {Name: "git", Version: "2.43.0"}},
		Usage: []demoCLIUsage{{CLI: "claude", Status: "allowed", Source: "stream", Windows: []demoWindow{
			{"five_hour", 35, 3 * time.Hour, fiveHours}, {"seven_day", 58, 2 * day, week}}}}},
	{Host: "gpu-lab-02", OS: "linux", Arch: "amd64", State: "pending"},
}

// demoStep is a step of a seeded plan.
type demoStep struct {
	Key, Title, Repo string
	Scope, Files     []string
	DependsOn        []string
}

// demoTask is a seeded task and how far its story goes.
type demoTask struct {
	Project, Issue, Title, Text string
	Ago                         time.Duration // when it was created, before the seed's now
	Risk                        string
	Summary                     string
	Steps                       []demoStep
	End                         string // see the demoEnd* constants
	ReviewRounds                int    // reviews that request changes before the approval
	TestFailures                int    // implementer attempts whose tests fail
	Card                        bool   // the agent's task of the board's card of the same title (KIN-247)
	Chat                        bool   // a plan discussion with an attachment
	CIPending                   bool   // demoEndVerifying: CI has not reported yet
	Runner                      string // the host that does the work; "" = one of the online ones
	Files                       bool   // the implementer returns sample artifacts (KIN-183: the Files panel)
}

// How far a seeded task's story goes.
const (
	demoEndCompleted = "completed"
	demoEndFailed    = "failed"
	demoEndCancelled = "cancelled"
	demoEndBlocked   = "blocked"   // the merge into dev is refused
	demoEndVerifying = "verifying" // pull request open, CI running (or waiting for integrate_dev)
	demoEndApproval  = "approval"  // plan waits for the Owner's approval
	demoEndRunning   = "running"   // first step done, the next one claimed
	demoEndWorking   = "working"   // the first step's first attempt is running
	demoEndOffline   = "offline"   // the runner went offline with the work branch
	demoEndReady     = "ready"
	demoEndAnalyzing = "analyzing"
	demoEndCreated   = "created"
)

const day = 24 * time.Hour

var demoTasks = []demoTask{
	{Project: "acme-payments", Issue: "ACME-142", Title: "Fix rounding in VAT invoice export", Ago: 29 * day, Risk: "L1",
		Text:    "Invoices with several VAT rates are off by one cent in the CSV export. Round per line, not per invoice.",
		Summary: "Round VAT per invoice line with banker's rounding and cover the mixed-rate case.",
		Steps: []demoStep{{Key: "vat", Title: "Round VAT per line in the invoice exporter", Repo: "acme-payments/payments-api",
			Scope: []string{"internal/invoice"}, Files: []string{"internal/invoice/export.go", "internal/invoice/export_test.go"}}},
		End: demoEndCompleted},
	{Project: "acme-payments", Issue: "ACME-147", Title: "Add idempotency keys to payment webhooks", Ago: 27 * day, Risk: "L1",
		Text:    "Providers retry webhooks; a retried payment.succeeded must not credit the merchant twice.",
		Summary: "Store the provider's event id with a unique index and skip events already processed.",
		Steps: []demoStep{{Key: "idempotency", Title: "Deduplicate webhook events by provider event id", Repo: "acme-payments/payments-api",
			Scope: []string{"internal/webhooks", "migrations"}, Files: []string{"internal/webhooks/handler.go",
				"internal/webhooks/handler_test.go", "migrations/0042_webhook_events.sql"}}},
		End: demoEndCompleted, ReviewRounds: 1},
	{Project: "atlas-mobile", Issue: "ATLAS-88", Title: "Offline mode for the trip itinerary screen", Ago: 25 * day, Risk: "L1",
		Text:    "Travellers lose the itinerary in airplane mode. Cache the last itinerary and show when it was synced.",
		Summary: "Cache the itinerary locally, then show the cached copy with its sync time when offline.",
		Steps: []demoStep{
			{Key: "cache", Title: "Persist the itinerary in local storage", Repo: "atlas-mobile/atlas-app",
				Scope: []string{"src/itinerary"}, Files: []string{"src/itinerary/cache.ts", "src/itinerary/cache.test.ts"}},
			{Key: "screen", Title: "Show the cached itinerary and its sync time", Repo: "atlas-mobile/atlas-app",
				Scope: []string{"src/screens/itinerary"}, Files: []string{"src/screens/itinerary/ItineraryScreen.tsx",
					"src/screens/itinerary/ItineraryScreen.test.tsx"}, DependsOn: []string{"cache"}}},
		End: demoEndCompleted},
	{Project: "nimbus-data", Issue: "NIM-31", Title: "Retry S3 uploads with exponential backoff", Ago: 23 * day, Risk: "L1",
		Text:    "Batch uploads fail on transient 503 SlowDown errors and the whole batch is retried by hand.",
		Summary: "Retry transient S3 errors with jittered exponential backoff, at most five attempts.",
		Steps: []demoStep{{Key: "retry", Title: "Retry transient S3 errors with backoff", Repo: "nimbus-data/ingest-pipeline",
			Scope: []string{"ingest/storage"}, Files: []string{"ingest/storage/s3.py", "tests/storage/test_s3_retry.py"}}},
		End: demoEndCompleted},
	{Project: "acme-payments", Issue: "ACME-151", Title: "Show refund status on the order page", Ago: 21 * day, Risk: "L1",
		Text:    "Support gets tickets asking where a refund is. Show its status and the expected date on the order page.",
		Summary: "Add a refund status card to the order page fed by the refunds endpoint.",
		Steps: []demoStep{{Key: "refund-card", Title: "Refund status card on the order page", Repo: "acme-payments/checkout-web",
			Scope: []string{"src/orders"}, Files: []string{"src/orders/RefundStatus.tsx", "src/orders/RefundStatus.test.tsx",
				"src/orders/OrderPage.tsx"}}},
		End: demoEndCompleted},
	{Project: "atlas-mobile", Issue: "ATLAS-91", Title: "Dark theme for the settings screen", Ago: 19 * day, Risk: "L1",
		Text:    "The settings screen ignores the system dark theme.",
		Summary: "Use the theme tokens on the settings screen and add a dark snapshot test.",
		Steps: []demoStep{{Key: "theme", Title: "Theme tokens on the settings screen", Repo: "atlas-mobile/atlas-app",
			Scope: []string{"src/screens/settings"}, Files: []string{"src/screens/settings/SettingsScreen.tsx",
				"src/screens/settings/SettingsScreen.test.tsx"}}},
		End: demoEndCompleted},
	{Project: "nimbus-data", Issue: "NIM-36", Title: "Partition the events table by day", Ago: 17 * day, Risk: "L2",
		Text:    "Queries over the events table time out past 400M rows. Partition by day and keep 90 days hot.",
		Summary: "Create daily partitions with a rolling 90-day window and migrate the existing rows in batches.",
		Steps: []demoStep{{Key: "partitions", Title: "Daily partitions for the events table", Repo: "nimbus-data/ingest-pipeline",
			Scope: []string{"ingest/db", "migrations"}, Files: []string{"migrations/0019_partition_events.sql",
				"ingest/db/partitions.py", "tests/db/test_partitions.py"}}},
		End: demoEndCompleted, ReviewRounds: 1},
	{Project: "acme-payments", Issue: "ACME-149", Title: "Replace the PDF renderer", Ago: 15 * day, Risk: "L2",
		Text:    "Evaluate replacing wkhtmltopdf for invoices.",
		Summary: "Swap wkhtmltopdf for a headless Chromium renderer behind the same interface.",
		Steps: []demoStep{{Key: "renderer", Title: "Chromium-based PDF renderer", Repo: "acme-payments/payments-api",
			Scope: []string{"internal/pdf"}}},
		End: demoEndCancelled},
	{Project: "acme-payments", Issue: "ACME-155", Title: "Rate-limit the card tokenization endpoint", Ago: 14 * day, Risk: "L2",
		Text:    "Card-testing bots hit /v1/tokens. Limit per IP and per merchant key, answer 429 with Retry-After.",
		Summary: "Token-bucket limits per IP and per merchant key on /v1/tokens with 429 and Retry-After.",
		Steps: []demoStep{{Key: "ratelimit", Title: "Token-bucket limiter on /v1/tokens", Repo: "acme-payments/payments-api",
			Scope: []string{"internal/tokens", "internal/ratelimit"}, Files: []string{"internal/ratelimit/bucket.go",
				"internal/ratelimit/bucket_test.go", "internal/tokens/handler.go"}}},
		End: demoEndCompleted, ReviewRounds: 1},
	{Project: "atlas-mobile", Issue: "ATLAS-97", Title: "Fix crash when the camera permission is denied", Ago: 12 * day, Risk: "L1",
		Text:    "Scanning a boarding pass crashes the app when the camera permission was denied before.",
		Summary: "Check the permission before opening the scanner and offer to open the system settings.",
		Steps: []demoStep{{Key: "permission", Title: "Handle a denied camera permission", Repo: "atlas-mobile/atlas-app",
			Scope: []string{"src/scanner"}, Files: []string{"src/scanner/Scanner.tsx", "src/scanner/Scanner.test.tsx"}}},
		End: demoEndCompleted},
	{Project: "nimbus-data", Issue: "NIM-40", Title: "Deduplicate late-arriving events", Ago: 10 * day, Risk: "L1",
		Text:    "Events arriving more than an hour late are counted twice in the hourly rollups.",
		Summary: "Key rollups by event id and merge late events into the closed hour.",
		Steps: []demoStep{{Key: "dedup", Title: "Merge late events into closed rollups", Repo: "nimbus-data/ingest-pipeline",
			Scope: []string{"ingest/rollups"}, Files: []string{"ingest/rollups/hourly.py", "tests/rollups/test_late_events.py"}}},
		End: demoEndCompleted, TestFailures: 1, Files: true},
	{Project: "nimbus-data", Issue: "NIM-44", Title: "Migrate the scheduler to Python 3.13", Ago: 8 * day, Risk: "L1",
		Text:    "Move the job scheduler to Python 3.13 and drop the deprecated asyncio APIs.",
		Summary: "Bump the runtime to 3.13 and replace the deprecated asyncio calls.",
		Steps: []demoStep{{Key: "py313", Title: "Run the scheduler on Python 3.13", Repo: "nimbus-data/ingest-pipeline",
			Scope: []string{"scheduler", "pyproject.toml"}, Files: []string{"pyproject.toml", "scheduler/loop.py"}}},
		End: demoEndFailed, ReviewRounds: 3},
	{Project: "acme-payments", Issue: "ACME-160", Title: "Save cards for returning customers", Ago: 6 * day, Risk: "L1",
		Text:    "Returning customers re-enter their card on every purchase. Offer to save it (tokenized) and reuse it.",
		Summary: "API: store payment method tokens per customer; web: a 'Save card' checkbox and a saved-card picker.",
		Steps: []demoStep{
			{Key: "api", Title: "Saved payment methods API", Repo: "acme-payments/payments-api",
				Scope: []string{"internal/customers"}, Files: []string{"internal/customers/methods.go", "internal/customers/methods_test.go"}},
			{Key: "web", Title: "Saved-card picker in checkout", Repo: "acme-payments/checkout-web",
				Scope: []string{"src/checkout"}, Files: []string{"src/checkout/SavedCards.tsx", "src/checkout/SavedCards.test.tsx"},
				DependsOn: []string{"api"}}},
		End: demoEndCompleted, Files: true},
	{Project: "atlas-mobile", Issue: "ATLAS-99", Title: "Upgrade the maps SDK to v11", Ago: 5 * day, Risk: "L1",
		Text:    "The maps SDK v10 is end of life in January.",
		Summary: "Bump the maps SDK to v11 and adapt the marker clustering API.",
		Steps: []demoStep{{Key: "maps", Title: "Maps SDK v11", Repo: "atlas-mobile/atlas-app",
			Scope: []string{"src/maps", "package.json"}, Files: []string{"package.json", "src/maps/Clusters.tsx"}}},
		End: demoEndFailed, TestFailures: 2},
	{Project: "atlas-mobile", Issue: "ATLAS-102", Title: "Localize push notifications (DE, FR, ES)", Ago: 3 * day, Risk: "L1",
		Text:    "Push notifications are English only.",
		Summary: "Move notification texts to the locale catalogs and add DE, FR and ES.",
		Steps: []demoStep{{Key: "l10n", Title: "Localized notification templates", Repo: "atlas-mobile/atlas-app",
			Scope: []string{"src/notifications", "locales"}, Files: []string{"src/notifications/templates.ts",
				"locales/de.json", "locales/fr.json", "locales/es.json"}}},
		End: demoEndCompleted, Files: true},
	{Project: "acme-payments", Issue: "ACME-163", Title: "Settle payouts in the merchant's currency", Ago: 2 * day, Risk: "L1",
		Text:    "Merchants outside the EU want payouts in their own currency.",
		Summary: "Convert payouts at the settlement rate and store the rate with the payout.",
		Steps: []demoStep{{Key: "fx", Title: "Payout currency conversion", Repo: "acme-payments/payments-api",
			Scope: []string{"internal/payouts"}, Files: []string{"internal/payouts/fx.go", "internal/payouts/fx_test.go"}}},
		End: demoEndBlocked},
	{Project: "atlas-mobile", Issue: "ATLAS-105", Title: "Biometric sign-in on Android", Ago: 30 * time.Hour, Risk: "L1",
		Text:    "Offer fingerprint or face unlock after the first password sign-in.",
		Summary: "Store the refresh token behind BiometricPrompt and offer biometric sign-in.",
		Steps: []demoStep{{Key: "biometric", Title: "BiometricPrompt sign-in", Repo: "atlas-mobile/atlas-app",
			Scope: []string{"src/auth"}, Files: []string{"src/auth/biometric.ts", "src/auth/biometric.test.ts"}}},
		End: demoEndVerifying, CIPending: true},
	{Project: "nimbus-data", Issue: "NIM-49", Title: "Backfill job for the Q3 ledger", Ago: 26 * time.Hour, Risk: "L2",
		Text:    "Finance needs the Q3 ledger rebuilt from raw events after the dedup fix.",
		Summary: "An idempotent backfill job over a date range, with a dry-run mode and progress metrics.",
		Steps: []demoStep{{Key: "backfill", Title: "Idempotent ledger backfill job", Repo: "nimbus-data/ingest-pipeline",
			Scope: []string{"jobs"}, Files: []string{"jobs/backfill_ledger.py", "tests/jobs/test_backfill_ledger.py"}}},
		End: demoEndVerifying},
	{Project: "acme-payments", Issue: "ACME-166", Title: "Encrypt card fingerprints at rest", Ago: 20 * time.Hour, Risk: "L2",
		Text:    "Card fingerprints are stored in clear text. Encrypt them with the KMS data key.",
		Summary: "Envelope-encrypt fingerprints with the KMS data key, migrate existing rows, keep a blind index for lookups.",
		Steps: []demoStep{{Key: "encrypt", Title: "Envelope encryption for card fingerprints", Repo: "acme-payments/payments-api",
			Scope: []string{"internal/cards", "migrations"}}},
		End: demoEndApproval, Chat: true},
	{Project: "nimbus-data", Issue: "NIM-51", Title: "Drop the legacy CSV exporter", Ago: 16 * time.Hour, Risk: "L2",
		Text:    "Nobody has used the CSV exporter since the Parquet export shipped.",
		Summary: "Remove the CSV exporter, its CLI flag and its cron entry.",
		Steps: []demoStep{{Key: "remove", Title: "Remove the CSV exporter", Repo: "nimbus-data/ingest-pipeline",
			Scope: []string{"exporters", "deploy"}}},
		End: demoEndApproval},
	{Project: "acme-payments", Issue: "ACME-168", Title: "Add Apple Pay to checkout", Ago: 5 * time.Hour, Risk: "L1",
		Text:    "Offer Apple Pay on Safari and iOS.",
		Summary: "API: Apple Pay merchant validation; web: the Apple Pay button in checkout.",
		Steps: []demoStep{
			{Key: "merchant", Title: "Apple Pay merchant validation", Repo: "acme-payments/payments-api",
				Scope: []string{"internal/applepay"}, Files: []string{"internal/applepay/session.go", "internal/applepay/session_test.go"}},
			{Key: "button", Title: "Apple Pay button in checkout", Repo: "acme-payments/checkout-web",
				Scope: []string{"src/checkout"}, Files: []string{"src/checkout/ApplePay.tsx"}, DependsOn: []string{"merchant"}}},
		End: demoEndRunning, Runner: "anna-macbook"},
	{Project: "atlas-mobile", Issue: "ATLAS-104", Title: "Offline maps for saved trips", Ago: 9 * time.Hour, Risk: "L1",
		Text:    "Saved trips should show their map without a connection.",
		Summary: "Download the map tiles of a saved trip and read them from the cache when offline.",
		Steps: []demoStep{{Key: "tiles", Title: "Cache map tiles per saved trip", Repo: "atlas-mobile/atlas-app",
			Scope: []string{"src/maps"}, Files: []string{"src/maps/offline.ts", "src/maps/offline.test.ts"}}},
		End: demoEndOffline, Runner: "win-ws-07"},
	// KIN-247: the agent's tasks of two cards of the board (demoCards; the titles match).
	{Project: demoBoardProject, Title: "Retry failed card captures with backoff", Ago: 70 * time.Minute, Risk: "L1",
		Summary: "Retry captures that fail with a network error with exponential backoff, at most five times.",
		Steps: []demoStep{{Key: "retry", Title: "Retry captures with backoff", Repo: "acme-payments/payments-api",
			Scope: []string{"internal/captures"}, Files: []string{"internal/captures/retry.go", "internal/captures/retry_test.go"}}},
		Card: true, End: demoEndWorking, Runner: "build-01"},
	{Project: demoBoardProject, Title: "Add 3-D Secure 2 challenge flow", Ago: 55 * time.Minute, Risk: "L1",
		Summary: "Handle the challenge redirect and resume the payment afterwards.",
		Steps: []demoStep{{Key: "challenge", Title: "3-D Secure challenge redirect", Repo: "acme-payments/payments-api",
			Scope: []string{"internal/threeds"}}},
		Card: true, End: demoEndReady},
	{Project: "atlas-mobile", Issue: "ATLAS-108", Title: "Haptic feedback on successful booking", Ago: 3 * time.Hour, Risk: "L1",
		Text:    "A short haptic tap when a booking is confirmed.",
		Summary: "Trigger a success haptic on the booking confirmation.",
		Steps: []demoStep{{Key: "haptics", Title: "Success haptic on booking confirmation", Repo: "atlas-mobile/atlas-app",
			Scope: []string{"src/booking"}}},
		End: demoEndReady},
	{Project: "nimbus-data", Issue: "NIM-53", Title: "Alert on ingestion lag over 5 minutes", Ago: 50 * time.Minute,
		End: demoEndAnalyzing},
	{Project: "acme-payments", Issue: "ACME-170", Title: "Export disputes to CSV", Ago: 30 * time.Minute, End: demoEndCreated},
	{Project: "atlas-mobile", Title: "Accessibility fixes for the booking flow", Ago: 10 * time.Minute, End: demoEndCreated},
}

// demoSeeder plays the dataset's stories.
type demoSeeder struct {
	ctx       context.Context
	clk       *demoClock
	ids       *demoIDs
	rng       *mrand.Rand
	inst      *bootstrap.Installation
	msg       *messagingModule
	wf        *workflowapp.Service
	apv       *approvalsapp.Service
	alerts    *alertsapp.Service
	gh        *demoGitHub
	pool      *demoPool
	disp      *demoDispatcher
	owner     auth.Principal
	projects  map[string]string // slug → id
	online    []string          // runner ids
	turns     map[string]int    // step id → implementer attempts played
	reviews   map[string]int    // step id → reviews played
	heads     map[string]string // step id → head of the latest implementation
	sessions  int
	runnerSvc *runnersapp.Service
	runnerIDs map[string]string      // host → id
	tasks     []string               // the seeded tasks, in creation order
	now       time.Time              // the seed's "now"
	cards     map[string]demoCardRef // the board's cards by title
}

// seedDemo creates the demo dataset in dataDir (which must be new or empty) and writes the demo marker last.
func seedDemo(ctx context.Context, dataDir string, now time.Time, clock string, logger *slog.Logger) (err error) {
	if err := checkDemoDir(dataDir); err != nil {
		return err
	}
	// The marker comes first: a seed that fails half-way leaves a directory `demo --reset` may still remove.
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	if err := writeDemo(dataDir, demoInfo{Version: 1, SeededAt: now, Login: demoLogin}); err != nil {
		return err
	}
	clk := &demoClock{at: now.Add(-35 * day)}
	inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: dataDir})
	if err != nil {
		return fmt.Errorf("bootstrap: %w", err)
	}
	defer func() {
		if cerr := inst.Close(); err == nil {
			err = cerr
		}
	}()
	ids := &demoIDs{}
	s := &demoSeeder{ctx: ctx, clk: clk, ids: ids, inst: inst,
		rng: mrand.New(mrand.NewPCG(154, 2026)), //nolint:gosec // G404: a fixed seed on purpose, the dataset must repeat
		now: now, cards: map[string]demoCardRef{}, gh: newDemoGitHub(nil), pool: &demoPool{}, disp: &demoDispatcher{}, projects: map[string]string{},
		turns: map[string]int{}, reviews: map[string]int{}, heads: map[string]string{}}
	audit := newAudit(inst, logger)
	audit.Service.Now = clk.Now
	s.msg = newMessagingWorkers(inst, logger, 1) // one delivery at a time: the same IDs on every seed
	if err := s.signUp(audit); err != nil {
		return fmt.Errorf("owner: %w", err)
	}
	users, err := s.people(audit)
	if err != nil {
		return fmt.Errorf("users: %w", err)
	}
	integ := newIntegrations(inst, s.msg, audit, "https://github.invalid", logger) // never called: no App configured
	integ.Service.Now, integ.Service.NewID, integ.Service.Vault.Now = clk.Now, ids.Next, clk.Now
	integ.GitHub.Now, integ.GitHub.NewID = clk.Now, ids.Next
	if err := s.projectsAndRepos(audit, users, integ); err != nil {
		return fmt.Errorf("projects: %w", err)
	}
	apv := newApprovals(inst, s.msg, audit, integ, logger)
	s.wf, s.apv = apv.Workflow, apv.Approvals
	s.apv.Now, s.apv.NewID = clk.Now, ids.Next
	wirePlanner(s.wf, inst, s.msg, integ)
	wirePublishing(s.wf, inst, s.msg, integ.GitHub)
	wireCI(s.wf, apv.Gate, s.msg, integ.GitHub)
	// KIN-425: the implementers' reports of the agent settings fill the AI agents tab.
	wireAgentSettings(inst, audit, s.wf, &runnersapp.Channel{}, nil, logger).Service.Now = clk.Now
	s.wf.Now, s.wf.NewID = clk.Now, ids.Next
	s.wf.Runners, s.wf.Agents, s.wf.Dispatcher = s.pool, demoRouter{}, s.disp
	s.wf.PullRequests, s.wf.CI = s.gh, s.gh
	s.wf.LeaseTTL = day // the seed never lets a lease run out while it plays
	issues := demoIssues{}
	for _, t := range demoTasks {
		if t.Issue != "" {
			issues[t.Issue] = t.Text
		}
	}
	s.wf.IssueContext = issues
	s.wf.Attachments, s.wf.AttachmentFiles = workflowdb.New(inst.DB), attachfs.Store{Root: inst.Dir.Join(attachfs.Dir)}
	s.wf.Uploads = workflowapp.NewUploadGate()
	s.wf.Artifacts, s.wf.ArtifactFiles = workflowdb.New(inst.DB), attachfs.Store{Root: inst.Dir.Join(ArtifactsDir)}
	s.wf.ArtifactUploads = workflowapp.NewArtifactGate() // default limits
	s.wf.ArtifactDownloads = workflowapp.NewArtifactDownloads()
	s.alerts, _ = newAlertCenter(inst, s.msg, audit, identitydb.NewUserRepository(inst.DB), "", logger, clk.Now, ids.Next)
	tel := newTelemetry(inst, s.msg, logger)
	tel.Now = clk.Now
	usageRepo := runnersdb.New(inst.DB)
	tel.Usage = &runnersapp.Usage{Repo: usageRepo, Runners: usageRepo, Tx: db.Transactor{DB: inst.DB}, Outbox: s.msg.Outbox,
		Audit: audit.Service, Now: clk.Now, NewID: ids.Next, Logger: slog.New(slog.DiscardHandler)}
	if err := s.runners(audit, tel); err != nil {
		return fmt.Errorf("runners: %w", err)
	}
	if err := s.limitRunners(); err != nil {
		return err
	}
	s.clk.Set(now)
	cardStory, err := s.board(audit, users) // before the stories: two of them are its cards' tasks (KIN-247)
	if err != nil {
		return fmt.Errorf("board: %w", err)
	}
	if err := s.stories(now); err != nil {
		return err
	}
	if err := cardStory(); err != nil {
		return fmt.Errorf("card story: %w", err)
	}
	if err := s.finish(now, tel); err != nil {
		return err
	}
	if err := s.ghRunners(now); err != nil {
		return fmt.Errorf("GitHub runners: %w", err)
	}
	// KIN-508: the risk policy merges only where Merge is on; the demo's live tasks keep reaching the merge by themselves.
	for _, id := range s.projects {
		set := approvals.ProjectAutonomy{Project: approvals.AutonomySetting{Autonomy: approvals.Autonomy{Merge: true},
			By: demoLogin, At: now}}
		if err := s.apv.Autonomy.SaveAutonomy(ctx, id, set); err != nil {
			return fmt.Errorf("demo autonomy: %w", err)
		}
	}
	// KIN-183: the demo is set up end to end (its fakes stand in for GitHub, YouTrack and the runners), so the Owner
	// has done with the "Finish setup" guide.
	guide := &identityapp.SetupGuideService{Store: identitydb.NewSetupGuideStore(inst.DB), Tx: db.Transactor{DB: inst.DB},
		Audit: audit.Service, Now: clk.Now}
	if _, err := guide.Dismiss(ctx, s.owner); err != nil {
		return fmt.Errorf("setup guide: %w", err)
	}
	still, err := s.still()
	if err != nil {
		return err
	}
	return writeDemo(dataDir, demoInfo{Version: 1, SeededAt: now, Login: demoLogin, Installation: inst.ID,
		OnlineRunners: s.online, Tasks: s.tasks, Still: still, Clock: clock, PullRequests: s.gh.lastNumbers()})
}

// signUp completes the first-run setup as the demo Owner, like the setup page does.
func (s *demoSeeder) signUp(audit *auditModule) error {
	tokenPath := filepath.Join(s.inst.Dir.Path(), "secrets", "setup-token")
	setup := &identityapp.SetupService{Repo: identitydb.NewSetupRepository(s.inst.DB), Hasher: password.New(password.DefaultParams),
		Channel: tokenfile.New(tokenPath), Audit: audit.Service, Now: s.clk.Now, Rand: rand.Reader, NewID: s.ids.Next,
		Logger: slog.New(slog.DiscardHandler)}
	if _, err := setup.Prepare(s.ctx); err != nil {
		return err
	}
	tok, err := os.ReadFile(tokenPath)
	if err != nil {
		return err
	}
	u, err := setup.Complete(s.ctx, identityapp.CompleteSetupInput{Token: strings.TrimSpace(string(tok)), Login: demoLogin,
		Password: demoPassword, PlatformName: "Kindevai"})
	if err != nil {
		return err
	}
	s.owner = auth.Principal{UserID: u.ID, Login: string(u.Login), Owner: true}
	return nil
}

// people creates the project members' accounts (each has an unused temporary password).
func (s *demoSeeder) people(audit *auditModule) (identityapp.AccountRepository, error) {
	users := identitydb.NewUserRepository(s.inst.DB)
	accounts := &identityapp.AccountsService{Accounts: users, Sessions: identitydb.NewSessionRepository(s.inst.DB),
		Tx: db.Transactor{DB: s.inst.DB}, Audit: audit.Service, Hasher: password.New(password.DefaultParams),
		Rand: rand.Reader, Now: s.clk.Now, NewID: s.ids.Next}
	seen := map[string]bool{}
	for _, p := range demoProjects {
		for _, m := range p.Members {
			if seen[m.Login] {
				continue
			}
			seen[m.Login] = true
			s.clk.Add(37 * time.Minute)
			if _, _, err := accounts.CreateUser(s.ctx, s.owner, m.Login); err != nil {
				return nil, err
			}
		}
	}
	return users, nil
}

func (s *demoSeeder) projectsAndRepos(audit *auditModule, users identityapp.AccountRepository, integ *integrationsModule) error {
	svc := &projectsapp.Service{Repo: projectsdb.New(s.inst.DB), Users: userDirectory{users}, Tx: db.Transactor{DB: s.inst.DB},
		Audit: audit.Service, Now: s.clk.Now, NewID: s.ids.Next}
	actor := projects.Actor{UserID: s.owner.UserID, Login: s.owner.Login, Owner: true}
	for _, dp := range demoProjects {
		s.clk.Add(3 * time.Hour)
		p, err := svc.Create(s.ctx, actor, dp.Name, dp.Slug)
		if err != nil {
			return err
		}
		s.projects[dp.Slug] = p.ID
		for _, m := range dp.Members {
			if _, err := svc.SetMember(s.ctx, actor, p.ID, m.Login, m.Role); err != nil {
				return fmt.Errorf("member %s: %w", m.Login, err)
			}
		}
		for i, r := range dp.Repos {
			main := i == 0 && len(dp.Repos) > 1
			repo, err := integ.Service.AddRepository(s.ctx, s.owner, p.ID, integrationsapp.RepositoryInput{Owner: r.Owner,
				Name: r.Name, IntegrationBranch: "dev"})
			if err != nil {
				return fmt.Errorf("repository %s/%s: %w", r.Owner, r.Name, err)
			}
			if _, err := integ.Service.UpdateRepository(s.ctx, s.owner, p.ID, repo.ID,
				integrationsapp.RepositoryChange{IntegrationBranch: "dev", TestCommand: &r.Test, Role: &r.Role,
					Description: &r.Description, Main: &main}); err != nil {
				return err
			}
		}
	}
	return nil
}

// runners enrolls the fake machines with enrollment tokens and approves all but the pending one.
func (s *demoSeeder) runners(audit *auditModule, tel *runnersapp.Telemetry) error {
	svc := &runnersapp.Service{Repo: runnersdb.New(s.inst.DB), Projects: runnerProjects{&projectsapp.Service{Repo: projectsdb.New(s.inst.DB)}},
		Tx: db.Transactor{DB: s.inst.DB}, Audit: audit.Service, Rand: rand.Reader, Now: s.clk.Now, NewID: s.ids.Next,
		Logger: slog.New(slog.DiscardHandler)}
	all := make([]string, 0, len(s.projects))
	for _, dp := range demoProjects {
		all = append(all, s.projects[dp.Slug])
	}
	s.runnerSvc, s.runnerIDs = svc, map[string]string{}
	for i, r := range demoRunners {
		if r.State == "pending" {
			continue // enrolled at the end: a fresh request
		}
		s.clk.Add(2 * time.Hour)
		id, err := s.enroll(svc, i, r)
		if err != nil {
			return err
		}
		s.runnerIDs[r.Host] = id
		if _, err := svc.Approve(s.ctx, s.owner, id, all); err != nil {
			return err
		}
		// KIN-289: the fake machines have no public address to confirm.
		if err := networkdb.New(s.inst.DB).SetRunnerCheck(s.ctx, network.RunnerCheck{RunnerID: id, Mode: network.CheckSkip,
			DecidedAt: s.clk.Now()}); err != nil {
			return err
		}
		if err := s.report(tel, id, r); err != nil {
			return err
		}
		if r.State == "online" {
			s.online = append(s.online, id)
		}
	}
	return nil
}

func (s *demoSeeder) enroll(svc *runnersapp.Service, i int, r demoRunner) (string, error) {
	_, tok, err := svc.CreateToken(s.ctx, s.owner)
	if err != nil {
		return "", err
	}
	seed := sha256.Sum256(fmt.Appendf(nil, "kindevai-demo-runner/%d", i))
	pub := ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey)
	res, err := svc.Enroll(s.ctx, runnersapp.EnrollRequest{Token: tok, PublicKey: base64.StdEncoding.EncodeToString(pub),
		Hostname: r.Host, OS: r.OS, Arch: r.Arch, Version: "v0.9.0"})
	if err != nil {
		return "", err
	}
	return res.Runner.ID, nil
}

// report sends a runner's heartbeat, capabilities and storage at the clock's time.
func (s *demoSeeder) report(tel *runnersapp.Telemetry, id string, r demoRunner) error {
	session := "demo-" + s.clk.Now().Format("20060102T150405")
	if err := tel.Heartbeat(s.ctx, id, session); err != nil {
		return err
	}
	if len(r.Tools) > 0 {
		c := runners.Capabilities{OS: r.OS, Arch: r.Arch, WSL: r.WSL, Tools: r.Tools, Terminal: r.Terminal, ReportedAt: s.clk.Now(),
			Commands: append(protocol.LegacyCommands(), protocol.CapabilityReads)}
		if _, ok := runners.ParseRelease(version); ok {
			c.AgentVersion = version // KIN-231: the demo agents run a released Control Plane's own release (a dev build: unknown)
		}
		if r.CIWorkloads {
			c.Workloads = &runners.WorkloadsSupport{Docker: true, DockerVersion: "27.3.1", CgroupV2: true, CgroupDriver: "systemd",
				PSI: true, Modes: []string{protocol.DockerModeDind, protocol.DockerModeIsolated, protocol.DockerModeHostSocket}}
		}
		if err := tel.Capabilities(s.ctx, id, session, c); err != nil {
			return err
		}
	}
	if err := reportDemoStorage(s.ctx, tel, id, session, r, s.clk.Now()); err != nil {
		return err
	}
	snaps, err := demoUsage(id, r, s.clk.Now(), 2*time.Minute)
	if err != nil {
		return err
	}
	return tel.CLIUsage(s.ctx, id, session, snaps)
}

// reportDemoStorage reports a demo runner's workspaces disk as measured at at (none without a disk).
func reportDemoStorage(ctx context.Context, tel *runnersapp.Telemetry, id, session string, r demoRunner, at time.Time) error {
	if r.Total == 0 {
		return nil
	}
	v, err := runners.NewVolume("/", runners.RoleWorkspaces, "/var/lib/kindevai-runner", r.Total, r.Avail, r.Avail+2*gib, at)
	if err != nil {
		return err
	}
	return tel.Storage(ctx, id, session, []runners.Volume{v})
}

// stories plays every task: the finished ones in the order they happened, then the ones still in flight in an
// order where no later scheduler pass can move them on.
func (s *demoSeeder) stories(now time.Time) error {
	var done, open []demoTask
	for _, t := range demoTasks {
		switch t.End {
		case demoEndCompleted, demoEndFailed, demoEndCancelled:
			done = append(done, t)
		default:
			open = append(open, t)
		}
	}
	slices.SortStableFunc(done, func(a, b demoTask) int { return int(b.Ago - a.Ago) })
	order := []string{demoEndOffline, demoEndBlocked, demoEndVerifying, demoEndApproval, demoEndRunning, demoEndWorking, demoEndReady, demoEndAnalyzing, demoEndCreated}
	slices.SortStableFunc(open, func(a, b demoTask) int {
		return slices.Index(order, a.End) - slices.Index(order, b.End)
	})
	for _, t := range append(done, open...) {
		at := now.Add(-t.Ago)
		if t.Ago >= day { // working hours spread over the day, not all at the same minute
			at = at.Add(time.Duration(s.rng.IntN(7*60)) * time.Minute)
		}
		s.clk.Set(at)
		if err := s.story(t); err != nil {
			return fmt.Errorf("task %q: %w", t.Title, err)
		}
	}
	return nil
}

// still lists the seeded tasks left in a state the demo runner plays (demoInfo.Still): they stay as seeded.
func (s *demoSeeder) still() ([]string, error) {
	out := []string{}
	for _, id := range s.tasks {
		t, err := s.wf.Task(s.ctx, id)
		if err != nil {
			return nil, err
		}
		if slices.Contains(demoLiveStates, t.State) {
			out = append(out, id)
		}
	}
	return out, nil
}

func (s *demoSeeder) story(t demoTask) error {
	id, err := s.createStoryTask(t)
	if err != nil {
		return err
	}
	s.tasks = append(s.tasks, id)
	switch t.End {
	case demoEndCreated:
		return nil
	case demoEndAnalyzing:
		_, err := s.wf.StartPlanning(s.ctx, s.owner, id)
		if err != nil {
			return err
		}
		return s.poll()
	}
	s.clk.Add(time.Duration(2+s.rng.IntN(20)) * time.Minute)
	if err := s.plan(id, t); err != nil {
		return err
	}
	if t.Chat {
		if err := s.chat(id); err != nil {
			return fmt.Errorf("plan discussion: %w", err)
		}
	}
	switch t.End {
	case demoEndReady, demoEndApproval:
		return nil
	case demoEndCancelled:
		s.clk.Add(26 * time.Hour)
		_, err := s.wf.CancelTaskAs(s.ctx, s.owner, id, "Superseded: the invoice service moves to a hosted PDF API")
		return err
	}
	if cur, err := s.wf.Task(s.ctx, id); err != nil {
		return err
	} else if cur.State == workflow.TaskAwaitingApproval { // the policy wants the Owner's approval
		s.clk.Add(time.Duration(20+s.rng.IntN(90)) * time.Minute)
		if err := s.approve(id, approvals.ScopeExecute); err != nil {
			return err
		}
	}
	return s.execute(id, t)
}

// plan runs the planner: the issue's context through the outbox, then a planner attempt answering with the plan. A
// card's task started its planner when it was created.
func (s *demoSeeder) plan(taskID string, t demoTask) error {
	if !t.Card {
		if _, err := s.wf.StartPlanning(s.ctx, s.owner, taskID); err != nil {
			return err
		}
	}
	if err := s.poll(); err != nil {
		return err
	}
	steps := make([]map[string]any, 0, len(t.Steps))
	for _, st := range t.Steps {
		deps := st.DependsOn
		if deps == nil {
			deps = []string{}
		}
		steps = append(steps, map[string]any{"key": st.Key, "title": st.Title, "repository": st.Repo, "scope": st.Scope,
			"dependsOn": deps, "capabilities": []string{}})
	}
	plan, err := json.Marshal(map[string]any{"summary": t.Summary, "risk": t.Risk, "maxParallel": 1, "steps": steps})
	if err != nil {
		return err
	}
	s.sessions++
	session := fmt.Sprintf("0b7c%04d-5d1e-4c7a-9f3e-%012d", s.sessions, s.sessions)
	return s.playPlanner(taskID, session, string(plan), time.Duration(3+s.rng.IntN(6))*time.Minute)
}

func (s *demoSeeder) playPlanner(taskID, session, answer string, work time.Duration, tools ...protocol.AgentEvent) error {
	as, err := s.schedulePlanner(s.online[0])
	if err != nil {
		return err
	}
	for _, a := range as {
		if a.TaskID != taskID || !planning(a.StepID) {
			return fmt.Errorf("unexpected assignment %s of task %s", a.StepKey, a.TaskID)
		}
		ex := runnerExecutions{s.wf}
		if err := ex.StartAttempt(s.ctx, a.Runner, a.StepID, a.Fence, s.clk.Now(), a.Agent); err != nil {
			return err
		}
		if err := s.recordTools(a.Runner, a.StepID, a.Fence, work, tools); err != nil {
			return err
		}
		s.clk.Add(work)
		rep := protocol.AgentReport{Session: session, Model: "claude-opus-4-5", Version: "2.0.14", Result: answer,
			Usage: s.usage(work, 3.0)}
		if err := ex.RecordAgentReport(s.ctx, a.Runner, a.StepID, a.Fence, rep); err != nil {
			return err
		}
		if err := ex.CompleteAttempt(s.ctx, a.Runner, a.StepID, a.Fence, s.clk.Now()); err != nil {
			return err
		}
	}
	if len(as) == 0 {
		return errors.New("the planner got no assignment")
	}
	return s.poll()
}

// recordTools records the attempt's tool calls as its runner would send them (KIN-497), spread over its work time.
func (s *demoSeeder) recordTools(runnerID, step string, fence int64, work time.Duration, tools []protocol.AgentEvent) error {
	repo := runnersdb.New(s.inst.DB)
	for i, ev := range tools {
		body, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		at := s.clk.Now().Add(work * time.Duration(i+1) / time.Duration(len(tools)+1))
		if err := repo.RecordEvent(s.ctx, runners.AttemptEvent{RunnerID: runnerID, Step: step, Fence: fence, AttemptSeq: int64(i + 1),
			Kind: protocol.EventAgent, Body: body, Outcome: runners.OutcomeApplied, RunnerAt: at, ReceivedAt: at}); err != nil {
			return err
		}
	}
	return nil
}

// chatTools are what the planner looked at before it answered the plan chat.
var chatTools = []protocol.AgentEvent{
	{Kind: "tool_use", ID: "toolu_d1", Tool: "Read", Input: `{"file_path":"docs/kms-key-policy.md"}`},
	{Kind: "tool_result", ID: "toolu_d1", Text: "# KMS key policy\n\n- Data key per merchant, rotated every 90 days\n- Decrypt only from the payments-api role"},
	{Kind: "tool_use", ID: "toolu_d2", Tool: "Grep", Input: `{"pattern":"fingerprint","path":"internal/cards"}`},
	{Kind: "tool_result", ID: "toolu_d2", Text: "internal/cards/lookup.go:31: byFingerprint(ctx, fp)\ninternal/cards/store.go:88: WHERE fingerprint = ?"},
	{Kind: "tool_use", ID: "toolu_d3", Tool: "Bash", Input: `{"command":"go test ./internal/cards/...","description":"Run the card tests"}`},
	{Kind: "tool_result", ID: "toolu_d3", Text: "ok  \tgithub.com/acme/payments/internal/cards\t0.412s"},
}

// chat holds a short plan discussion with an attached note.
func (s *demoSeeder) chat(taskID string) error {
	s.clk.Add(14 * time.Minute)
	att, err := s.wf.UploadAttachment(s.ctx, s.owner, taskID, "kms-key-policy.md", strings.NewReader(
		"# KMS key policy\n\n- Data key per merchant, rotated every 90 days\n- Decrypt only from the payments-api role\n"))
	if err != nil {
		return err
	}
	if _, err := s.wf.PostMessage(s.ctx, s.owner, taskID, "Our KMS policy is attached. Can lookups by fingerprint keep "+
		"working during the migration?", att.ID); err != nil {
		return err
	}
	answer := "Yes. The migration adds a blind index (HMAC of the fingerprint with a separate key) first and backfills it; " +
		"lookups switch to the index before the clear-text column is encrypted, so duplicate-card detection keeps " +
		"working throughout. The data key per merchant from your policy fits: rotation re-encrypts lazily on read."
	return s.playPlanner(taskID, fmt.Sprintf("0b7c%04d-5d1e-4c7a-9f3e-%012d", s.sessions, s.sessions), answer, 2*time.Minute, chatTools...)
}

// approve approves the task's pending approval of scope as the Owner.
func (s *demoSeeder) approve(taskID string, scope approvals.Scope) error {
	items, err := s.apv.List(s.ctx, s.owner, approvalsapp.ListQuery{States: []approvals.State{approvals.StatePending}, TaskID: taskID})
	if err != nil {
		return err
	}
	for _, it := range items {
		if it.Scope != scope {
			continue
		}
		_, err := s.apv.Decide(s.ctx, s.owner, it.ID, approvalsapp.DecideInput{Approve: true, Revision: it.Revision,
			PlanHash: it.PlanHash, Comment: "Looks good, go ahead."})
		if err != nil {
			return err
		}
		return s.poll()
	}
	return fmt.Errorf("no pending %s approval", scope)
}

// execute runs the task's steps through the review loop and, for the finished stories, CI and the merge.
func (s *demoSeeder) execute(taskID string, t demoTask) error {
	runner := s.online[s.sessions%len(s.online)] // the work branch stays on one runner (KIN-35)
	if t.Runner != "" {
		runner = s.runnerIDs[t.Runner]
	}
	switch t.End {
	case demoEndOffline:
		return s.loseRunner(t)
	case demoEndWorking:
		return s.startNext(runner, demoWorkingFor)
	}
	for range 40 {
		if t.End == demoEndRunning && s.firstStepDone(taskID) {
			return s.startNext(runner, demoNextStepFor)
		}
		as, err := s.schedule(runner)
		if err != nil {
			return err
		}
		if len(as) == 0 {
			break
		}
		for _, a := range as {
			if err := s.playStep(a, t); err != nil {
				return fmt.Errorf("step %s: %w", a.StepKey, err)
			}
		}
		if err := s.poll(); err != nil {
			return err
		}
	}
	d, err := s.wf.TaskDetail(s.ctx, s.owner, taskID)
	if err != nil {
		return err
	}
	if d.Task.State != workflow.TaskVerifying {
		return nil // failed in the review loop
	}
	if t.CIPending {
		return nil // CI still running
	}
	for _, a := range d.ChangeSet {
		s.gh.setCI(a.HeadSHA, workflowapp.CIStatus{State: workflow.CIPassed})
		if t.End == demoEndBlocked {
			s.gh.refuseMerge(a.HeadSHA, "Pull Request is not mergeable: dev has conflicting changes in internal/payouts/fx.go")
		}
	}
	s.clk.Add(time.Duration(6+s.rng.IntN(9)) * time.Minute)
	if err := s.reconcileCI(); err != nil {
		return err
	}
	if t.End == demoEndVerifying {
		return nil // CI passed; the merge waits for the Owner's integrate_dev approval
	}
	if cur, err := s.wf.Task(s.ctx, taskID); err != nil || cur.State != workflow.TaskVerifying {
		return err
	}
	s.clk.Add(time.Duration(30+s.rng.IntN(120)) * time.Minute)
	if err := s.approve(taskID, approvals.ScopeIntegrateDev); err != nil {
		return err
	}
	return s.reconcileCI()
}

func (s *demoSeeder) reconcileCI() error {
	if err := s.wf.ReconcileCI(s.ctx); err != nil {
		return err
	}
	return s.poll()
}

func (s *demoSeeder) firstStepDone(taskID string) bool {
	d, err := s.wf.TaskDetail(s.ctx, s.owner, taskID)
	return err == nil && d.Execution != nil && len(d.Execution.Steps) > 0 && d.Execution.Steps[0].State == workflow.StepSucceeded
}

// playStep plays one attempt of the review loop as the runner would report it.
func (s *demoSeeder) playStep(a demoAssign, t demoTask) error {
	e, err := s.wf.Execution(s.ctx, a.ExecutionID)
	if err != nil {
		return err
	}
	st := e.Step(a.StepID)
	if st == nil {
		return errors.New("unknown step")
	}
	ds := demoStep{Repo: st.Repository}
	for _, x := range t.Steps {
		if x.Key == st.Key {
			ds = x
		}
	}
	ex := runnerExecutions{s.wf}
	start := s.clk.Now()
	if err := ex.StartAttempt(s.ctx, a.Runner, a.StepID, a.Fence, start, a.Agent); err != nil {
		return err
	}
	var work time.Duration
	var rep protocol.AgentReport
	switch st.Phase {
	case workflow.PhasePublish:
		work = time.Duration(20+s.rng.IntN(40)) * time.Second
		if err := ex.RecordPush(s.ctx, a.Runner, a.StepID, a.Fence, protocol.WorkspacePushed{Repository: st.Repository,
			Branch: e.WorkBranch(st.ID), HeadSHA: s.heads[st.ID]}); err != nil {
			return err
		}
	case workflow.PhaseReview:
		work = time.Duration(4+s.rng.IntN(9)) * time.Minute
		s.reviews[st.ID]++
		verdict := workflow.Review{Verdict: workflow.VerdictApprove, Summary: "The change is focused, tested and matches the plan.",
			Findings: []workflow.Finding{}}
		if s.reviews[st.ID] <= t.ReviewRounds {
			verdict = workflow.Review{Verdict: workflow.VerdictChangesRequested, Summary: "One issue to fix before merging.",
				Findings: []workflow.Finding{demoFinding(ds, s.reviews[st.ID])}}
		}
		b, err := json.Marshal(verdict)
		if err != nil {
			return err
		}
		rep = protocol.AgentReport{Session: "rev-" + demoSHA(st.ID, fmt.Sprint(s.reviews[st.ID]))[:12], Model: "gpt-5-codex",
			Version: "0.46.0", Result: string(b), Usage: s.usage(work, 0)}
	default:
		work = time.Duration(12+s.rng.IntN(40)) * time.Minute
		s.turns[st.ID]++
		n := s.turns[st.ID]
		exit, out := 0, demoTestOutput(ds.Repo, true)
		if n <= t.TestFailures {
			exit, out = 1, demoTestOutput(ds.Repo, false)
		}
		if err := ex.RecordTests(s.ctx, a.Runner, a.StepID, a.Fence, protocol.TestResult{Command: demoTestCommand(ds.Repo),
			ExitCode: exit, DurationMS: int64(20_000 + s.rng.IntN(70_000)), Output: out}); err != nil {
			return err
		}
		head := demoSHA("head", st.ID, fmt.Sprint(n))
		files := ds.Files
		if len(files) == 0 {
			files = []string{ds.Scope[0] + "/main.go"}
		}
		if err := s.wf.RecordChanges(s.ctx, a.StepID, a.Runner, a.Fence, workflow.WorkChanges{BaseSHA: demoSHA("base", st.Repository),
			HeadSHA: head, Files: files, Total: len(files)}); err != nil {
			return err
		}
		s.heads[st.ID] = head
		if t.Files && exit == 0 {
			if err := s.storeFiles(a, ds, head); err != nil {
				return err
			}
		}
		handoff, err := json.Marshal(workflow.Handoff{Summary: ds.Title + ": implemented with tests.", Docs: []string{},
			Report:        "Done: " + strings.ToLower(ds.Title[:1]) + ds.Title[1:] + ". The tests cover it; the change waits in its pull request.",
			OpenQuestions: []string{}, DocsNotApplicable: "internal change, no user-facing documentation"})
		if err != nil {
			return err
		}
		rep = protocol.AgentReport{Session: "impl-" + demoSHA(st.ID, fmt.Sprint(n))[:12], Model: "claude-sonnet-4-5",
			Version: "2.0.14", Result: string(handoff), Usage: s.usage(work, 3.0), Rules: demoRuleFiles(),
			Settings: demoAgentSettings()}
	}
	s.clk.Add(work)
	if rep.Result != "" {
		if err := ex.RecordAgentReport(s.ctx, a.Runner, a.StepID, a.Fence, rep); err != nil {
			return err
		}
	}
	return ex.CompleteAttempt(s.ctx, a.Runner, a.StepID, a.Fence, s.clk.Now())
}

// storeFiles returns the sample artifacts of an implementer attempt: a run report and the changed files as CSV.
func (s *demoSeeder) storeFiles(a demoAssign, ds demoStep, head string) error {
	report := strings.Join([]string{"# " + ds.Title, "", "Implemented in `" + ds.Repo + "` at `" + head[:12] + "`.", "",
		"## Changed files", ""}, "\n")
	csv := "file,change\n"
	for _, f := range ds.Files {
		report += "- `" + f + "`\n"
		csv += f + ",modified\n"
	}
	report += "\n## Tests\n\n`" + demoTestCommand(ds.Repo) + "` passed.\n"
	for _, f := range []demoFile{{"run-report.md", []byte(report)}, {"changed-files.csv", []byte(csv)}} {
		sum := sha256.Sum256(f.body)
		if _, err := s.wf.StoreArtifact(s.ctx, workflowapp.ArtifactAttempt{Runner: a.Runner, Step: a.StepID, Fence: a.Fence},
			workflowapp.ArtifactManifest{Name: f.name, Size: int64(len(f.body)), SHA256: hex.EncodeToString(sum[:])},
			bytes.NewReader(f.body)); err != nil {
			return fmt.Errorf("artifact %s: %w", f.name, err)
		}
	}
	return nil
}

func demoFinding(st demoStep, round int) workflow.Finding {
	file := ""
	if len(st.Files) > 0 {
		file = st.Files[0]
	}
	msgs := []string{
		"An error from the store is ignored; return it so the caller can retry.",
		"The new branch has no test for the empty input case.",
		"This still runs the deprecated call on the shutdown path.",
	}
	return workflow.Finding{Severity: "major", File: file, Line: 40 + 17*round, Message: msgs[(round-1)%len(msgs)]}
}

func demoTestCommand(repo string) string {
	for _, p := range demoProjects {
		for _, r := range p.Repos {
			if r.Owner+"/"+r.Name == repo {
				return r.Test
			}
		}
	}
	return ""
}

func demoTestOutput(repo string, ok bool) string {
	switch cmd := demoTestCommand(repo); {
	case strings.HasPrefix(cmd, "go") && ok:
		return "ok  \tgithub.com/" + repo + "/internal/...\t4.812s\n"
	case strings.HasPrefix(cmd, "go"):
		return "--- FAIL: TestExport (0.02s)\n    export_test.go:58: got 10.01, want 10.00\nFAIL\n"
	case strings.HasPrefix(cmd, "pytest") && ok:
		return "........................................ [100%]\n41 passed in 7.31s\n"
	case strings.HasPrefix(cmd, "pytest"):
		return "FAILED tests/test_pipeline.py::test_late_events - AssertionError: 2 != 1\n1 failed, 40 passed in 7.02s\n"
	case ok:
		return "Test Suites: 38 passed, 38 total\nTests:       212 passed, 212 total\n"
	}
	return "Test Suites: 1 failed, 37 passed, 38 total\nTests:       1 failed, 211 passed, 212 total\n"
}

// usage is a plausible token usage for work minutes of a CLI run (perMTok: input price in USD; 0 = not reported).
func (s *demoSeeder) usage(work time.Duration, perMTok float64) *protocol.AgentUsage {
	m := int64(work / time.Minute)
	in := 9_000*m + int64(s.rng.IntN(5_000))
	out := 1_200*m + int64(s.rng.IntN(800))
	cache := 4 * in
	return &protocol.AgentUsage{InputTokens: in, OutputTokens: out, CacheReadTokens: cache, CacheWriteTokens: in / 5,
		CostUSD: (float64(in) + 5*float64(out) + float64(cache)/10) * perMTok / 1e6,
		Turns:   int(4 + m*2), DurationMS: work.Milliseconds()}
}

// schedule runs one scheduler pass offering runnerID and returns the assignments it sent.
func (s *demoSeeder) schedule(runnerID string) ([]demoAssign, error) {
	s.pool.ids = []string{runnerID}
	defer func() { s.pool.ids = nil }()
	if err := s.wf.Schedule(s.ctx); err != nil {
		return nil, err
	}
	return s.disp.take(), nil
}

// poll delivers the outbox until it is empty (pull requests, CI, merges, alerts).
func (s *demoSeeder) poll() error {
	for range 50 {
		n, err := s.msg.Outbox.Poll(s.ctx)
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
	}
	return errors.New("the outbox did not drain")
}

// measure reports what takes a runner's disk, its repository mirrors included (KIN-168), measured an hour ago.
func (s *demoSeeder) measure(tel *runnersapp.Telemetry, id string, r demoRunner) error {
	if !r.Mirrors {
		return nil
	}
	var mirrors []runners.Mirror
	var repos int64
	for i, p := range demoProjects {
		for j, rp := range p.Repos {
			b := int64(180+97*i+41*j) << 20 // 180 MiB and up: plausible mirror sizes
			mirrors = append(mirrors, runners.Mirror{Repository: rp.Owner + "/" + rp.Name, Bytes: b})
			repos += b
		}
	}
	defer s.clk.Set(s.clk.Now())
	s.clk.Add(-time.Hour)
	return tel.SpaceConsumers(s.ctx, id, "demo", []runners.SpaceConsumer{
		{Category: runners.ConsumerRepos, Bytes: repos, Entries: int64(len(mirrors))},
		{Category: runners.ConsumerWorkspaces, Bytes: 7 * gib, Entries: 12},
		{Category: runners.ConsumerSessions, Bytes: 640 << 20, Entries: 214},
		{Category: runners.ConsumerSpool, Bytes: 18 << 20, Entries: 3}}, mirrors...)
}

// finish brings the machines to the seed's now: the online runners report, the offline one has been silent for
// days (the sweep raises its alert), a new machine asks to be approved; then a few alerts are resolved.
func (s *demoSeeder) finish(now time.Time, tel *runnersapp.Telemetry) error {
	s.clk.Set(now)
	for _, r := range demoRunners {
		if r.State != "online" {
			continue
		}
		if err := s.report(tel, s.runnerIDs[r.Host], r); err != nil {
			return err
		}
		if err := s.measure(tel, s.runnerIDs[r.Host], r); err != nil {
			return fmt.Errorf("space consumers of %s: %w", r.Host, err)
		}
	}
	if err := tel.Sweep(s.ctx); err != nil {
		return err
	}
	s.clk.Add(-40 * time.Minute)
	pending := len(demoRunners) - 1
	if _, err := s.enroll(s.runnerSvc, pending, demoRunners[pending]); err != nil {
		return err
	}
	s.clk.Set(now)
	if err := s.poll(); err != nil {
		return err
	}
	views, err := s.alerts.List(s.ctx, s.owner, true)
	if err != nil {
		return err
	}
	for _, v := range views {
		// The offline runner, the blocked task and the nearly full disk (anna-macbook, a warning) stay open; the
		// rest is history someone already handled. Chosen by what an alert is, never by
		// its place in the list (KIN-189: the list order follows IDs, so "the first one" was a different alert).
		a := v.Alert
		if a.Kind == alerts.KindRunnerUnreachable || a.Kind == alerts.KindTaskBlocked || a.Severity != alerts.SeverityInfo {
			continue
		}
		if _, err := s.alerts.Act(s.ctx, s.owner, a.ID, alertsapp.ActionResolve); err != nil {
			return err
		}
	}
	return nil
}

func demoRuleSHA(name string) string {
	sum := sha256.Sum256([]byte("rules\x00" + name))
	return hex.EncodeToString(sum[:])
}

// demoAgentSettings is what a demo implementer's runner made of the agent settings (KIN-425): the repository narrows
// and asks to allow two lines the runner's own settings do not grant.
func demoAgentSettings() *protocol.AgentSettings {
	off := false
	return &protocol.AgentSettings{
		RepoFiles: []protocol.SettingsFile{{Path: ".claude/settings.json", SHA256: demoRuleSHA("settings")}},
		Repo: protocol.SettingsLayer{Allow: []string{"Bash(go test:*)", "Bash(make lint)", "WebFetch(domain:pkg.go.dev)"},
			Deny: []string{"Bash(rm -rf:*)", "Read(./secrets/**)"}, Ask: []string{"Bash(git push:*)"}, CodexNetwork: &off},
		Machine: protocol.SettingsLayer{Allow: []string{"Bash(go test:*)", "Read"}, Deny: []string{"Bash(sudo:*)"}},
		Dropped: []string{"Bash(make lint)", "WebFetch(domain:pkg.go.dev)"}, Mode: "safe",
	}
}

// demoRuleFiles are the rule files a demo implementer's CLI loaded (KIN-437): the repository's and the runner's.
func demoRuleFiles() []protocol.RuleFile {
	return []protocol.RuleFile{
		{Source: "repository", Kind: "memory", Path: "CLAUDE.md", SHA256: demoRuleSHA("CLAUDE.md")},
		{Source: "repository", Kind: "rule", Path: ".claude/rules/go.md", SHA256: demoRuleSHA("go.md")},
		{Source: "repository", Kind: "skill", Path: ".claude/skills/release/SKILL.md", SHA256: demoRuleSHA("release")},
		{Source: "repository", Kind: "settings", Path: ".claude/settings.json", SHA256: demoRuleSHA("settings")},
		{Source: "machine", Kind: "memory", Path: "~/.claude/CLAUDE.md", SHA256: demoRuleSHA("machine")},
		{Source: "machine", Kind: "settings", Path: "~/.claude/settings.json", SHA256: demoRuleSHA("machine-settings")},
	}
}

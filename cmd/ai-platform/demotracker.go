package main

import (
	"fmt"
	"strings"
	"time"

	identityapp "github.com/tr1gl1de/kindevai/internal/identity/app"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	trackerdb "github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/tracker/adapters/workflowfiles"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
)

// KIN-245: the demo's kanban board — Acme Payments' cards across the six default columns, with labels, assignees
// (people and the agent), estimates, a blocker link, a blocked note and an "In progress" column over its WIP limit,
// so the board screen shows every card element. KIN-253 grows this into the full tracker demo.

// demoBoardProject is the project whose board is seeded (the visual suite's "project" screen).
const demoBoardProject = "acme-payments"

// demoBoardWIP is the "In progress" limit; the seed puts one card more there, so the warning shows.
const demoBoardWIP = 2

// demoBoardKey is the prefix of the cards' keys (PAY-1, …), short enough to read on a card.
const demoBoardKey = "PAY"

type demoLabel struct{ Name, Color string }

var demoBoardLabels = []demoLabel{
	{"backend", "#2f6fb3"}, {"frontend", "#8a4fd1"}, {"security", "#b42335"}, {"tech-debt", "#6b6b5f"},
}

type demoCard struct {
	Column   tracker.Category
	Title    string
	Text     string
	Priority tracker.Priority
	Assignee string // "agent", a member's login, or ""
	Labels   []string
	Estimate int // minutes; 0 = none
	Note     string
}

var demoCards = []demoCard{
	{Column: tracker.CategoryBacklog, Title: "Support instant SEPA payouts", Priority: tracker.PriorityLow, Labels: []string{"backend"},
		Text: "Merchants in the euro area want payouts within seconds. Check the bank partner's instant rails first."},
	{Column: tracker.CategoryBacklog, Title: "Export settlements as CSV", Estimate: 240, Labels: []string{"backend"},
		Text: "Finance asks for a monthly CSV of settlements with fees and VAT per line."},
	{Column: tracker.CategoryTodo, Title: "Add 3-D Secure 2 challenge flow", Priority: tracker.PriorityHigh, Assignee: "agent",
		Labels: []string{"backend", "security"}, Estimate: 480,
		Text: "Cards that require a challenge fail today. Handle the challenge redirect and resume the payment."},
	{Column: tracker.CategoryTodo, Title: "Charge saved cards for subscriptions", Assignee: "ivan.p", Labels: []string{"backend"},
		Estimate: 360, Text: "Monthly plans charge the saved card on the renewal date, with retries."},
	{Column: tracker.CategoryTodo, Title: demoStoryCard, Assignee: "anna.k", Labels: []string{"frontend"},
		Estimate: 180, Text: demoStoryText},
	{Column: tracker.CategoryInProgress, Title: "Retry failed card captures with backoff", Priority: tracker.PriorityCritical,
		Assignee: "agent", Labels: []string{"backend"}, Estimate: 300,
		Text: "Captures that fail with a network error are lost. Retry with exponential backoff, at most five times."},
	{Column: tracker.CategoryInProgress, Title: "Localise checkout error messages", Assignee: "anna.k", Labels: []string{"frontend"},
		Estimate: 120, Text: "Error messages of the checkout form are English only."},
	{Column: tracker.CategoryInProgress, Title: "Upgrade the payment SDK to v12", Assignee: "ivan.p", Labels: []string{"tech-debt"},
		Estimate: 90, Text: "v11 reaches end of support in March."},
	{Column: tracker.CategoryReview, Title: "Idempotency keys for payment intents", Priority: tracker.PriorityHigh, Assignee: "agent",
		Labels: []string{"backend", "security"}, Estimate: 120,
		Text: "A retried request must never charge twice: store the key with the intent and return the first result."},
	{Column: tracker.CategoryBlocked, Title: "Wallet pay domain verification", Assignee: "ivan.p", Labels: []string{"frontend"},
		Note: "Waiting for the wallet provider to approve the merchant ID", Text: "Verify checkout.acme.example for wallet payments."},
	{Column: tracker.CategoryDone, Title: "Fix VAT rounding in invoices", Assignee: "anna.k", Labels: []string{"backend"},
		Text: "Invoices rounded VAT per line instead of per invoice."},
	{Column: tracker.CategoryDone, Title: "Audit log for refunds", Priority: tracker.PriorityLow, Assignee: "agent",
		Labels: []string{"security"}, Text: "Every refund is recorded with who approved it."},
}

// demoStoryCard is the card with a story (KIN-246, the card page's screen): the agent ran for it once (the seeded task
// of the same title), then people reopened it — a Markdown description, comments by people and the agent, a file, links
// and a previous run.
const (
	demoStoryCard = "Show refund status on the order page"
	demoStoryText = `# Goal

Customers should see when a refund was **requested**, **approved** and **paid out**.

## Done when

- The order page shows the current state and its date
- A declined refund names the reason from ` + "`refund.decline_reason`" + `
- Screen readers announce a change of state

> Support gets about 40 "where is my refund" questions a week.`
	demoStoryRelated = "Localise checkout error messages"
)

// demoBlocks: the first card blocks the second (titles), so the second shows "Blocked by …"; together a chain whose
// root is the SDK upgrade (KIN-247).
var demoBlocks = [][2]string{{"Idempotency keys for payment intents", "Charge saved cards for subscriptions"},
	{"Upgrade the payment SDK to v12", "Idempotency keys for payment intents"}}

// demoCardRef is a seeded card: its id and key.
type demoCardRef struct{ ID, Key string }

// board seeds the demo project's kanban board through the tracker's own service, as the board page would. The returned
// story fills demoStoryCard; it needs the finished tasks, so it runs after stories.
func (s *demoSeeder) board(audit *auditModule, users identityapp.AccountRepository) (story func() error, err error) {
	dir := userDirectory{users}
	projectsSvc := &projectsapp.Service{Repo: projectsdb.New(s.inst.DB), Users: dir, Tx: db.Transactor{DB: s.inst.DB},
		Audit: audit.Service, Now: s.clk.Now, NewID: s.ids.Next}
	tp := trackerProjects{svc: projectsSvc, youtrack: integrationsdb.New(s.inst.DB), users: dir}
	svc := &trackerapp.Service{Repo: trackerdb.New(s.inst.DB), Access: tp, Projects: tp, People: tp,
		Tx: db.Transactor{DB: s.inst.DB}, Audit: audit.Service, Now: s.clk.Now, NewID: s.ids.Next}
	actor := projects.Actor{UserID: s.owner.UserID, Login: s.owner.Login, Owner: true}
	projectID := s.projects[demoBoardProject]
	// The board's story is a few days old: a card is never created "in 3 hours".
	now := s.clk.Now()
	defer s.clk.Set(now)
	s.clk.Set(now.Add(-4 * day))

	cur, err := svc.Settings(s.ctx, actor, projectID)
	if err != nil {
		return nil, err
	}
	cols := make([]trackerapp.ColumnInput, 0, len(cur.Columns))
	byCategory := map[tracker.Category]string{}
	for _, c := range cur.Columns {
		in := trackerapp.ColumnInput{ID: c.ID, Name: c.Name, Category: c.Category, WIPLimit: c.WIPLimit}
		if c.Category == tracker.CategoryInProgress {
			in.WIPLimit = demoBoardWIP
		}
		cols = append(cols, in)
		if _, ok := byCategory[c.Category]; !ok {
			byCategory[c.Category] = c.ID
		}
	}
	if _, err := svc.UpdateSettings(s.ctx, actor, projectID, trackerapp.SettingsUpdate{Version: cur.Version,
		Provider: cur.Settings.Provider, Key: demoBoardKey, AutoRunColumnID: cur.Settings.AutoRunColumnID,
		StateMap: cur.Settings.StateMap, Columns: cols}); err != nil {
		return nil, fmt.Errorf("WIP limit: %w", err)
	}

	labels := map[string]string{}
	for _, l := range demoBoardLabels {
		saved, err := svc.SaveLabel(s.ctx, actor, projectID, "", l.Name, l.Color)
		if err != nil {
			return nil, fmt.Errorf("label %s: %w", l.Name, err)
		}
		labels[l.Name] = saved.ID
	}

	for _, c := range demoCards {
		s.clk.Add(17 * time.Minute)
		in := tracker.IssueInput{Title: c.Title, Description: c.Text, Priority: c.Priority, BlockedNote: c.Note}
		switch c.Assignee {
		case "":
		case "agent":
			in.Assignee = tracker.AssigneeAgent
		default:
			u, err := dir.ByLogin(s.ctx, c.Assignee)
			if err != nil {
				return nil, fmt.Errorf("assignee %s: %w", c.Assignee, err)
			}
			in.Assignee = tracker.UserAssignee(u.ID)
		}
		for _, l := range c.Labels {
			in.Labels = append(in.Labels, labels[l])
		}
		if c.Estimate > 0 {
			in.EstimateMinutes = &c.Estimate
		}
		d, err := svc.CreateIssue(s.ctx, actor, trackerapp.CreateIssue{ProjectID: projectID, ColumnID: byCategory[c.Column], Input: in})
		if err != nil {
			return nil, fmt.Errorf("card %q: %w", c.Title, err)
		}
		s.cards[c.Title] = demoCardRef{ID: d.Issue.ID, Key: d.Key}
	}
	for _, b := range demoBlocks {
		if err := svc.AddLink(s.ctx, actor, s.cards[b[0]].Key, "blocks", s.cards[b[1]].Key); err != nil {
			return nil, fmt.Errorf("link %s -> %s: %w", b[0], b[1], err)
		}
	}
	done := s.clk.Now()
	return func() error {
		defer s.clk.Set(s.clk.Now())
		s.clk.Set(done)
		return s.cardStory(svc, dir, projectID)
	}, nil
}

// cardStory fills demoStoryCard: its previous run is the finished task of the same title.
func (s *demoSeeder) cardStory(svc *trackerapp.Service, dir userDirectory, projectID string) error {
	key := s.cards[demoStoryCard].Key
	owner := projects.Actor{UserID: s.owner.UserID, Login: s.owner.Login, Owner: true}
	card, err := svc.Issue(s.ctx, owner, key)
	if err != nil {
		return err
	}
	var taskID string
	for _, id := range s.tasks {
		t, err := s.wf.Task(s.ctx, id)
		if err != nil {
			return err
		}
		if t.ProjectID == projectID && t.Title == demoStoryCard {
			taskID = t.ID
		}
	}
	if taskID == "" {
		return fmt.Errorf("no finished task %q", demoStoryCard)
	}
	say := func(login, text string) error {
		u, err := dir.ByLogin(s.ctx, login)
		if err != nil {
			return fmt.Errorf("comment by %s: %w", login, err)
		}
		_, err = svc.AddComment(s.ctx, projects.Actor{UserID: u.ID, Login: login}, key, text)
		return err
	}
	// The agent's start and note, as Run with agent and the workflow's write-back leave them.
	s.clk.Add(3 * time.Hour)
	if err := svc.Repo.AppendEvents(s.ctx, []tracker.IssueEvent{{IssueID: card.Issue.ID, At: s.clk.Now(),
		Actor: string(tracker.UserAssignee(s.owner.UserID)), Field: tracker.EventRun, New: taskID}}); err != nil {
		return err
	}
	s.clk.Add(50 * time.Minute)
	if err := svc.Repo.SaveComment(s.ctx, tracker.Comment{ID: s.ids.Next(), IssueID: card.Issue.ID,
		AuthorKind: tracker.AuthorAgent, TaskID: taskID, CreatedAt: s.clk.Now(),
		Body: "Merged into `dev`: the order page shows a **refund status card** with the state and its date.\n\n" +
			"- Tests: 14 passed\n- Not covered: the decline reason, the API does not return it yet"}); err != nil {
		return err
	}
	s.clk.Add(19 * time.Hour)
	if err := say("anna.k", "The card looks good. I reopened it for the decline reason: the API returns "+
		"`refund.decline_reason` since yesterday."); err != nil {
		return err
	}
	s.clk.Add(40 * time.Minute)
	if err := say("ivan.p", "The reasons and their texts are in the attached list."); err != nil {
		return err
	}
	if err := svc.AddLink(s.ctx, owner, key, "relates", s.cards[demoStoryRelated].Key); err != nil {
		return err
	}
	store := workflowfiles.Store{Files: attachfs.Store{Root: s.inst.Dir.Join(workflowfiles.Dir)}}
	svc.AttachmentRows, svc.Files = trackerdb.New(s.inst.DB), store
	svc.Intake = workflowfiles.Intake{Workflow: s.wf, Store: store}
	_, err = svc.UploadAttachment(s.ctx, owner, key, "decline-reasons.md", strings.NewReader(
		"# Decline reasons\n\n- expired: The refund window has closed\n- duplicate: This payment was already refunded\n"))
	return err
}

package app

import (
	"cmp"
	"context"
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"time"

	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// Blockers (KIN-244, RFC KB KIN-A-34 §4): who and where blocks which task. A derived read model: the workflow says
// what holds its tasks (WorkBlockers), the cards add their open blocked-by links and a blocked column; nothing is
// stored. It covers local and YouTrack projects (the latter have no links and no columns here).

// BlockerKind is what holds a task or card: a workflow kind (workflow/app.BlockerKind) or one of the card's own.
type BlockerKind string

// The card's own blockers.
const (
	BlockerDependency BlockerKind = "dependency" // a blocked-by link to a card that is not done
	BlockerManual     BlockerKind = "manual"     // the card sits in a blocked column, for its note
)

// BlockerAction is what to do about a blocker; the UI translates the code.
type BlockerAction string

// Blocker actions.
const (
	ActionWait           BlockerAction = "wait" // nothing: it ends by itself
	ActionApprovePlan    BlockerAction = "approve_plan"
	ActionAnswerDecision BlockerAction = "answer_decision" // answer the agent's question (KIN-568)
	ActionApproveScope   BlockerAction = "approve_scope"
	ActionApproveMerge   BlockerAction = "approve_merge"
	ActionResumeCI       BlockerAction = "resume_ci" // fix CI, then resume the task
	ActionAddCI          BlockerAction = "add_ci"    // add CI and resume, or the Owner merges without it
	ActionRetryMerge     BlockerAction = "retry_merge"
	ActionFixPullRequest BlockerAction = "fix_pull_request" // repair the GitHub access, or cancel the task
	ActionStartRunner    BlockerAction = "start_runner"
	ActionEnableRunner   BlockerAction = "enable_runner"
	ActionAddRunner      BlockerAction = "add_runner"   // add one, or give one the missing CLI or capabilities
	ActionInstallTool    BlockerAction = "install_tool" // install the missing tools on a runner of the project (KIN-405)
	// ActionFixSDKInstall: a runner could not install an SDK by itself; the blocker's code says what to fix on it.
	ActionFixSDKInstall  BlockerAction = "fix_sdk_install"
	ActionRestoreCLI     BlockerAction = "restore_cli"
	ActionEnableAgent    BlockerAction = "enable_agent"
	ActionCheckNetwork   BlockerAction = "check_network"
	ActionPlanTask       BlockerAction = "plan_task"
	ActionReviewFindings BlockerAction = "review_findings" // read the findings, then retry or close
	ActionRetryTask      BlockerAction = "retry_task"
	ActionFinishIssue    BlockerAction = "finish_issue"  // finish the blocking card
	ActionUnblockIssue   BlockerAction = "unblock_issue" // settle the note, move the card on
)

// Who must act.
const (
	WhoOwner  = "owner"  // the platform Owner
	WhoRole   = "role"   // ID project_admin: a project admin (or the Owner)
	WhoUser   = "user"   // ID the user, Label their login
	WhoAgent  = "agent"  // the AI agent works on the blocking card
	WhoIssue  = "issue"  // ID the key of a blocking card nobody is assigned to
	WhoSystem = "system" // nobody: it ends by itself
	// WhoTaskWorker: whoever works on the task — the Owner, a project admin, or its author while they may start agents.
	WhoTaskWorker = "task_worker"
)

// BlockerWho is who can lift a blocker.
type BlockerWho struct {
	Kind  string
	ID    string
	Label string
}

// WorkBlocker is something that holds a workflow task, as the workflow reports it.
type WorkBlocker struct {
	ID            string // stable while the same thing holds the task
	Kind          BlockerKind
	ProjectID     string
	TaskID        string
	TaskTitle     string
	TaskState     string
	IssueProvider string // youtrack | local | "" (a manual task)
	IssueKey      string
	CardID        string // the local card's id
	TaskCreatedBy string // who started the task: they may answer its question while they may start agents
	StepKey       string
	StepTitle     string
	ApprovalID    string
	RunnerID      string
	Agent         string
	Since         time.Time
	Detail        string
	RetryAt       *time.Time
	NeedsOwner    bool // a wait that normally ends by itself does not
	Planned       bool // the task has a plan
	// MissingTools (no_runner, KIN-405): the known tools no runner of the project has; LackingRunners: the project's
	// online runners without some of them.
	MissingTools   []string
	LackingRunners []BlockerRunner
	// SDK (sdk_install_failed): the SDK the runner RunnerID could not install, and why.
	SDK *BlockerSDK
}

// BlockerSDK is a failed SDK install: the SDK ("go", "node"; "" when the runner named none the platform installs), the
// version it was to be ("" when none was chosen) and the fixed failure code.
type BlockerSDK struct {
	Name    string
	Version string
	Code    string
}

// BlockerRunner is a runner a blocker names, with the tools it lacks and its reported system (GOOS, WSL2).
type BlockerRunner struct {
	ID      string
	Name    string
	Missing []string
	OS      string
	WSL     bool
}

// WorkBlockers is the workflow's part (adapter in internal/tracker/adapters/workflow). Trusted: the caller checked
// access to the projects.
type WorkBlockers interface {
	WorkBlockers(ctx context.Context, projectIDs []string) ([]WorkBlocker, error)
	// Answerable reports, by task id, which of the question blockers a may answer: the rule the answer itself is
	// checked by (KIN-591).
	Answerable(ctx context.Context, a projects.Actor, questions []WorkBlocker) (map[string]bool, error)
}

// BlockerCard is a card with its column's category.
type BlockerCard struct {
	domain.Issue
	Category domain.Category
	// BlockedSince is when a card in a blocked column entered it (zero: not recorded).
	BlockedSince time.Time
}

// BlockerRepository reads the cards' part in a fixed number of queries (none per card).
type BlockerRepository interface {
	// ProjectKeys returns the projects' tracker provider and key (projects without tracker settings are left out).
	ProjectKeys(ctx context.Context, projectIDs []string) (map[string]domain.Settings, error)
	// OpenBlocks lists the projects' blocks links whose both ends are not done, oldest first.
	OpenBlocks(ctx context.Context, projectIDs []string) ([]domain.Link, error)
	// BlockerCards loads the projects' cards in blocked columns or at an end of OpenBlocks, and the cards with ids
	// (no descriptions).
	BlockerCards(ctx context.Context, projectIDs, ids []string) ([]BlockerCard, error)
}

// VisibleProject is a project the caller sees.
type VisibleProject struct {
	ID      string
	Name    string
	Manager bool // the caller may manage its AI work: the Owner or a project admin
}

// ProjectLister lists the projects an actor sees (the projects context).
type ProjectLister interface {
	VisibleProjects(ctx context.Context, a projects.Actor) ([]VisibleProject, error)
}

// BlockerIssue is a card a blocker names.
type BlockerIssue struct {
	Key   string
	Title string
}

// BlockerRoot is the card at the far end of a chain of blocked-by links: what to start with.
type BlockerRoot struct {
	BlockerIssue
	Who  BlockerWho  // who must act on it: its own blocker's who, else its assignee
	Kind BlockerKind // its own blocker ("": nothing but unfinished work)
}

// Blocker is one answer to "who and where blocks this task".
type Blocker struct {
	WorkBlocker // Kind, the task and its issue, Since, Detail, …; a card without a task has no TaskID
	ProjectName string
	Title       string // the card's or the task's
	Priority    domain.Priority
	Who         BlockerWho
	Action      BlockerAction
	Href        string // where to act, in the web UI
	// BlockedBy, Chain and Root are a dependency's: the blocking card, the keys from it up to the root blocker (at
	// most MaxBlockerChain, the root always last; ChainLength counts all of them) and the root.
	BlockedBy   *BlockerIssue
	Chain       []string
	ChainLength int
	Root        *BlockerRoot
	// Impact is how many tasks it holds up: the blocked one and the open cards waiting behind it.
	Impact int
	// Actionable: it waits for the caller. Mine: that, or the blocked card is assigned to the caller.
	Actionable bool
	Mine       bool

	assignee domain.Assignee
}

const (
	// MaxBlockers bounds one response.
	MaxBlockers = 500
	// MaxBlockerChain bounds the keys of one chain.
	MaxBlockerChain = 20
)

// Sort orders of the list.
const (
	SortAge    = "age"    // the longest blocked first (default)
	SortImpact = "impact" // the ones that hold up the most tasks first
)

// BlockerQuery is GET /api/blockers's filter; empty fields do not filter.
type BlockerQuery struct {
	ProjectID string
	IssueKey  string
	TaskID    string
	Kinds     []BlockerKind
	Who       string // a Who… kind
	Mine      bool
	Sort      string
}

// BlockerSummary counts the blockers in scope (project, issue, task) before the other filters.
type BlockerSummary struct {
	Total  int
	Mine   int
	ByKind map[BlockerKind]int
	ByWho  map[string]int
}

// BlockerList is GET /api/blockers.
type BlockerList struct {
	GeneratedAt time.Time
	Blockers    []Blocker
	Summary     BlockerSummary
	Truncated   bool
}

// Blockers is the blockers read model.
type Blockers struct {
	Repo     BlockerRepository
	Work     WorkBlockers
	Projects ProjectLister
	People   People
	Now      func() time.Time
}

// blockerRule is who lifts a kind, what they do and where.
type blockerRule struct {
	who    string
	action BlockerAction
	// href is the page ({task}, {approval}, {runner}); an Owner-only page is replaced by the task's for others.
	href      string
	ownerPage bool
}

const taskPage = "/tasks/{task}"

// blockerRules covers every workflow kind (a test compares it with the workflow's list).
var blockerRules = map[BlockerKind]blockerRule{
	"decision":               {WhoTaskWorker, ActionAnswerDecision, taskPage, false},
	"approval_plan":          {WhoOwner, ActionApprovePlan, "/approvals/{approval}", false},
	"approval_scope":         {WhoOwner, ActionApproveScope, "/approvals/{approval}", false},
	"approval_merge":         {WhoOwner, ActionApproveMerge, "/approvals/{approval}", false},
	"ci_failing":             {WhoRole, ActionResumeCI, taskPage + "#ci", false},
	"ci_no_checks":           {WhoRole, ActionAddCI, taskPage + "#ci", false},
	"merge_failed":           {WhoRole, ActionRetryMerge, taskPage + "#ci", false},
	"pr_failed":              {WhoRole, ActionFixPullRequest, taskPage + "#ci", false},
	"runner_offline":         {WhoOwner, ActionStartRunner, "/runners", true},
	"runner_disabled":        {WhoOwner, ActionEnableRunner, "/runners", true},
	"pinned_runner_offline":  {WhoOwner, ActionStartRunner, "/runners/{runner}", true},
	"pinned_runner_disabled": {WhoOwner, ActionEnableRunner, "/runners/{runner}", true},
	"runner_lost":            {WhoOwner, ActionStartRunner, "/runners/{runner}", true},
	"no_runner":              {WhoOwner, ActionAddRunner, "/runners", true},
	"sdk_install_failed":     {WhoOwner, ActionFixSDKInstall, "/runners/{runner}", true},
	"runners_at_limit":       {WhoSystem, ActionWait, "/runners", true},
	"cli_limit":              {WhoSystem, ActionWait, "/agents", true},
	"agent_unavailable":      {WhoOwner, ActionEnableAgent, "/agents", true},
	"network":                {WhoSystem, ActionWait, "/network", true},
	"planning_queued":        {WhoSystem, ActionWait, taskPage, false},
	"plan_needed":            {WhoRole, ActionPlanTask, taskPage, false},
	"review_findings":        {WhoRole, ActionReviewFindings, taskPage, false},
	"failed":                 {WhoRole, ActionRetryTask, taskPage, false},
}

// KnownBlockerKind reports a kind the list may be filtered by.
func KnownBlockerKind(k BlockerKind) bool {
	_, ok := blockerRules[k]
	return ok || k == BlockerDependency || k == BlockerManual
}

// roleAdmin: a project admin (or the Owner).
var roleAdmin = BlockerWho{Kind: WhoRole, ID: string(projects.RoleProjectAdmin)}

// resolve sets who lifts a workflow blocker, what they do and where.
func (b *Blocker) resolve(owner bool) {
	r, ok := blockerRules[b.Kind]
	if !ok {
		r = blockerRule{WhoRole, ActionRetryTask, taskPage, false}
	}
	b.Who, b.Action = BlockerWho{Kind: r.who}, r.action
	if r.who == WhoRole {
		b.Who = roleAdmin
	}
	switch {
	case b.Kind == "cli_limit" && b.NeedsOwner:
		b.Who, b.Action = BlockerWho{Kind: WhoOwner}, ActionRestoreCLI
	case b.Kind == "network" && b.NeedsOwner:
		b.Who, b.Action = BlockerWho{Kind: WhoOwner}, ActionCheckNetwork
	case b.Kind == "failed" && !b.Planned:
		b.Action = ActionPlanTask
	case b.Kind == "no_runner" && len(b.MissingTools) > 0:
		b.Action = ActionInstallTool
		if len(b.LackingRunners) == 1 { // the one place to install it
			r.href, b.RunnerID = "/runners/{runner}", b.LackingRunners[0].ID
		}
	}
	if !owner && len(b.LackingRunners) > 0 { // a runner's host name is the Owner's to see
		b.LackingRunners = slices.Clone(b.LackingRunners)
		for i := range b.LackingRunners {
			b.LackingRunners[i].Name = ""
		}
	}
	b.Href = r.href
	if r.ownerPage && !owner || strings.Contains(r.href, "{approval}") && b.ApprovalID == "" {
		b.Href = taskPage
	}
	b.Href = strings.NewReplacer("{task}", b.TaskID, "{approval}", b.ApprovalID, "{runner}", b.RunnerID).Replace(b.Href)
}

// List is GET /api/blockers: the blockers of the projects the actor sees. A project they do not see is
// domain.ErrNotFound.
func (s *Blockers) List(ctx context.Context, a projects.Actor, q BlockerQuery) (BlockerList, error) {
	if q.Sort != "" && q.Sort != SortAge && q.Sort != SortImpact {
		return BlockerList{}, &domain.ValidationError{Field: "sort", Code: "sort_unknown"}
	}
	for _, k := range q.Kinds {
		if !KnownBlockerKind(k) {
			return BlockerList{}, &domain.ValidationError{Field: "kind", Code: "blocker_kind_unknown"}
		}
	}
	if q.Who != "" && !slices.Contains([]string{WhoOwner, WhoRole, WhoUser, WhoAgent, WhoIssue, WhoSystem, WhoTaskWorker}, q.Who) {
		return BlockerList{}, &domain.ValidationError{Field: "who", Code: "blocker_who_unknown"}
	}
	visible, err := s.Projects.VisibleProjects(ctx, a)
	if err != nil {
		return BlockerList{}, err
	}
	byID := make(map[string]VisibleProject, len(visible))
	ids := make([]string, 0, len(visible))
	for _, p := range visible {
		if q.ProjectID == "" || p.ID == q.ProjectID {
			byID[p.ID] = p
			ids = append(ids, p.ID)
		}
	}
	if q.ProjectID != "" && len(ids) == 0 {
		return BlockerList{}, domain.ErrNotFound
	}
	all, err := s.collect(ctx, ids, a.Owner)
	if err != nil {
		return BlockerList{}, err
	}
	answer, err := s.answerable(ctx, a, all)
	if err != nil {
		return BlockerList{}, err
	}
	out := BlockerList{GeneratedAt: s.Now().UTC(), Blockers: []Blocker{},
		Summary: BlockerSummary{ByKind: map[BlockerKind]int{}, ByWho: map[string]int{}}}
	for _, b := range all {
		if q.IssueKey != "" && !strings.EqualFold(b.IssueKey, q.IssueKey) || q.TaskID != "" && b.TaskID != q.TaskID {
			continue
		}
		p := byID[b.ProjectID]
		b.ProjectName = p.Name
		switch b.Who.Kind {
		case WhoOwner:
			b.Actionable = a.Owner
		case WhoRole:
			b.Actionable = p.Manager
		case WhoUser:
			b.Actionable = b.Who.ID == a.UserID
		case WhoTaskWorker:
			b.Actionable = answer[b.TaskID]
		}
		b.Mine = b.Actionable || b.assignee == domain.UserAssignee(a.UserID)
		out.Summary.Total++
		out.Summary.ByKind[b.Kind]++
		out.Summary.ByWho[b.Who.Kind]++
		if b.Mine {
			out.Summary.Mine++
		}
		if q.Mine && !b.Mine || q.Who != "" && b.Who.Kind != q.Who || len(q.Kinds) > 0 && !slices.Contains(q.Kinds, b.Kind) {
			continue
		}
		out.Blockers = append(out.Blockers, b)
	}
	slices.SortFunc(out.Blockers, func(x, y Blocker) int {
		age, impact := x.Since.Compare(y.Since), cmp.Compare(y.Impact, x.Impact)
		if q.Sort == SortImpact {
			return cmp.Or(impact, age, strings.Compare(x.ID, y.ID))
		}
		return cmp.Or(age, impact, strings.Compare(x.ID, y.ID))
	})
	if len(out.Blockers) > MaxBlockers {
		out.Blockers, out.Truncated = out.Blockers[:MaxBlockers], true
	}
	return out, nil
}

// HeldTasks tells which of the projects' tasks something holds, and whether that waits for a person (KIN-627): the
// workflow's part of the list, by the same rules. A card's links and note do not hold the task's work. Trusted: the
// caller checked that its user sees the projects.
func (s *Blockers) HeldTasks(ctx context.Context, projectIDs []string) (map[string]bool, error) {
	work, err := s.Work.WorkBlockers(ctx, projectIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(work))
	for _, w := range work {
		b := Blocker{WorkBlocker: w}
		b.resolve(false)
		out[w.TaskID] = out[w.TaskID] || b.Who.Kind != WhoSystem
	}
	return out, nil
}

// answerable asks the workflow, once, which of the questions among the blockers the actor may answer.
func (s *Blockers) answerable(ctx context.Context, a projects.Actor, all []Blocker) (map[string]bool, error) {
	var questions []WorkBlocker
	for _, b := range all {
		if b.Who.Kind == WhoTaskWorker {
			questions = append(questions, b.WorkBlocker)
		}
	}
	if len(questions) == 0 {
		return nil, nil
	}
	return s.Work.Answerable(ctx, a, questions)
}

// collect derives every blocker of the projects, in no particular order; owner: the links may lead to Owner pages.
func (s *Blockers) collect(ctx context.Context, projectIDs []string, owner bool) ([]Blocker, error) {
	if len(projectIDs) == 0 {
		return nil, nil
	}
	work, err := s.Work.WorkBlockers(ctx, projectIDs)
	if err != nil {
		return nil, err
	}
	return s.combine(ctx, projectIDs, work, owner)
}

// combine adds the cards' own blockers to the workflow's.
func (s *Blockers) combine(ctx context.Context, projectIDs []string, work []WorkBlocker, owner bool) ([]Blocker, error) {
	settings, err := s.Repo.ProjectKeys(ctx, projectIDs)
	if err != nil {
		return nil, fmt.Errorf("blockers: %w", err)
	}
	var local []string
	for _, id := range projectIDs {
		if settings[id].Provider == domain.ProviderLocal {
			local = append(local, id)
		}
	}
	var links []domain.Link
	if len(local) > 0 {
		if links, err = s.Repo.OpenBlocks(ctx, local); err != nil {
			return nil, fmt.Errorf("blockers: %w", err)
		}
	}
	var workCards []string
	for _, w := range work {
		if w.CardID != "" {
			workCards = append(workCards, w.CardID)
		}
	}
	list, err := s.Repo.BlockerCards(ctx, local, uniq(workCards))
	if err != nil {
		return nil, fmt.Errorf("blockers: %w", err)
	}
	c := &collector{settings: settings, cards: make(map[string]BlockerCard, len(list)),
		graph: domain.NewBlockGraph(links)}
	var users []string
	for _, card := range list {
		c.cards[card.ID] = card
		users = append(users, card.Assignee.UserID(), card.CreatedBy)
	}
	if users = uniq(users); len(users) > 0 {
		if c.names, err = s.People.Names(ctx, users); err != nil {
			return nil, err
		}
	}
	c.work(work, owner)
	c.manual(list, links)
	c.own = make(map[string]*Blocker, len(c.out))
	for i := range c.out { // c.out grows only after the last use of own
		if b := &c.out[i]; b.CardID != "" && c.own[b.CardID] == nil {
			c.own[b.CardID] = b
		}
	}
	return append(c.out, c.dependencies(links)...), nil
}

// collector turns one read of the records into blockers.
type collector struct {
	settings map[string]domain.Settings
	cards    map[string]BlockerCard
	names    map[string]string
	graph    *domain.BlockGraph
	out      []Blocker
	own      map[string]*Blocker // card -> its first blocker other than a link
}

func (c *collector) key(card BlockerCard) string {
	return card.Key(c.settings[card.ProjectID].Key).String()
}

func (c *collector) user(id string) BlockerWho {
	return BlockerWho{Kind: WhoUser, ID: id, Label: c.names[id]}
}

// works is who finishes a card: its assignee, or whoever takes it.
func (c *collector) works(card BlockerCard) BlockerWho {
	switch {
	case card.Assignee.IsAgent():
		return BlockerWho{Kind: WhoAgent}
	case card.Assignee.UserID() != "":
		return c.user(card.Assignee.UserID())
	}
	return BlockerWho{Kind: WhoIssue, ID: c.key(card)}
}

// card fills what a blocker says of its card.
func (c *collector) card(b *Blocker, card BlockerCard) {
	b.ProjectID, b.CardID, b.IssueProvider, b.IssueKey = card.ProjectID, card.ID, string(domain.ProviderLocal), c.key(card)
	b.Title, b.Priority, b.assignee = card.Title, card.Priority, card.Assignee
	b.Impact = 1 + c.graph.HoldsUp(card.ID)
}

func (c *collector) work(work []WorkBlocker, owner bool) {
	for _, w := range work {
		b := Blocker{WorkBlocker: w, Title: w.TaskTitle, Impact: 1}
		if card, ok := c.cards[w.CardID]; ok {
			if card.Category == domain.CategoryDone && terminalState(w.TaskState) {
				continue // someone closed the card: its failed task holds nothing
			}
			c.card(&b, card)
		}
		b.resolve(owner)
		c.out = append(c.out, b)
	}
}

// manual: a card someone put into a blocked column, with a note or without any other reason to be there (the agent
// moves the card of a blocked task there too).
func (c *collector) manual(cards []BlockerCard, links []domain.Link) {
	explained := map[string]bool{}
	for _, b := range c.out {
		explained[b.CardID] = true
	}
	for _, l := range links {
		explained[l.To] = true
	}
	for _, card := range cards {
		if card.Category != domain.CategoryBlocked || c.settings[card.ProjectID].Provider != domain.ProviderLocal ||
			card.BlockedNote == "" && explained[card.ID] {
			continue
		}
		b := Blocker{WorkBlocker: WorkBlocker{ID: string(BlockerManual) + "/" + card.ID, Kind: BlockerManual,
			Since: card.BlockedSince, Detail: card.BlockedNote}, Action: ActionUnblockIssue}
		if b.Since.IsZero() {
			b.Since = card.CreatedAt
		}
		c.card(&b, card)
		if b.Who = c.works(card); b.Who.Kind != WhoUser && card.CreatedBy != "" {
			b.Who = c.user(card.CreatedBy) // a person put it there; the agent does not lift it
		}
		b.Href = "/issues/" + b.IssueKey
		c.out = append(c.out, b)
	}
}

func (c *collector) dependencies(links []domain.Link) []Blocker {
	var out []Blocker
	for _, l := range links {
		to, ok1 := c.cards[l.To]
		from, ok2 := c.cards[l.From]
		if !ok1 || !ok2 {
			continue // moved on between the reads
		}
		b := Blocker{WorkBlocker: WorkBlocker{ID: string(BlockerDependency) + "/" + to.ID + "/" + from.ID,
			Kind: BlockerDependency, Since: l.CreatedAt}, Who: c.works(from), Action: ActionFinishIssue,
			BlockedBy: &BlockerIssue{Key: c.key(from), Title: from.Title}}
		b.Href = "/issues/" + b.BlockedBy.Key
		c.card(&b, to)
		chain := c.graph.Chain(from.ID)
		b.ChainLength = len(chain)
		last := chain[len(chain)-1]
		if len(chain) > MaxBlockerChain {
			chain = append(chain[:MaxBlockerChain-1:MaxBlockerChain-1], last)
		}
		for _, id := range chain {
			if card, ok := c.cards[id]; ok {
				b.Chain = append(b.Chain, c.key(card))
			}
		}
		if root, ok := c.cards[last]; ok {
			b.Root = &BlockerRoot{BlockerIssue: BlockerIssue{Key: c.key(root), Title: root.Title}, Who: c.works(root)}
			if own := c.own[last]; own != nil {
				b.Root.Who, b.Root.Kind = own.Who, own.Kind
			}
		}
		out = append(out, b)
	}
	return out
}

// onCards returns what the project's cards show of their blockers, by card id (who, but no links: they depend on the
// viewer), and a stamp of the workflow's part. Trusted: the board checked access.
func (s *Blockers) onCards(ctx context.Context, projectID string) (map[string][]Blocker, string, error) {
	work, err := s.Work.WorkBlockers(ctx, []string{projectID})
	if err != nil {
		return nil, "", err
	}
	all, err := s.combine(ctx, []string{projectID}, work, false)
	if err != nil {
		return nil, "", err
	}
	out := map[string][]Blocker{}
	for _, b := range all {
		if b.CardID != "" {
			out[b.CardID] = append(out[b.CardID], b)
		}
	}
	return out, stamp(work), nil
}

// OnIssues returns what holds the tasks of the project's YouTrack issues, by issue id (KIN-378), without links: they depend
// on the viewer. Trusted: the caller checked access.
func (s *Blockers) OnIssues(ctx context.Context, projectID string) (map[string][]Blocker, error) {
	all, err := s.collect(ctx, []string{projectID}, false)
	if err != nil {
		return nil, err
	}
	out := map[string][]Blocker{}
	for _, b := range all {
		if b.CardID == "" && b.IssueKey != "" {
			out[b.IssueKey] = append(out[b.IssueKey], b)
		}
	}
	return out, nil
}

// stamp identifies the workflow's blockers of a board: they change with steps, approvals and the runners' presence,
// none of which bumps the board version.
func stamp(work []WorkBlocker) string {
	h := fnv.New64a()
	for _, w := range work {
		if w.CardID != "" {
			_, _ = fmt.Fprintf(h, "%s|%s|%d|%t\n", w.CardID, w.ID, w.Since.UnixNano(), w.NeedsOwner)
		}
	}
	return strconv.FormatUint(h.Sum64(), 36)
}

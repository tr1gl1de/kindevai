package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

var blockersNow = time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)

type fakeBlockerRepo struct {
	keys  map[string]domain.Settings
	links []domain.Link
	cards []BlockerCard
}

func (f *fakeBlockerRepo) ProjectKeys(context.Context, []string) (map[string]domain.Settings, error) {
	return f.keys, nil
}

func (f *fakeBlockerRepo) OpenBlocks(_ context.Context, projectIDs []string) ([]domain.Link, error) {
	var out []domain.Link
	for _, l := range f.links {
		for _, c := range f.cards {
			if c.ID == l.From && slices.Contains(projectIDs, c.ProjectID) {
				out = append(out, l)
			}
		}
	}
	return out, nil
}

func (f *fakeBlockerRepo) BlockerCards(_ context.Context, projectIDs, ids []string) ([]BlockerCard, error) {
	var out []BlockerCard
	for _, c := range f.cards {
		if slices.Contains(projectIDs, c.ProjectID) || slices.Contains(ids, c.ID) {
			out = append(out, c)
		}
	}
	return out, nil
}

// fakeWork is the workflow: its blockers, and the tasks whose question the caller may answer.
type fakeWork struct {
	list   []WorkBlocker
	answer map[string]bool
}

// Answerable says answer; without one the Owner and the admin may answer everything.
func (f fakeWork) Answerable(_ context.Context, a projects.Actor, questions []WorkBlocker) (map[string]bool, error) {
	if f.answer != nil {
		return f.answer, nil
	}
	out := map[string]bool{}
	for _, q := range questions {
		out[q.TaskID] = a.Owner || a == admin
	}
	return out, nil
}

func (f fakeWork) WorkBlockers(_ context.Context, projectIDs []string) ([]WorkBlocker, error) {
	var out []WorkBlocker
	for _, b := range f.list {
		if slices.Contains(projectIDs, b.ProjectID) {
			out = append(out, b)
		}
	}
	return out, nil
}

// blockerProjects: user id -> project -> manager; the Owner sees p1 (local) and yt (YouTrack).
type blockerProjects map[string]map[string]bool

func (f blockerProjects) VisibleProjects(_ context.Context, a projects.Actor) ([]VisibleProject, error) {
	if a.Owner {
		return []VisibleProject{{ID: "p1", Name: "Demo", Manager: true}, {ID: "yt", Name: "Legacy", Manager: true}}, nil
	}
	var out []VisibleProject
	for id, manager := range f[a.UserID] {
		out = append(out, VisibleProject{ID: id, Name: id, Manager: manager})
	}
	return out, nil
}

type loginNames struct{ People }

func (loginNames) Names(_ context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range ids {
		out[id] = "login-" + id
	}
	return out, nil
}

func blockerCard(n int, cat domain.Category, assignee domain.Assignee) BlockerCard {
	return BlockerCard{Issue: domain.Issue{ID: fmt.Sprintf("c%d", n), ProjectID: "p1", Number: n, Title: fmt.Sprintf("Card %d", n),
		Priority: domain.PriorityNormal, Assignee: assignee, CreatedBy: "author", CreatedAt: blockersNow.Add(-100 * time.Hour)},
		Category: cat}
}

func blocksLink(from, to int, age time.Duration) domain.Link {
	return domain.Link{From: fmt.Sprintf("c%d", from), To: fmt.Sprintf("c%d", to), Kind: domain.LinkBlocks,
		CreatedAt: blockersNow.Add(-age)}
}

func newBlockers(repo *fakeBlockerRepo, work ...WorkBlocker) *Blockers {
	if repo.keys == nil {
		repo.keys = map[string]domain.Settings{"p1": {ProjectID: "p1", Provider: domain.ProviderLocal, Key: "DEMO"},
			"yt": {ProjectID: "yt", Provider: domain.ProviderYouTrack, Key: "LEG"}}
	}
	return &Blockers{Repo: repo, Work: fakeWork{list: work}, People: loginNames{}, Now: func() time.Time { return blockersNow },
		Projects: blockerProjects{"admin": {"p1": true}, "alice": {"p1": false}, "eve": {"yt": false}}}
}

var (
	blockersOwner = projects.Actor{UserID: "boss", Owner: true}
	alice         = projects.Actor{UserID: "alice"}
	admin         = projects.Actor{UserID: "admin"}
)

func listBlockers(t *testing.T, b *Blockers, a projects.Actor, q BlockerQuery) BlockerList {
	t.Helper()
	l, err := b.List(t.Context(), a, q)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// Who lifts each workflow kind, what they do and where (RFC §4); a member is never sent to an Owner page.
func TestBlockerWhoActionWhere(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		kind            BlockerKind
		edit            func(*WorkBlocker)
		who             string
		action          BlockerAction
		href, adminHref string
	}{
		{"decision", nil, WhoTaskWorker, ActionAnswerDecision, "/tasks/t1", "/tasks/t1"},
		{"approval_plan", nil, WhoOwner, ActionApprovePlan, "/approvals/a1", "/approvals/a1"},
		{"approval_scope", nil, WhoOwner, ActionApproveScope, "/approvals/a1", "/approvals/a1"},
		{"approval_merge", nil, WhoOwner, ActionApproveMerge, "/approvals/a1", "/approvals/a1"},
		{"approval_plan", func(w *WorkBlocker) { w.ApprovalID = "" }, WhoOwner, ActionApprovePlan, "/tasks/t1", "/tasks/t1"},
		{"ci_failing", nil, WhoRole, ActionResumeCI, "/tasks/t1#ci", "/tasks/t1#ci"},
		{"ci_no_checks", nil, WhoRole, ActionAddCI, "/tasks/t1#ci", "/tasks/t1#ci"},
		{"merge_failed", nil, WhoRole, ActionRetryMerge, "/tasks/t1#ci", "/tasks/t1#ci"},
		{"pr_failed", nil, WhoRole, ActionFixPullRequest, "/tasks/t1#ci", "/tasks/t1#ci"},
		{"runner_offline", nil, WhoOwner, ActionStartRunner, "/runners", "/tasks/t1"},
		{"runner_disabled", nil, WhoOwner, ActionEnableRunner, "/runners", "/tasks/t1"},
		{"pinned_runner_offline", nil, WhoOwner, ActionStartRunner, "/runners/r1", "/tasks/t1"},
		{"pinned_runner_disabled", nil, WhoOwner, ActionEnableRunner, "/runners/r1", "/tasks/t1"},
		{"runner_lost", nil, WhoOwner, ActionStartRunner, "/runners/r1", "/tasks/t1"},
		{"no_runner", nil, WhoOwner, ActionAddRunner, "/runners", "/tasks/t1"},
		// KIN-405: a tool no runner has: install it, on the one runner that lacks it (or any of the project's).
		{"no_runner", func(w *WorkBlocker) {
			w.MissingTools, w.LackingRunners = []string{"node"}, []BlockerRunner{{ID: "r7", Name: "box", Missing: []string{"node"}}}
		}, WhoOwner, ActionInstallTool, "/runners/r7", "/tasks/t1"},
		{"no_runner", func(w *WorkBlocker) {
			w.MissingTools = []string{"node"}
			w.LackingRunners = []BlockerRunner{{ID: "r7", Missing: []string{"node"}}, {ID: "r8", Missing: []string{"node"}}}
		}, WhoOwner, ActionInstallTool, "/runners", "/tasks/t1"},
		// A runner could not install an SDK by itself: the Owner fixes what the code names, on that runner's page.
		{"sdk_install_failed", func(w *WorkBlocker) {
			w.NeedsOwner, w.SDK = true, &BlockerSDK{Name: "go", Version: "1.24.0", Code: "verification"}
		}, WhoOwner, ActionFixSDKInstall, "/runners/r1", "/tasks/t1"},
		{"runners_at_limit", nil, WhoSystem, ActionWait, "/runners", "/tasks/t1"},
		{"cli_limit", nil, WhoSystem, ActionWait, "/agents", "/tasks/t1"},
		{"cli_limit", func(w *WorkBlocker) { w.NeedsOwner = true }, WhoOwner, ActionRestoreCLI, "/agents", "/tasks/t1"},
		{"agent_unavailable", nil, WhoOwner, ActionEnableAgent, "/agents", "/tasks/t1"},
		{"network", nil, WhoSystem, ActionWait, "/network", "/tasks/t1"},
		{"network", func(w *WorkBlocker) { w.NeedsOwner = true }, WhoOwner, ActionCheckNetwork, "/network", "/tasks/t1"},
		{"planning_queued", nil, WhoSystem, ActionWait, "/tasks/t1", "/tasks/t1"},
		{"plan_needed", nil, WhoRole, ActionPlanTask, "/tasks/t1", "/tasks/t1"},
		{"review_findings", nil, WhoRole, ActionReviewFindings, "/tasks/t1", "/tasks/t1"},
		{"failed", nil, WhoRole, ActionRetryTask, "/tasks/t1", "/tasks/t1"},
		{"failed", func(w *WorkBlocker) { w.Planned = false }, WhoRole, ActionPlanTask, "/tasks/t1", "/tasks/t1"},
	} {
		t.Run(fmt.Sprintf("%s-%s", tc.kind, tc.action), func(t *testing.T) {
			t.Parallel()
			w := WorkBlocker{ID: "x", Kind: tc.kind, ProjectID: "p1", TaskID: "t1", TaskTitle: "Task", ApprovalID: "a1",
				RunnerID: "r1", Planned: true, Since: blockersNow}
			if tc.edit != nil {
				tc.edit(&w)
			}
			b := newBlockers(&fakeBlockerRepo{}, w)
			for a, href := range map[projects.Actor]string{blockersOwner: tc.href, admin: tc.adminHref} {
				got := listBlockers(t, b, a, BlockerQuery{}).Blockers
				if len(got) != 1 {
					t.Fatalf("%d blockers", len(got))
				}
				if g := got[0]; g.Who.Kind != tc.who || g.Action != tc.action || g.Href != href || g.Impact != 1 || g.Title != "Task" {
					t.Errorf("%s: who %+v action %s href %s", a.UserID, g.Who, g.Action, g.Href)
				}
				want := tc.who == WhoRole || tc.who == WhoTaskWorker || tc.who == WhoOwner && a.Owner
				if got[0].Actionable != want || got[0].Mine != want {
					t.Errorf("%s: actionable %t mine %t, want %t", a.UserID, got[0].Actionable, got[0].Mine, want)
				}
			}
		})
	}
}

// A card blocked by another names the blocking card, the chain up to the root blocker and who acts on the root; the
// impact counts every open card behind it.
func TestDependencyBlockers(t *testing.T) {
	t.Parallel()
	// DEMO-1 (its agent waits for the Owner) -> 2 (alice) -> 3 -> 4; DEMO-5 (nobody) -> 3.
	repo := &fakeBlockerRepo{cards: []BlockerCard{blockerCard(1, domain.CategoryInProgress, domain.AssigneeAgent),
		blockerCard(2, domain.CategoryTodo, domain.UserAssignee("alice")), blockerCard(3, domain.CategoryTodo, ""),
		blockerCard(4, domain.CategoryBacklog, ""), blockerCard(5, domain.CategoryTodo, "")},
		links: []domain.Link{blocksLink(1, 2, 4*time.Hour), blocksLink(2, 3, 3*time.Hour), blocksLink(5, 3, 2*time.Hour),
			blocksLink(3, 4, time.Hour)}}
	b := newBlockers(repo, WorkBlocker{ID: "approval_plan/t1", Kind: "approval_plan", ProjectID: "p1", TaskID: "t1", CardID: "c1",
		ApprovalID: "a1", Since: blockersNow.Add(-time.Minute)})
	got := map[string]Blocker{}
	for _, x := range listBlockers(t, b, alice, BlockerQuery{}).Blockers {
		got[x.ID] = x
	}
	if len(got) != 5 {
		t.Fatalf("%d blockers: %+v", len(got), got)
	}
	if x := got["approval_plan/t1"]; x.IssueKey != "DEMO-1" || x.Title != "Card 1" || x.Impact != 4 {
		t.Errorf("root's own blocker: %+v", x)
	}
	x := got["dependency/c3/c2"]
	if x.IssueKey != "DEMO-3" || x.BlockedBy.Key != "DEMO-2" || x.Href != "/issues/DEMO-2" || x.Action != ActionFinishIssue ||
		x.Who != (BlockerWho{WhoUser, "alice", "login-alice"}) || !x.Since.Equal(blockersNow.Add(-3*time.Hour)) || x.Impact != 2 {
		t.Errorf("dependency: %+v", x)
	}
	if !slices.Equal(x.Chain, []string{"DEMO-2", "DEMO-1"}) || x.ChainLength != 2 || x.Root == nil || x.Root.Key != "DEMO-1" ||
		x.Root.Kind != "approval_plan" || x.Root.Who.Kind != WhoOwner {
		t.Errorf("chain %v root %+v", x.Chain, x.Root)
	}
	if !x.Actionable || !x.Mine {
		t.Error("alice's unfinished card blocks DEMO-3: it waits for her")
	}
	if x := got["dependency/c3/c5"]; x.Who != (BlockerWho{Kind: WhoIssue, ID: "DEMO-5"}) || x.Root.Kind != "" || x.Mine {
		t.Errorf("unassigned blocker: %+v", x)
	}
	if x := got["dependency/c2/c1"]; x.Who.Kind != WhoAgent || x.Actionable || !x.Mine {
		t.Errorf("alice's own blocked card: %+v", x)
	}
	if x := got["dependency/c4/c3"]; x.ChainLength != 3 || x.Root.Key != "DEMO-1" {
		t.Errorf("long chain: %+v", x)
	}
}

func TestLongChainIsBoundedAndKeepsTheRoot(t *testing.T) {
	t.Parallel()
	repo := &fakeBlockerRepo{}
	for n := 1; n <= 40; n++ {
		repo.cards = append(repo.cards, blockerCard(n, domain.CategoryTodo, ""))
		if n > 1 {
			repo.links = append(repo.links, blocksLink(n-1, n, time.Hour))
		}
	}
	got := listBlockers(t, newBlockers(repo), alice, BlockerQuery{IssueKey: "demo-40"}).Blockers
	if len(got) != 1 {
		t.Fatalf("%d blockers of DEMO-40", len(got))
	}
	if x := got[0]; len(x.Chain) != MaxBlockerChain || x.ChainLength != 39 || x.Chain[0] != "DEMO-39" ||
		x.Chain[MaxBlockerChain-1] != "DEMO-1" || x.Root.Key != "DEMO-1" {
		t.Fatalf("chain %v (%d), root %+v", x.Chain, x.ChainLength, x.Root)
	}
}

// manual: a card in a blocked column with a note, or without any other reason to be there.
func TestManualBlockers(t *testing.T) {
	t.Parallel()
	entered := blockersNow.Add(-time.Hour)
	noted := blockerCard(1, domain.CategoryBlocked, domain.UserAssignee("alice"))
	noted.BlockedNote, noted.BlockedSince = "waiting for the design", entered
	bare := blockerCard(2, domain.CategoryBlocked, domain.AssigneeAgent)
	byAgent := blockerCard(3, domain.CategoryBlocked, domain.AssigneeAgent) // the agent moved its blocked task's card
	repo := &fakeBlockerRepo{cards: []BlockerCard{noted, bare, byAgent, blockerCard(4, domain.CategoryTodo, "")}}
	b := newBlockers(repo, WorkBlocker{ID: "failed/t3", Kind: "failed", ProjectID: "p1", TaskID: "t3", TaskState: "FAILED",
		CardID: "c3", Planned: true, Since: entered})
	l := listBlockers(t, b, alice, BlockerQuery{Kinds: []BlockerKind{BlockerManual}})
	if len(l.Blockers) != 2 || l.Summary.Total != 3 {
		t.Fatalf("%+v", l)
	}
	if x := l.Blockers[1]; x.ID != "manual/c1" || !x.Since.Equal(entered) || x.Detail != "waiting for the design" ||
		x.Who.ID != "alice" || !x.Actionable || x.Href != "/issues/DEMO-1" || x.Action != ActionUnblockIssue {
		t.Errorf("noted: %+v", x)
	}
	if x := l.Blockers[0]; x.ID != "manual/c2" || x.Who.ID != "author" || !x.Since.Equal(bare.CreatedAt) {
		t.Errorf("bare: %+v", x)
	}
}

// A failed task whose card someone closed holds nothing.
func TestClosedCardEndsItsFailure(t *testing.T) {
	t.Parallel()
	repo := &fakeBlockerRepo{cards: []BlockerCard{blockerCard(1, domain.CategoryDone, "")}}
	b := newBlockers(repo, WorkBlocker{ID: "failed/t1", Kind: "failed", ProjectID: "p1", TaskID: "t1", TaskState: "FAILED", CardID: "c1"})
	if l := listBlockers(t, b, admin, BlockerQuery{}); len(l.Blockers) != 0 || l.Summary.Total != 0 {
		t.Fatalf("%+v", l.Blockers)
	}
}

// Members see their projects only; "mine" is every approval for the Owner, for a member what waits for them and
// their own blocked cards.
func TestBlockersAccessAndMine(t *testing.T) {
	t.Parallel()
	repo := &fakeBlockerRepo{cards: []BlockerCard{blockerCard(1, domain.CategoryInProgress, domain.UserAssignee("alice")),
		blockerCard(2, domain.CategoryInProgress, domain.AssigneeAgent)}}
	work := func(id, kind, project, card string) WorkBlocker {
		return WorkBlocker{ID: id, Kind: BlockerKind(kind), ProjectID: project, TaskID: "t-" + id, CardID: card, Planned: true,
			IssueProvider: "youtrack", IssueKey: "LEG-7", Since: blockersNow}
	}
	b := newBlockers(repo, work("1", "approval_plan", "p1", "c1"), work("2", "approval_merge", "p1", "c2"),
		work("3", "approval_plan", "yt", ""), work("4", "failed", "p1", "c2"), work("5", "runners_at_limit", "p1", "c2"), work("6", "decision", "p1", "c2"))
	ids := func(l BlockerList) []string {
		out := []string{}
		for _, x := range l.Blockers {
			out = append(out, x.ID)
		}
		slices.Sort(out)
		return out
	}
	for _, tc := range []struct {
		name  string
		actor projects.Actor
		q     BlockerQuery
		want  []string
	}{
		{"owner sees all", blockersOwner, BlockerQuery{}, []string{"1", "2", "3", "4", "5", "6"}},
		{"owner's are all approvals and failures", blockersOwner, BlockerQuery{Mine: true}, []string{"1", "2", "3", "4", "6"}},
		{"one project", blockersOwner, BlockerQuery{ProjectID: "yt"}, []string{"3"}},
		{"member sees their project", alice, BlockerQuery{}, []string{"1", "2", "4", "5", "6"}},
		{"member's own card", alice, BlockerQuery{Mine: true}, []string{"1"}},
		{"admin retries and may answer the question", admin, BlockerQuery{Mine: true}, []string{"4", "6"}},
		{"other project only", projects.Actor{UserID: "eve"}, BlockerQuery{}, []string{"3"}},
		{"stranger", projects.Actor{UserID: "nobody"}, BlockerQuery{}, []string{}},
		{"kinds", blockersOwner, BlockerQuery{Kinds: []BlockerKind{"failed", "approval_merge"}}, []string{"2", "4"}},
		{"the agent's question (KIN-568)", blockersOwner, BlockerQuery{Kinds: []BlockerKind{"decision"}}, []string{"6"}},
		{"who", blockersOwner, BlockerQuery{Who: WhoSystem}, []string{"5"}},
		{"task", blockersOwner, BlockerQuery{TaskID: "t-4"}, []string{"4"}},
		{"issue", blockersOwner, BlockerQuery{IssueKey: "leg-7"}, []string{"3"}},
	} {
		if got := ids(listBlockers(t, b, tc.actor, tc.q)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
	l := listBlockers(t, b, alice, BlockerQuery{Mine: true})
	if l.Summary.Total != 5 || l.Summary.Mine != 1 || l.Summary.ByKind["failed"] != 1 || l.Summary.ByWho[WhoOwner] != 2 || l.Summary.ByWho[WhoTaskWorker] != 1 {
		t.Errorf("summary %+v", l.Summary)
	}
	if _, err := b.List(t.Context(), alice, BlockerQuery{ProjectID: "yt"}); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("foreign project: %v", err)
	}
	for _, q := range []BlockerQuery{{Sort: "x"}, {Kinds: []BlockerKind{"x"}}, {Who: "x"}} {
		var ve *domain.ValidationError
		if _, err := b.List(t.Context(), alice, q); !errors.As(err, &ve) {
			t.Errorf("%+v: %v", q, err)
		}
	}
}

func TestBlockersSortAndLimit(t *testing.T) {
	t.Parallel()
	repo := &fakeBlockerRepo{cards: []BlockerCard{blockerCard(1, domain.CategoryTodo, ""), blockerCard(2, domain.CategoryTodo, ""),
		blockerCard(3, domain.CategoryTodo, "")}, links: []domain.Link{blocksLink(1, 2, time.Hour), blocksLink(1, 3, time.Hour)}}
	work := []WorkBlocker{{ID: "old", Kind: "failed", ProjectID: "p1", TaskID: "t1", Since: blockersNow.Add(-48 * time.Hour)},
		{ID: "wide", Kind: "failed", ProjectID: "p1", TaskID: "t2", CardID: "c1", Since: blockersNow}}
	b := newBlockers(repo, work...)
	if l := listBlockers(t, b, alice, BlockerQuery{}); l.Blockers[0].ID != "old" || l.Blockers[3].ID != "wide" {
		t.Errorf("by age: %s … %s", l.Blockers[0].ID, l.Blockers[3].ID)
	}
	if l := listBlockers(t, b, alice, BlockerQuery{Sort: SortImpact}); l.Blockers[0].ID != "wide" || l.Blockers[0].Impact != 3 ||
		l.Blockers[1].ID != "old" {
		t.Errorf("by impact: %s (%d), %s", l.Blockers[0].ID, l.Blockers[0].Impact, l.Blockers[1].ID)
	}
	many := make([]WorkBlocker, MaxBlockers+1)
	for i := range many {
		many[i] = WorkBlocker{ID: fmt.Sprint(i), Kind: "failed", ProjectID: "p1", Since: blockersNow}
	}
	if l := listBlockers(t, newBlockers(&fakeBlockerRepo{}, many...), alice, BlockerQuery{}); len(l.Blockers) != MaxBlockers ||
		!l.Truncated || l.Summary.Total != MaxBlockers+1 {
		t.Errorf("limit: %d truncated %t total %d", len(l.Blockers), l.Truncated, l.Summary.Total)
	}
}

// KIN-405: the runners that lack a tool are named to the Owner; a member gets their ids only (host names stay private).
func TestInstallToolBlockerHidesRunnerNamesFromMembers(t *testing.T) {
	t.Parallel()
	w := WorkBlocker{ID: "x", Kind: "no_runner", ProjectID: "p1", TaskID: "t1", TaskTitle: "Task", Planned: true,
		Since: blockersNow, MissingTools: []string{"go", "node"},
		LackingRunners: []BlockerRunner{{ID: "r7", Name: "box.local", Missing: []string{"go"}}}}
	b := newBlockers(&fakeBlockerRepo{}, w)
	if got := listBlockers(t, b, blockersOwner, BlockerQuery{}).Blockers[0]; got.LackingRunners[0].Name != "box.local" ||
		!slices.Equal(got.MissingTools, []string{"go", "node"}) {
		t.Fatalf("owner: %+v", got)
	}
	got := listBlockers(t, b, admin, BlockerQuery{}).Blockers[0]
	if got.LackingRunners[0].Name != "" || got.LackingRunners[0].ID != "r7" || !slices.Equal(got.LackingRunners[0].Missing, []string{"go"}) {
		t.Fatalf("member: %+v", got.LackingRunners)
	}
}

// KIN-591: an agent's question waits for whoever the workflow lets answer it, and for nobody else — the card's assignee
// who may not answer sees it, but not as something to act on.
func TestDecisionBlockerIsActionableForWhoMayAnswer(t *testing.T) {
	t.Parallel()
	work := WorkBlocker{ID: "decision/t1", Kind: "decision", ProjectID: "p1", TaskID: "t1", CardID: "c1",
		TaskCreatedBy: "alice", Since: blockersNow}
	for name, tc := range map[string]struct {
		actor projects.Actor
		may   bool
	}{
		"owner": {blockersOwner, true}, "admin": {admin, true}, "the author": {alice, true}, "the author, starts off": {alice, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			// Its own repo: newBlockers fills in the keys, so one shared by parallel subtests is a data race (KIN-599).
			repo := &fakeBlockerRepo{cards: []BlockerCard{blockerCard(1, domain.CategoryInProgress, domain.UserAssignee("alice"))}}
			b := newBlockers(repo, work)
			b.Work = fakeWork{list: []WorkBlocker{work}, answer: map[string]bool{"t1": tc.may}}
			got := listBlockers(t, b, tc.actor, BlockerQuery{}).Blockers
			if len(got) != 1 {
				t.Fatalf("%+v", got)
			}
			x := got[0]
			if x.Who.Kind != WhoTaskWorker || x.Actionable != tc.may {
				t.Errorf("who %+v actionable %t, want %t", x.Who, x.Actionable, tc.may)
			}
		})
	}
}

// KIN-627: what the task list learns: a task is held, and whether a person lifts it, by the rules of the list above.
func TestHeldTasks(t *testing.T) {
	t.Parallel()
	work := func(task, kind, project string, needsOwner bool) WorkBlocker {
		return WorkBlocker{ID: kind + "/" + task, Kind: BlockerKind(kind), ProjectID: project, TaskID: task, NeedsOwner: needsOwner}
	}
	b := newBlockers(&fakeBlockerRepo{}, work("busy", "runners_at_limit", "p1", false), work("limit", "cli_limit", "p1", false),
		work("login", "cli_limit", "p1", true), work("asks", "decision", "p1", false),
		work("both", "network", "p1", false), work("both", "runner_offline", "p1", false), work("both", "planning_queued", "p1", false),
		work("elsewhere", "failed", "yt", false))
	got, err := b.HeldTasks(t.Context(), []string{"p1"})
	want := map[string]bool{"busy": false, "limit": false, "login": true, "asks": true, "both": true}
	if err != nil || !maps.Equal(got, want) {
		t.Fatalf("held %v %v", got, err)
	}
}

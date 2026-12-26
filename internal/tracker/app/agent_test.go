package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

func newSync(m *memAgentStore) *AgentSync {
	n := 0
	return &AgentSync{Repo: m, NewID: func() string { n++; return "c" + string(rune('0'+n)) }, Now: func() time.Time { return t0 }}
}

// KIN-242 AC: the task's states move its card by the state map (every state, table-driven), with a history
// event by the agent; a cancelled task leaves the card; a project override wins.
func TestTaskStatesMoveTheCardByTheStateMap(t *testing.T) {
	t.Parallel()
	for state, want := range map[string]string{
		"CREATED": "todo", "ANALYZING": "wip", "READY": "wip", "AWAITING_APPROVAL": "wip", "RUNNING": "wip",
		"VERIFYING": "review", "BLOCKED": "blocked", "FAILED": "blocked", "COMPLETED": "done", "CANCELLED": "backlog",
	} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			m := newMemAgentStore(domain.ProviderLocal)
			m.addCard(3, "backlog", domain.AssigneeAgent)
			if err := newSync(m).TaskState(t.Context(), "p1", "DEMO-3", state); err != nil {
				t.Fatal(err)
			}
			if got := m.card("i3").ColumnID; got != want {
				t.Fatalf("card in %s, want %s", got, want)
			}
			if want == "backlog" {
				if len(m.events) != 0 || m.bumps != 1 {
					t.Fatalf("no move: events %v, bumps %d (the board still shows the new task state)", m.events, m.bumps)
				}
				return
			}
			if len(m.events) != 1 || m.events[0].Actor != ActorAgent || m.events[0].Field != "column" ||
				m.events[0].Old != "backlog" || m.events[0].New != want || m.bumps != 1 {
				t.Fatalf("events %+v bumps %d", m.events, m.bumps)
			}
		})
	}
	m := newMemAgentStore(domain.ProviderLocal)
	m.settings["p1"] = func(s domain.Settings) domain.Settings {
		s.StateMap = map[string]domain.Category{"VERIFYING": domain.CategoryInProgress}
		return s
	}(m.settings["p1"])
	m.addCard(3, "todo", domain.AssigneeAgent)
	if err := newSync(m).TaskState(t.Context(), "p1", "DEMO-3", "VERIFYING"); err != nil || m.card("i3").ColumnID != "wip" {
		t.Fatalf("override: card in %s (%v)", m.card("i3").ColumnID, err)
	}
}

// A card a person already put in another column of the target category stays there; the agent never touches a
// YouTrack project's data, nor a key of another project.
func TestCardMoveRespectsTheCategoryAndTheProvider(t *testing.T) {
	t.Parallel()
	m := newMemAgentStore(domain.ProviderLocal)
	m.cols = append(m.cols, domain.Column{ID: "wip-b", ProjectID: "p1", Name: "Doing", Position: 9, Category: domain.CategoryInProgress})
	m.addCard(3, "wip-b", domain.AssigneeAgent)
	s := newSync(m)
	if err := s.TaskState(t.Context(), "p1", "DEMO-3", "RUNNING"); err != nil || m.card("i3").ColumnID != "wip-b" {
		t.Fatalf("card moved within its category: %s (%v)", m.card("i3").ColumnID, err)
	}
	for _, key := range []string{"OTHER-3", "DEMO-9", "KIN-7"} {
		if err := s.TaskState(t.Context(), "p1", key, "COMPLETED"); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if err := s.Comment(t.Context(), "p1", key, "t1", "done"); err != nil {
			t.Fatalf("%s: %v", key, err)
		}
	}
	yt := newMemAgentStore(domain.ProviderYouTrack)
	yt.addCard(3, "todo", domain.AssigneeAgent)
	ys := newSync(yt)
	if err := ys.TaskState(t.Context(), "p1", "DEMO-3", "COMPLETED"); err != nil || yt.card("i3").ColumnID != "todo" {
		t.Fatalf("a youtrack project's card moved: %s (%v)", yt.card("i3").ColumnID, err)
	}
	if err := ys.Comment(t.Context(), "p1", "DEMO-3", "t1", "done"); err != nil || len(yt.comments) != 0 {
		t.Fatalf("a youtrack project's card got a comment: %v (%v)", yt.comments, err)
	}
	if len(m.comments) != 0 || len(m.events) != 0 {
		t.Fatalf("writes for foreign keys: %v %v", m.comments, m.events)
	}
}

// The agent's notes become agent comments of the task, bounded; nothing else on the card changes.
func TestAgentCommentsOnTheCard(t *testing.T) {
	t.Parallel()
	m := newMemAgentStore(domain.ProviderLocal)
	before := m.addCard(3, "wip", domain.AssigneeAgent)
	if err := newSync(m).Comment(t.Context(), "p1", "DEMO-3", "t1", "Plan accepted\n"+strings.Repeat("x", 20<<10)); err != nil {
		t.Fatal(err)
	}
	if len(m.comments) != 1 {
		t.Fatalf("comments %d", len(m.comments))
	}
	c := m.comments[0]
	if c.AuthorKind != domain.AuthorAgent || c.TaskID != "t1" || c.IssueID != "i3" || len(c.Body) > domain.MaxCommentBytes ||
		!strings.HasPrefix(c.Body, "Plan accepted") {
		t.Fatalf("comment %+v", c)
	}
	if after := m.card("i3"); after.Version != before.Version || after.ColumnID != before.ColumnID {
		t.Fatalf("the comment changed the card: %+v", after)
	}
}

// The planner's context of a card: its description, human comments (never the agent's own) and linked cards.
func TestCardContextPackage(t *testing.T) {
	t.Parallel()
	m := newMemAgentStore(domain.ProviderLocal)
	m.addCard(3, "wip", domain.AssigneeAgent)
	m.addCard(2, "todo", "")
	m.addCard(4, "done", "")
	m.links = []domain.Link{{From: "i2", To: "i3", Kind: domain.LinkBlocks}, {From: "i3", To: "i4", Kind: domain.LinkRelates},
		{From: "i2", To: "i3", Kind: domain.LinkParent}, {From: "i3", To: "i4", Kind: domain.LinkParent}}
	m.comments = []domain.Comment{
		{IssueID: "i3", AuthorKind: domain.AuthorUser, Body: "Use the new validator", CreatedAt: t0},
		{IssueID: "i3", AuthorKind: domain.AuthorAgent, Body: "agent output", CreatedAt: t0},
	}
	got, err := newSync(m).Context(t.Context(), "p1", "DEMO-3")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Card text i3", "Use the new validator", "is blocked by DEMO-2: Card i2", "relates to DEMO-4: Card i4",
		"is a subtask of DEMO-2: Card i2", "is the parent of DEMO-4: Card i4"} {
		if !strings.Contains(got, want) {
			t.Errorf("context lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "agent output") {
		t.Errorf("the agent's own comment is in its context:\n%s", got)
	}
	if _, err := newSync(m).Context(t.Context(), "p1", "DEMO-9"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing card: %v", err)
	}
}

func newRuns(m *memAgentStore, wf *fakeWorkflow, audit *memAudit) *Runs {
	return &Runs{Repo: m, Access: fakeAccess{"admin": projects.RoleProjectAdmin, "member": projects.RoleMember},
		Audit: audit, Workflow: wf, Tx: directTx{}}
}

var (
	ownerActor  = projects.Actor{UserID: "owner", Login: "owner", Owner: true}
	adminActor  = projects.Actor{UserID: "admin", Login: "admin"}
	memberActor = projects.Actor{UserID: "member", Login: "member"}
	otherActor  = projects.Actor{UserID: "other", Login: "other"}
)

// KIN-242 AC (decision 7): only the Owner and the project admin run the agent; a member gets 403, an outsider
// does not learn the card exists.
func TestRunWithAgentPermissions(t *testing.T) {
	t.Parallel()
	m, wf, audit := newMemAgentStore(domain.ProviderLocal), &fakeWorkflow{}, &memAudit{}
	m.addCard(3, "todo", domain.AssigneeAgent)
	r := newRuns(m, wf, audit)
	if _, err := r.Run(t.Context(), memberActor, "DEMO-3", false, ""); !errors.Is(err, ErrRunForbidden) {
		t.Fatalf("member: %v", err)
	}
	if _, err := r.Run(t.Context(), otherActor, "DEMO-3", false, ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("outsider: %v", err)
	}
	for _, key := range []string{"DEMO-9", "NOPE-1", "demo-3"} {
		if _, err := r.Run(t.Context(), adminActor, key, false, ""); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s: %v", key, err)
		}
	}
	res, err := r.Run(t.Context(), adminActor, "DEMO-3", false, "")
	if err != nil || res.TaskID != "t-DEMO-3" || res.Forced {
		t.Fatalf("admin: %+v %v", res, err)
	}
	if len(wf.starts) != 1 || wf.starts[0].IssueID != "i3" || wf.starts[0].IssueKey != "DEMO-3" ||
		wf.starts[0].Title != "Card i3" || wf.starts[0].ProjectID != "p1" {
		t.Fatalf("starts %+v", wf.starts)
	}
	if k := audit.kinds(); !slices.Equal(k, []string{KindRunStarted}) {
		t.Fatalf("audit %v", k)
	}
	// KIN-246: the run is in the card's history with its task, so it stays reachable after a later run.
	if len(m.events) != 1 || m.events[0].Field != domain.EventRun || m.events[0].New != "t-DEMO-3" ||
		m.events[0].Old != "" || m.events[0].Actor != "user:admin" || m.events[0].IssueID != "i3" {
		t.Fatalf("history %+v", m.events)
	}
	yt := newMemAgentStore(domain.ProviderYouTrack)
	yt.addCard(3, "todo", domain.AssigneeAgent)
	if _, err := newRuns(yt, &fakeWorkflow{}, &memAudit{}).Run(t.Context(), ownerActor, "DEMO-3", false, ""); !errors.Is(err, domain.ErrNotLocalTracker) {
		t.Fatalf("youtrack project: %v", err)
	}
}

// KIN-242 AC (decision 5): a card blocked by a card that is not done does not start; the Owner may override,
// which is audited; a project admin may not override.
func TestRunWithAgentBlockedByGate(t *testing.T) {
	t.Parallel()
	m, wf, audit := newMemAgentStore(domain.ProviderLocal), &fakeWorkflow{}, &memAudit{}
	m.addCard(3, "todo", domain.AssigneeAgent)
	m.addCard(2, "wip", "")
	m.links = []domain.Link{{From: "i2", To: "i3", Kind: domain.LinkBlocks}}
	r := newRuns(m, wf, audit)
	var blocked *BlockedError
	if _, err := r.Run(t.Context(), ownerActor, "DEMO-3", false, ""); !errors.As(err, &blocked) ||
		!errors.Is(err, domain.ErrBlockedByOpenIssue) || !slices.Equal(blocked.Keys, []string{"DEMO-2"}) {
		t.Fatalf("blocked: %v", err)
	}
	if _, err := r.Run(t.Context(), adminActor, "DEMO-3", true, ""); !errors.Is(err, ErrRunForbidden) {
		t.Fatalf("admin override: %v", err)
	}
	if len(wf.starts) != 0 || len(audit.kinds()) != 0 {
		t.Fatalf("started while blocked: %+v %v", wf.starts, audit.kinds())
	}
	res, err := r.Run(t.Context(), ownerActor, "DEMO-3", true, "")
	if err != nil || !res.Forced || !slices.Equal(res.Blockers, []string{"DEMO-2"}) || !wf.starts[0].Force {
		t.Fatalf("owner override: %+v %v", res, err)
	}
	if k := audit.kinds(); !slices.Equal(k, []string{KindRunForced, KindRunStarted}) ||
		audit.entries[0].Details["blockers"] != "DEMO-2" {
		t.Fatalf("audit %v %+v", k, audit.entries)
	}
	if len(m.events) != 1 || m.events[0].Old != domain.RunForced {
		t.Fatalf("history of a forced run %+v", m.events)
	}
	// Once the blocker is done, the card starts without an override.
	m2, wf2 := newMemAgentStore(domain.ProviderLocal), &fakeWorkflow{}
	m2.addCard(3, "todo", domain.AssigneeAgent)
	m2.addCard(2, "done", "")
	m2.links = m.links
	if _, err := newRuns(m2, wf2, &memAudit{}).Run(t.Context(), adminActor, "DEMO-3", false, ""); err != nil {
		t.Fatalf("done blocker: %v", err)
	}
}

// Moving an agent card into the auto-run column starts it (once); other columns, other assignees, members,
// open blockers and an active task do not.
func TestAutoRunColumn(t *testing.T) {
	t.Parallel()
	m, wf, audit := newMemAgentStore(domain.ProviderLocal), &fakeWorkflow{}, &memAudit{}
	st := m.settings["p1"]
	st.AutoRunColumnID = "wip"
	r := newRuns(m, wf, audit)
	card := m.addCard(3, "wip", domain.AssigneeAgent)
	for name, tc := range map[string]struct {
		actor projects.Actor
		st    domain.Settings
		card  domain.Issue
	}{
		"other column": {adminActor, st, func() domain.Issue { c := card; c.ColumnID = "todo"; return c }()},
		"person":       {adminActor, st, func() domain.Issue { c := card; c.Assignee = domain.UserAssignee("u1"); return c }()},
		"member":       {memberActor, st, card},
		"no column":    {adminActor, m.settings["p1"], card},
	} {
		if _, ok, err := r.autoRun(t.Context(), tc.actor, tc.st, tc.card); ok || err != nil {
			t.Fatalf("%s: started=%v %v", name, ok, err)
		}
	}
	id, ok, err := r.autoRun(t.Context(), adminActor, st, card)
	if err != nil || !ok || id != "t-DEMO-3" {
		t.Fatalf("auto-run: %s %v %v", id, ok, err)
	}
	if _, ok, err := r.autoRun(t.Context(), adminActor, st, card); ok || err != nil {
		t.Fatalf("second auto-run of an active task: %v %v", ok, err)
	}
	if len(wf.starts) != 1 || audit.entries[0].Details["trigger"] != "auto_run_column" {
		t.Fatalf("starts %+v audit %+v", wf.starts, audit.entries)
	}
	if len(m.events) != 1 || m.events[0].Old != domain.RunAuto {
		t.Fatalf("history of an auto-run %+v", m.events)
	}
	// Without the planner (or racing another run) the move stands and nothing starts.
	for _, e := range []error{ErrAgentUnavailable, ErrRunActive} {
		other := m.addCard(6, "wip", domain.AssigneeAgent)
		wf.mu.Lock()
		wf.err = e
		wf.mu.Unlock()
		if _, ok, err := r.autoRun(t.Context(), adminActor, st, other); ok || err != nil {
			t.Fatalf("%v: started=%v %v", e, ok, err)
		}
	}
	wf.mu.Lock()
	wf.err = nil
	wf.mu.Unlock()
	m.addCard(2, "todo", "")
	m.links = []domain.Link{{From: "i2", To: "i5", Kind: domain.LinkBlocks}}
	blocked := m.addCard(5, "wip", domain.AssigneeAgent)
	if _, ok, err := r.autoRun(t.Context(), ownerActor, st, blocked); ok || err != nil {
		t.Fatalf("blocked auto-run: %v %v", ok, err)
	}
}

// KIN-384: where the Owner lets members start agents, a member runs a card and their move starts the auto-run column; the
// open-blocker override stays the Owner's, and a refusal names its reason.
func TestMembersRunCardsWhereAllowed(t *testing.T) {
	t.Parallel()
	m, wf, audit := newMemAgentStore(domain.ProviderLocal), &fakeWorkflow{}, &memAudit{}
	m.addCard(3, "todo", domain.AssigneeAgent)
	m.addCard(4, "todo", domain.AssigneeAgent)
	m.addCard(2, "todo", "")
	m.links = []domain.Link{{From: "i2", To: "i4", Kind: domain.LinkBlocks}}
	r := newRuns(m, wf, audit)
	if _, err := r.Run(t.Context(), memberActor, "DEMO-3", false, ""); !errors.Is(err, ErrMemberStartsOff) {
		t.Fatalf("off: %v", err)
	}
	r.Access.(fakeAccess)["member"] = "starter"
	if res, err := r.Run(t.Context(), memberActor, "DEMO-3", false, ""); err != nil || res.TaskID == "" || wf.starts[0].Actor != memberActor {
		t.Fatalf("on: %+v %v", res, err)
	}
	if audit.entries[0].Actor.ID != memberActor.UserID {
		t.Fatalf("audit names %+v", audit.entries[0].Actor)
	}
	if _, err := r.Run(t.Context(), memberActor, "DEMO-4", true, ""); !errors.Is(err, ErrRunForbidden) {
		t.Fatalf("a member overrides a blocker: %v", err)
	}
	st := m.settings["p1"]
	st.AutoRunColumnID = "wip"
	if _, ok, err := r.autoRun(t.Context(), memberActor, st, m.addCard(5, "wip", domain.AssigneeAgent)); !ok || err != nil {
		t.Fatalf("auto-run by a member: %v %v", ok, err)
	}
	wf.err = &StartLimitError{Limit: 20}
	if _, ok, err := r.autoRun(t.Context(), memberActor, st, m.addCard(6, "wip", domain.AssigneeAgent)); ok || err != nil {
		t.Fatalf("over the limit the move stands: %v %v", ok, err)
	}
}

// KIN-385 AC: the run carries the card's version the person saw (fields, comments, files); a card that changed
// since then does not start, and nothing is started or recorded. Without a version the run starts as before.
func TestRunRefusesACardThatChangedSinceSeen(t *testing.T) {
	t.Parallel()
	m, wf, audit := newMemAgentStore(domain.ProviderLocal), &fakeWorkflow{}, &memAudit{}
	m.addCard(3, "todo", domain.AssigneeAgent)
	r := newRuns(m, wf, audit)
	seen := m.stamp(t, "i3")
	if err := m.SaveComment(t.Context(), domain.Comment{ID: "c1", IssueID: "i3", AuthorKind: domain.AuthorUser, Body: "late"}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Run(t.Context(), adminActor, "DEMO-3", false, seen); !errors.Is(err, ErrCardChanged) {
		t.Fatalf("comment added after it was seen: %v", err)
	}
	seen = m.stamp(t, "i3")
	m.mu.Lock()
	c := m.issues["i3"]
	c.Description, c.Version = "edited", c.Version+1
	m.issues["i3"] = c
	m.mu.Unlock()
	if _, err := r.Run(t.Context(), adminActor, "DEMO-3", false, seen); !errors.Is(err, ErrCardChanged) {
		t.Fatalf("edited after it was seen: %v", err)
	}
	if len(wf.starts) != 0 || len(audit.kinds()) != 0 || len(m.events) != 0 {
		t.Fatalf("a stale run left traces: %+v %v %+v", wf.starts, audit.kinds(), m.events)
	}
	if _, err := r.Run(t.Context(), adminActor, "DEMO-3", false, m.stamp(t, "i3")); err != nil {
		t.Fatalf("current version: %v", err)
	}
	if len(wf.starts) != 1 {
		t.Fatalf("starts %+v", wf.starts)
	}
}

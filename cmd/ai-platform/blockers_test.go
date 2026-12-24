package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	approvalsdb "github.com/tr1gl1de/kindevai/internal/approvals/adapters/sqlite"
	approvalswf "github.com/tr1gl1de/kindevai/internal/approvals/adapters/workflow"
	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	trackerhttp "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
	trackerdb "github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// raceEnabled is set by race_test.go when the race detector is on.
var raceEnabled bool

type blockerRunners struct {
	availability atomic.Value // workflowapp.RunnerAvailability
}

func (r *blockerRunners) QueueRunners(context.Context) ([]workflowapp.QueueRunner, error) {
	return []workflowapp.QueueRunner{{ID: "r1", Name: "secret-host.local", ProjectIDs: []string{"p1"}, MaxParallel: 1,
		Availability: r.availability.Load().(workflowapp.RunnerAvailability)}}, nil
}

// Candidates: no runner can take work.
func (r *blockerRunners) Candidates(context.Context, string) ([]workflowapp.Candidate, error) {
	return nil, nil
}

type dropDispatcher struct{}

func (dropDispatcher) Assign(context.Context, string, workflowapp.Assignment) error { return nil }
func (dropDispatcher) Cancel(context.Context, string, string, int64, string) error  { return nil }

type blockersEnv struct {
	db      *sql.DB
	queries *dbtest.Counter
	wf      *workflowapp.Service
	apv     *approvalsapp.Service
	trk     *trackerModule
	runners *blockerRunners
	mux     *http.ServeMux
	cols    []tracker.Column
}

// newBlockersEnv wires the tracker, the workflow and the approvals over one database as main does: the local project
// p1 (key DEMO) with the member u2, and the YouTrack project p2 nobody but the Owner sees.
func newBlockersEnv(t testing.TB) *blockersEnv {
	t.Helper()
	d, queries := dbtest.OpenCounted(t)
	ctx := t.Context()
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u1', 'owner', 'h', 'owner', '2026-11-01T00:00:00Z'), ('u2', 'alice', 'h', 'user', '2026-11-01T00:00:00Z')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'demo', 'Demo', '2026-12-01T00:00:00Z'), ('p2', 'legacy', 'Legacy', '2026-12-01T00:00:00Z')",
		"INSERT INTO project_memberships(project_id, user_id, role, created_at) VALUES ('p1', 'u2', 'member', '2026-12-01T00:00:00Z')",
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	var n atomic.Int64
	newID := func() string { return fmt.Sprintf("id%d", n.Add(1)) }
	tx := db.Transactor{DB: d}
	repo := trackerdb.New(d)
	e := &blockersEnv{db: d, queries: queries, runners: &blockerRunners{}, mux: http.NewServeMux()}
	e.runners.availability.Store(workflowapp.RunnerOffline)
	for id, st := range map[string]tracker.Settings{
		"p1": {Provider: tracker.ProviderLocal, Key: "DEMO", NextSeq: 1000}, "p2": {Provider: tracker.ProviderYouTrack, Key: "LEG", NextSeq: 1}} {
		st.ProjectID, st.UpdatedAt = id, time.Now()
		if err := repo.SaveSettings(ctx, &st); err != nil {
			t.Fatal(err)
		}
		cols := tracker.DefaultColumns(id, newID, time.Now())
		if err := repo.SaveColumns(ctx, id, cols); err != nil {
			t.Fatal(err)
		}
		if id == "p1" {
			e.cols = cols
		}
	}
	projectsSvc := &projectsapp.Service{Repo: projectsdb.New(d), Users: userDirectory{identitydb.NewUserRepository(d)}}
	e.apv = &approvalsapp.Service{Repo: approvalsdb.New(d), Projects: approvalProjects{projectsSvc}, Tx: tx, Audit: nopAudit{},
		Outbox: nopOutbox{}, Now: time.Now, NewID: newID, Autonomy: approvalsdb.New(d)}
	hooks := approvalswf.Hooks{Svc: e.apv}
	wfRepo := workflowdb.New(d)
	e.wf = &workflowapp.Service{Repo: wfRepo, Planning: wfRepo, ChangeSets: wfRepo, Tx: tx, Projects: blockerRepos{}, Policy: hooks,
		Events: hooks, Access: taskAccess{projectsSvc}, Runners: e.runners, Dispatcher: dropDispatcher{}, Now: time.Now, NewID: newID}
	e.apv.Workflow = approvalswf.Port{Svc: e.wf}
	tp := trackerProjects{svc: projectsSvc}
	people := blockerPeople{}
	svc := &trackerapp.Service{Repo: repo, Access: tp, Projects: tp, People: people, Tx: tx, Audit: nopAudit{}, Now: time.Now, NewID: newID}
	api := &trackerhttp.Handler{Service: svc}
	e.trk = &trackerModule{Service: svc, API: api, HTTP: api, Projects: tp}
	wireTrackerWorkflow(e.trk, e.wf, nil)
	h := wireBlockers(d, e.trk, &approvalsModule{Workflow: e.wf, Approvals: e.apv}, e.runners)
	h.Blockers.People = people
	h.Register(e.mux)
	api.Register(e.mux)
	return e
}

type nopOutbox struct{}

func (nopOutbox) Enqueue(context.Context, messaging.Message) error { return nil }

type blockerRepos struct{}

func (blockerRepos) Repositories(context.Context, string) ([]string, error) {
	return []string{"api"}, nil
}

type blockerPeople struct{ trackerapp.People }

func (blockerPeople) Names(_ context.Context, ids []string) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range ids {
		out[id] = map[string]string{"u1": "owner", "u2": "alice"}[id]
	}
	return out, nil
}

var (
	blockerOwner  = auth.Principal{UserID: "u1", Login: "owner", Owner: true}
	blockerMember = auth.Principal{UserID: "u2", Login: "alice"}
)

func (e *blockersEnv) get(t testing.TB, p auth.Principal, url, etag string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(auth.WithPrincipal(t.Context(), p), http.MethodGet, url, nil)
	if etag != "" {
		r.Header.Set("If-None-Match", etag)
	}
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	return w
}

func (e *blockersEnv) list(t testing.TB, p auth.Principal, query string) trackerhttp.BlockersView {
	t.Helper()
	w := e.get(t, p, "/api/blockers"+query, "")
	var v trackerhttp.BlockersView
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", query, w.Code, w.Body)
	}
	if !p.Owner && strings.Contains(w.Body.String(), "secret-host") {
		t.Fatalf("a member sees a runner's host name: %s", w.Body)
	}
	return v
}

func (e *blockersEnv) board(t testing.TB, etag string) (trackerhttp.BoardView, string, int) {
	t.Helper()
	w := e.get(t, blockerMember, "/api/projects/p1/board", etag)
	var v trackerhttp.BoardView
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
	} else if w.Code != http.StatusNotModified {
		t.Fatalf("board: %d %s", w.Code, w.Body)
	}
	return v, w.Header().Get("ETag"), w.Code
}

func (e *blockersEnv) card(t testing.TB, n int, assignee tracker.Assignee) tracker.Issue {
	t.Helper()
	i, err := tracker.NewIssue(fmt.Sprintf("card%d", n), "p1", n, e.cols[1].ID, tracker.Rank(fmt.Sprintf("a%di", n)),
		tracker.IssueInput{Title: fmt.Sprintf("Card %d", n), Assignee: assignee}, "u2", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.trk.Service.Repo.CreateIssue(t.Context(), &i); err != nil {
		t.Fatal(err)
	}
	return i
}

func kinds(v trackerhttp.BlockersView) []string {
	out := []string{}
	for _, b := range v.Blockers {
		out = append(out, b.Kind)
	}
	slices.Sort(out)
	return out
}

// A card's task is followed through its life: planning, the Owner's approval, an offline runner; another card waits for
// it, with the root cause. The board shows the same blockers and its ETag follows them without a board change.
func TestBlockersEndToEnd(t *testing.T) {
	t.Parallel()
	e := newBlockersEnv(t)
	ctx := t.Context()
	e.card(t, 1, tracker.AssigneeAgent)
	e.card(t, 2, tracker.UserAssignee("u2"))
	link := tracker.Link{From: "card1", To: "card2", Kind: tracker.LinkBlocks, CreatedAt: time.Now()}
	if err := e.trk.Service.Repo.AddLink(ctx, link); err != nil {
		t.Fatal(err)
	}
	taskID, err := e.wf.StartForLocalIssue(ctx, workflowapp.LocalIssueRun{ProjectID: "p1", IssueID: "card1", IssueKey: "DEMO-1",
		Title: "Card 1", Principal: blockerOwner})
	if err != nil {
		t.Fatal(err)
	}
	if got := kinds(e.list(t, blockerMember, "")); !slices.Equal(got, []string{"dependency", "planning_queued"}) {
		t.Fatalf("planning: %v", got)
	}

	// KIN-514: only the Owner's "ask me" makes a plan wait for the approval.
	if _, err := e.apv.SetAskMe(ctx, blockerOwner, taskID, true); err != nil {
		t.Fatal(err)
	}
	plan := workflow.Plan{Risk: workflow.RiskL2, MaxParallel: 1, Summary: "s", Steps: []workflow.PlanStep{{Key: "api",
		Title: "API", Repository: "api", Scope: []string{"src/"}}}}
	rev, err := e.wf.SubmitPlan(ctx, taskID, plan, "planner:codex")
	if err != nil {
		t.Fatal(err)
	}
	v := e.list(t, blockerOwner, "?mine=1")
	if len(v.Blockers) != 1 || v.Summary.Total != 2 {
		t.Fatalf("the Owner's: %+v", v)
	}
	approval := v.Blockers[0]
	if approval.Kind != "approval_plan" || !strings.HasPrefix(approval.Where.Href, "/approvals/id") || approval.Issue.Key != "DEMO-1" ||
		approval.Impact != 2 || approval.Who.Kind != "owner" || approval.Action != "approve_plan" || approval.ProjectName != "Demo" {
		t.Fatalf("approval: %+v", approval)
	}
	v = e.list(t, blockerMember, "?issue=DEMO-2&projectId=p1")
	if len(v.Blockers) != 1 || v.Blockers[0].Root == nil || v.Blockers[0].Root.Kind != "approval_plan" ||
		v.Blockers[0].Root.Who.Kind != "owner" || v.Blockers[0].BlockedBy.Key != "DEMO-1" || !v.Blockers[0].Mine {
		t.Fatalf("dependency: %+v", v.Blockers)
	}

	board, tag, _ := e.board(t, "")
	held := func(b trackerhttp.BoardView, key string) []string {
		out := []string{}
		for _, i := range b.Issues {
			for _, x := range i.Blockers {
				if i.Key == key {
					out = append(out, strings.TrimSpace(x.Kind+" "+x.BlockedBy))
				}
			}
		}
		return out
	}
	if a, b := held(board, "DEMO-1"), held(board, "DEMO-2"); !slices.Equal(a, []string{"approval_plan"}) ||
		!slices.Equal(b, []string{"dependency DEMO-1"}) {
		t.Fatalf("board cards: %v, %v", a, b)
	}
	if _, _, code := e.board(t, tag); code != http.StatusNotModified {
		t.Fatalf("unchanged board: %d", code)
	}

	if _, err := e.apv.Decide(ctx, blockerOwner, strings.TrimPrefix(approval.Where.Href, "/approvals/"),
		approvalsapp.DecideInput{Approve: true, Revision: rev.Number(), PlanHash: rev.Hash()}); err != nil {
		t.Fatal(err)
	}
	for range 2 { // start the execution, then find no runner
		if err := e.wf.ScheduleTask(ctx, taskID); err != nil {
			t.Fatal(err)
		}
	}
	v = e.list(t, blockerOwner, "?taskId="+taskID)
	if got := kinds(v); !slices.Equal(got, []string{"runner_offline"}) || v.Blockers[0].Where.Href != "/runners" {
		t.Fatalf("no runner: %v %+v", got, v.Blockers)
	}
	if v := e.list(t, blockerMember, "?taskId="+taskID); v.Blockers[0].Where.Href != "/tasks/"+taskID || v.Blockers[0].Mine {
		t.Fatalf("a member is sent to an Owner page: %+v", v.Blockers[0])
	}
	_, tag, _ = e.board(t, "")
	e.runners.availability.Store(workflowapp.RunnerOnline) // no database change at all
	board, _, code := e.board(t, tag)
	if code != http.StatusOK {
		t.Fatal("the board does not notice that the runner came back")
	}
	if ks := held(board, "DEMO-1"); !slices.Equal(ks, []string{"no_runner"}) {
		t.Fatalf("card after the runner came back: %v", ks)
	}
}

// KIN-591 as served: an agent's question is in the list of the task's author while the project lets them start agents,
// and only there; the Owner always has it.
func TestServedQuestionWaitsForWhoMayAnswer(t *testing.T) {
	t.Parallel()
	e := newBlockersEnv(t)
	ctx := t.Context()
	exec := func(q string) {
		t.Helper()
		if _, err := e.db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	task, err := e.wf.CreateTask(ctx, "p1", "Store", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.wf.StartAnalysis(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	plan := workflow.Plan{Risk: workflow.RiskL1, MaxParallel: 1, Summary: "s", Steps: []workflow.PlanStep{{Key: "api",
		Title: "API", Repository: "api", Scope: []string{"src/"}}}}
	if _, err := e.wf.SubmitPlan(ctx, task.ID, plan, "planner:codex"); err != nil {
		t.Fatal(err)
	}
	for range 2 { // start the execution, then wait for a runner
		if err := e.wf.ScheduleTask(ctx, task.ID); err != nil {
			t.Fatal(err)
		}
	}
	// The step's agent has asked: the step waits for the answer.
	exec("UPDATE workflow_steps SET state = 'WAITING', wait_reason = 'decision'")
	exec("UPDATE tasks SET state = 'RUNNING', block_reason = NULL, blocked_from = NULL, blocked_at = NULL, created_by = 'u2'")
	check := func(when string, mine bool) {
		t.Helper()
		for p, want := range map[auth.Principal]bool{blockerOwner: true, blockerMember: mine} {
			v := e.list(t, p, "")
			if len(v.Blockers) != 1 || v.Blockers[0].Kind != "decision" || v.Blockers[0].Who.Kind != "task_worker" ||
				v.Blockers[0].Actionable != want || (v.Summary.Mine == 1) != want {
				t.Fatalf("%s, %s: %+v", when, p.Login, v.Blockers)
			}
		}
	}
	check("member starts off", false)
	exec("INSERT INTO project_member_starts(project_id, enabled, set_by, set_at) VALUES ('p1', 1, 'u1', '2026-12-01T00:00:00Z')")
	check("member starts on", true)
	exec("UPDATE tasks SET created_by = 'u1'")
	check("another's task", false)
}

// A YouTrack project shows its tasks' blockers, to those who see the project only.
func TestBlockersOfYouTrackProject(t *testing.T) {
	t.Parallel()
	e := newBlockersEnv(t)
	task, err := e.wf.CreateTask(t.Context(), "p2", "Legacy work", "LEGACY-7", "u1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.wf.StartAnalysis(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	v := e.list(t, blockerOwner, "?projectId=p2")
	if len(v.Blockers) != 1 || v.Blockers[0].Kind != "plan_needed" || v.Blockers[0].Issue == nil ||
		*v.Blockers[0].Issue != (trackerhttp.IssueRefView{Provider: "youtrack", Key: "LEGACY-7"}) {
		t.Fatalf("%+v", v.Blockers)
	}
	if v := e.list(t, blockerMember, ""); len(v.Blockers) != 0 || v.Summary.Total != 0 {
		t.Fatalf("a member sees another project: %+v", v)
	}
	for url, code := range map[string]int{"?projectId=p2": 404, "?projectId=nope": 404, "?kind=nope": 422, "?sort=nope": 422} {
		if w := e.get(t, blockerMember, "/api/blockers"+url, ""); w.Code != code {
			t.Errorf("%s: %d, want %d", url, w.Code, code)
		}
	}
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/blockers", nil))
	if w.Code != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", w.Code)
	}
}

// fill makes a board of cards cards: a fifth of them BLOCKED tasks' cards, another fifth waiting for the card before.
func (e *blockersEnv) fill(t testing.TB, cards int) {
	t.Helper()
	ctx := t.Context()
	for _, q := range []string{
		`WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM n WHERE x < ?1)
		INSERT INTO tracker_issues(id, project_id, number, column_id, rank, title, assignee, created_by, created_at, updated_at)
		SELECT 'card' || x, 'p1', x, (SELECT id FROM tracker_columns WHERE project_id = 'p1' AND position = x % 5),
			printf('a%06di', x), 'Card ' || x, CASE x % 2 WHEN 0 THEN 'agent' ELSE 'user:u2' END, 'u2',
			'2026-12-01T00:00:00.000000000Z', '2026-12-01T00:00:00.000000000Z' FROM n`,
		`INSERT INTO tasks(id, project_id, title, state, block_reason, blocked_from, blocked_at, reason, plan_revision, created_by,
			created_at, updated_at, version, local_issue_id)
		SELECT 'task' || number, 'p1', title, 'BLOCKED', 'runner', 'RUNNING', '2026-12-02T00:00:00.000000000Z', 'waiting for a runner',
			1, 'u1', created_at, updated_at, 1, id FROM tracker_issues WHERE number % 5 = 4 AND number <= ?1`,
		`INSERT INTO tracker_links(from_issue, to_issue, kind, created_at)
		SELECT 'card' || (number - 1), id, 'blocks', created_at FROM tracker_issues WHERE number % 5 = 0 AND number <= ?1`,
	} {
		if _, err := e.db.ExecContext(ctx, q, cards); err != nil {
			t.Fatal(err)
		}
	}
}

// The limits of RFC KB KIN-A-34 §10 for a board of 2 000 cards with blockers (KIN-A-33 §2.3): opening it takes less than
// 300 ms, an unchanged poll 5 ms, a move 50 ms, the blockers list no longer than the board. They are checked as
// processor time, which a loaded CI machine does not stretch, and as a number of statements, which a query per card
// would multiply. A slow machine does stretch it: the poll's 2.7 ms on a laptop were 5.2 ms on a CI runner (KIN-303). So
// where 5 ms are too few, the poll may take a quarter of opening the same board there: it takes about a tenth (KIN-521:
// a tenth left a 15 % margin and failed once on a loaded CI runner), and one that loads the cards takes all of it.
// The race detector slows the pure-Go SQLite driver some thirty times: under it only the statements are checked;
// `make test-budget` (a CI step) checks the time. BenchmarkBoardWithBlockers reports the p95 on the wall.
func TestBoardWithBlockersBudget(t *testing.T) {
	e := newBlockersEnv(t) // not parallel: dbtest.CPUTime measures the whole process
	e.fill(t, 2000)
	check := func(name string, budget time.Duration, statements int, fn func()) (took time.Duration) {
		t.Helper()
		n := e.queries.Count(fn)
		if n > statements {
			t.Errorf("%s: %d statements, at most %d", name, n, statements)
		}
		if raceEnabled {
			return 0
		}
		took = dbtest.CPUTime(t, 9, fn)
		t.Logf("%s: %d statements, %v of processor time, budget %v", name, n, took, budget)
		if took > budget {
			t.Errorf("%s: %v of processor time, budget %v", name, took, budget)
		}
		return took
	}
	var tag string
	open := check("board", 300*time.Millisecond, 40, func() {
		v, at, _ := e.board(t, "")
		blocked := 0
		for _, i := range v.Issues {
			if len(i.Blockers) > 0 {
				blocked++
			}
		}
		if tag = at; len(v.Issues) != 2000 || blocked < 800 {
			t.Fatalf("%d cards, %d blocked", len(v.Issues), blocked)
		}
	})
	check("unchanged board", max(5*time.Millisecond, open/4), 10, func() {
		if _, _, code := e.board(t, tag); code != http.StatusNotModified {
			t.Fatal(code)
		}
	})
	check("blockers", 300*time.Millisecond, 40, func() {
		if v := e.list(t, blockerOwner, ""); len(v.Blockers) != trackerapp.MaxBlockers || !v.Truncated {
			t.Fatalf("%d blockers", len(v.Blockers))
		}
	})
	n := 0
	check("move", 50*time.Millisecond, 40, func() {
		n++
		key := fmt.Sprintf("DEMO-%d", 5*n+1) // a card of the To do column to the start of In progress
		_, err := e.trk.Service.MoveIssue(t.Context(), projects.Actor{UserID: "u2", Login: "alice"}, key,
			trackerapp.Move{ColumnID: e.cols[2].ID, BeforeID: "card2", Version: 1})
		if err != nil {
			t.Fatal(err)
		}
	})
}

// BenchmarkBoardWithBlockers: go test -run - -bench BoardWithBlockers ./cmd/ai-platform/
func BenchmarkBoardWithBlockers(b *testing.B) {
	e := newBlockersEnv(b)
	e.fill(b, 2000)
	var times []time.Duration
	for b.Loop() {
		start := time.Now()
		e.board(b, "")
		times = append(times, time.Since(start))
	}
	slices.Sort(times)
	b.ReportMetric(float64(times[len(times)*95/100].Microseconds())/1000, "p95-ms")
}

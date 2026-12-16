package main

import (
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// seededRows is the stored state of every seeded task (and its executions and pull requests): the live run must
// leave it exactly as seeded.
func seededRows(t *testing.T, dir string, seeded []string) string {
	t.Helper()
	d, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db", "platform.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	in := "('" + strings.Join(seeded, "','") + "')"
	var b strings.Builder
	for _, q := range []string{
		"SELECT * FROM tasks WHERE id IN " + in + " ORDER BY id",
		"SELECT * FROM executions WHERE task_id IN " + in + " ORDER BY id",
		"SELECT * FROM change_set_artifacts WHERE task_id IN " + in + " ORDER BY execution_id, repository",
	} {
		b.WriteString(queryText(t, d, q))
	}
	return b.String()
}

type liveDetail struct {
	Task struct {
		State string `json:"state"`
	} `json:"task"`
	Execution *struct {
		Steps []struct {
			Phase    string `json:"phase"`
			Attempts []struct {
				State string `json:"state"`
			} `json:"attempts"`
		} `json:"steps"`
	} `json:"execution"`
	Time struct {
		AgentMs int64 `json:"agentMs"`
	} `json:"time"`
	PullRequests []struct {
		Number int    `json:"number"`
		CI     string `json:"ci"`
		Merge  string `json:"merge"`
	} `json:"pullRequests"`
	Artifacts []struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	} `json:"artifacts"`
}

// AC (KIN-169): in demo mode the in-process demo runner plays a task planned live with the Demo mock planner —
// implement, review, publish, then the pull request's CI and the merge through the in-process fake GitHub — to
// COMPLETED, returns sample artifacts, shows a failure and a retry for flaky and fail, makes no outbound call and
// leaves every seeded task exactly as seeded.
func TestDemoRunnerPlaysALiveTaskToTheMerge(t *testing.T) {
	t.Parallel()
	var outbound atomic.Int64
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		outbound.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	defer gh.Close()
	dir := seededDemo(t)
	marker, err := readDemo(dir)
	if err != nil || marker == nil || len(marker.Tasks) != 28 {
		t.Fatalf("marker %+v, %v: want the 28 seeded tasks", marker, err)
	}
	before := seededRows(t, dir, marker.Tasks)

	base, stop := startServe(t, dir, "--demo-pace", "5ms", "--github-api-url", gh.URL)
	s := newHTTPSession(t, base)
	s.must(200, "POST", "/api/auth/login", `{"login":"`+demoLogin+`","password":"`+demoPassword+`"}`)
	_, body := s.do("GET", "/api/projects", "")
	var projects []struct {
		ID   string `json:"id"`
		Slug string `json:"slug"`
	}
	if err := json.Unmarshal([]byte(body), &projects); err != nil || len(projects) == 0 {
		t.Fatalf("projects %s: %v", body, err)
	}
	project := projects[0].ID
	live := map[string]string{}
	for _, sc := range []string{"success", "flaky", "fail", "hang"} {
		created := s.must(201, "POST", "/api/tasks", `{"projectId":"`+project+`","title":"Live demo `+sc+`"}`)
		id, _ := created["task"].(map[string]any)["id"].(string)
		s.must(202, "POST", "/api/tasks/"+id+"/mock-run", `{"scenario":"`+sc+`"}`)
		live[sc] = id
	}
	wait := func(id string, states ...string) liveDetail {
		t.Helper()
		deadline := time.Now().Add(e2eWait)
		for {
			_, body := s.do("GET", "/api/tasks/"+id, "")
			var d liveDetail
			if err := json.Unmarshal([]byte(body), &d); err != nil {
				t.Fatalf("task %s: %v", body, err)
			}
			for _, st := range states {
				if d.Task.State == st {
					return d
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("task stayed %s, want %v: %.600s", d.Task.State, states, body)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	phases := func(d liveDetail) (out []string, failed int) {
		for _, st := range d.Execution.Steps {
			for _, a := range st.Attempts {
				if a.State == "FAILED" {
					failed++
				}
			}
			out = append(out, st.Phase)
		}
		return out, failed
	}

	d := wait(live["success"], "COMPLETED", "FAILED", "BLOCKED")
	if d.Task.State != "COMPLETED" || len(d.PullRequests) != 1 || d.PullRequests[0].Number == 0 ||
		d.PullRequests[0].CI != "passed" || d.PullRequests[0].Merge != "merged" || d.Time.AgentMs <= 0 {
		t.Fatalf("success: %+v", d)
	}
	if d.Execution == nil || len(d.Execution.Steps) != 1 || len(d.Execution.Steps[0].Attempts) != 3 {
		t.Fatalf("success: want implement, review and publish attempts: %+v", d.Execution)
	}
	names := map[string]string{}
	for _, a := range d.Artifacts {
		names[a.Name] = a.Kind
	}
	if names["demo-report.md"] == "" || names["changed-files.csv"] == "" {
		t.Fatalf("success: artifacts %+v, want demo-report.md and changed-files.csv", d.Artifacts)
	}

	d = wait(live["flaky"], "COMPLETED", "FAILED", "BLOCKED")
	if _, failed := phases(d); d.Task.State != "COMPLETED" || failed != 1 {
		t.Fatalf("flaky: %s with %d failed attempts, want COMPLETED after one failure", d.Task.State, failed)
	}
	d = wait(live["fail"], "COMPLETED", "FAILED", "BLOCKED")
	if _, failed := phases(d); d.Task.State != "FAILED" || failed != 2 {
		t.Fatalf("fail: %s with %d failed attempts, want FAILED after a retry", d.Task.State, failed)
	}
	deadline := time.Now().Add(e2eWait)
	for d = wait(live["hang"], "RUNNING"); d.Execution == nil || len(d.Execution.Steps[0].Attempts) == 0 ||
		d.Execution.Steps[0].Attempts[0].State != "RUNNING"; d = wait(live["hang"], "RUNNING") {
		if time.Now().After(deadline) {
			t.Fatalf("hang never started: %+v", d)
		}
		time.Sleep(20 * time.Millisecond)
	}
	stop()

	deadline = time.Now().Add(e2eWait)
	// A restart loses the demo runner's attempts in flight: it fails them as a lost runner would, and the retry runs.
	base, stop = startServe(t, dir, "--demo-pace", "5ms", "--github-api-url", gh.URL)
	s = newHTTPSession(t, base)
	s.must(200, "POST", "/api/auth/login", `{"login":"`+demoLogin+`","password":"`+demoPassword+`"}`)
	for {
		d = wait(live["hang"], "RUNNING", "FAILED")
		if _, failed := phases(d); failed == 1 && d.Task.State == "RUNNING" {
			break
		}
		if d.Task.State != "RUNNING" || time.Now().After(deadline) {
			t.Fatalf("hang after the restart: %+v", d)
		}
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	if n := outbound.Load(); n != 0 {
		t.Errorf("the demo made %d outbound GitHub calls", n)
	}
	if after := seededRows(t, dir, marker.Tasks); after != before {
		t.Errorf("the live run changed seeded tasks:\n%s\n---\n%s", before, after)
	}
}

// KIN-346: a CI check of a seeded pull request changes nothing, whenever it is delivered. A check queued before a
// restart used to reach the new process before its demo runner did: the fake GitHub, empty again, answered "pending"
// and the seeded pull request lost its passed CI. The test takes the place of the poller and of the outbox workers.
func TestDemoCIPollLeavesSeededPullRequestsAlone(t *testing.T) {
	t.Parallel()
	dir := seededDemo(t)
	marker, err := readDemo(dir)
	if err != nil || marker == nil {
		t.Fatalf("marker %+v, %v", marker, err)
	}
	before := seededRows(t, dir, marker.Tasks)
	inst, err := bootstrap.Run(t.Context(), bootstrap.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	logger := slog.New(slog.DiscardHandler)
	audit, msg := newAudit(inst, logger), newMessaging(inst, logger)
	integ := newIntegrations(inst, msg, audit, "https://github.invalid", logger)
	apv := newApprovals(inst, msg, audit, integ, logger)
	wirePublishing(apv.Workflow, inst, msg, integ.GitHub)
	wireCI(apv.Workflow, apv.Gate, msg, integ.GitHub)
	if _, err := wireDemoMode(t.Context(), marker, apv.Workflow); err != nil {
		t.Fatal(err)
	}
	arts, err := apv.Workflow.ChangeSets.VerifyingArtifacts(t.Context(), 100)
	if err != nil {
		t.Fatal(err)
	}
	var passed, pending int
	for _, a := range arts {
		switch a.CI {
		case workflow.CIPassed:
			passed++
		case workflow.CIPending:
			pending++
		}
	}
	if passed == 0 || pending == 0 {
		t.Fatalf("%d passed and %d pending pull requests wait in the seed, want both kinds", passed, pending)
	}
	if err := apv.Workflow.ReconcileCI(t.Context()); err != nil {
		t.Fatal(err)
	}
	delivered := 0
	for {
		n, err := msg.Outbox.Poll(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			break
		}
		delivered += n
	}
	if delivered < len(arts) {
		t.Fatalf("%d deliveries for %d pull requests: the poll did not reach them all", delivered, len(arts))
	}
	if after := seededRows(t, dir, marker.Tasks); after != before {
		t.Errorf("the CI poll changed seeded tasks:\n%s\n---\n%s", before, after)
	}
}

// AC (KIN-169, KIN-184): outside demo mode nothing changes: no review loop for mock plans, no demo planner behind
// "Plan with AI" and no in-process runner.
func TestNoDemoRunnerOutsideDemoMode(t *testing.T) {
	t.Parallel()
	wf := &workflowapp.Service{}
	if gh, err := wireDemoMode(t.Context(), nil, wf); gh != nil || err != nil {
		t.Fatalf("demo GitHub %v, %v wired without the demo marker", gh, err)
	}
	startDemoRunner(t.Context(), nil, wf, nil, time.Millisecond, nil)()
	if wf.MockReviewLoop || wf.DemoPlanner || wf.Runners != nil || wf.Dispatcher != nil || wf.PullRequests != nil || wf.CI != nil {
		t.Fatalf("the workflow was rewired outside demo mode: %+v", wf)
	}
}

// demoApproval is a pending approval as the Approval Center lists it.
type demoApproval struct {
	ID           string `json:"id"`
	TaskID       string `json:"taskId"`
	TaskTitle    string `json:"taskTitle"`
	PlanRevision int    `json:"planRevision"`
	PlanHash     string `json:"planHash"`
	Scope        string `json:"scope"`
}

// pendingApproval returns the pending approval of scope for the task titled title (ok false: none yet).
func pendingApproval(t *testing.T, s *httpSession, title, scope string) (demoApproval, bool) {
	t.Helper()
	_, body := s.do("GET", "/api/approvals?state=pending", "")
	var pending []demoApproval
	if err := json.Unmarshal([]byte(body), &pending); err != nil {
		t.Fatalf("approvals %s: %v", body, err)
	}
	for _, a := range pending {
		if a.TaskTitle == title && a.Scope == scope {
			return a, true
		}
	}
	return demoApproval{}, false
}

func approveDemo(s *httpSession, a demoApproval) {
	s.stepUpPass = demoPassword // KIN-441: an L2/L3 approval needs a step-up
	s.must(200, "POST", "/api/approvals/"+a.ID+"/approve",
		`{"planRevision":`+strconv.Itoa(a.PlanRevision)+`,"planHash":"`+a.PlanHash+`","comment":""}`)
}

// AC (KIN-191): in demo mode approving a seeded plan (an L2 plan of the seeded AI planner) plays the task through the
// review loop and its pull request's CI to the merge gate; the Owner's merge approval (the L2 policy) then completes
// it with a merged pull request. No dead end at READY, no outbound call, and every other seeded task — the seeded
// READY one included — stays exactly as seeded.
func TestDemoRunnerPlaysAnApprovedSeededPlan(t *testing.T) {
	t.Parallel()
	var outbound atomic.Int64
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		outbound.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	defer gh.Close()
	dir := seededDemo(t)
	marker, err := readDemo(dir)
	// The two READY, RUNNING, BLOCKED and VERIFYING stories each stay as seeded.
	if err != nil || marker == nil || len(marker.Still) != 8 {
		t.Fatalf("marker %+v, %v: want the 8 seeded tasks in a played state as still", marker, err)
	}
	base, stop := startServe(t, dir, "--demo-pace", "5ms", "--github-api-url", gh.URL)
	s := signInDemo(t, base)
	const title = "Encrypt card fingerprints at rest"
	plan, ok := pendingApproval(t, s, title, "execute")
	if !ok {
		t.Fatalf("no pending plan approval of %q", title)
	}
	others := slices.DeleteFunc(slices.Clone(marker.Tasks), func(id string) bool { return id == plan.TaskID })
	before := seededRows(t, dir, others)
	approveDemo(s, plan)

	deadline := time.Now().Add(e2eWait)
	approved := false
	for {
		_, b := s.do("GET", "/api/tasks/"+plan.TaskID, "")
		var d liveDetail
		if err := json.Unmarshal([]byte(b), &d); err != nil {
			t.Fatal(err)
		}
		if d.Task.State == "COMPLETED" {
			if !approved || len(d.PullRequests) != 1 || d.PullRequests[0].CI != "passed" ||
				d.PullRequests[0].Merge != "merged" {
				t.Fatalf("completed without the merge approval or a merged pull request: %.800s", b)
			}
			break
		}
		if d.Task.State == "FAILED" || d.Task.State == "BLOCKED" || d.Task.State == "CANCELLED" || time.Now().After(deadline) {
			t.Fatalf("the approved seeded plan stayed %s: %.800s", d.Task.State, b)
		}
		if !approved && d.Task.State == "VERIFYING" && len(d.PullRequests) == 1 && d.PullRequests[0].CI == "passed" {
			if merge, ok := pendingApproval(t, s, title, "integrate_dev"); ok {
				approveDemo(s, merge)
				approved = true
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	if n := outbound.Load(); n != 0 {
		t.Errorf("the demo made %d outbound GitHub calls", n)
	}
	if after := seededRows(t, dir, others); after != before {
		t.Errorf("approving one seeded plan changed other seeded tasks:\n%s\n---\n%s", before, after)
	}
}

// KIN-191: a marker from before KIN-191 has no still list: every seeded task stays as seeded.
func TestDemoMarkerWithoutStillKeepsEverySeededTask(t *testing.T) {
	t.Parallel()
	old := demoInfo{Tasks: []string{"a", "b"}}
	if got := old.stillTasks(); len(got) != 2 || !got["a"] || !got["b"] {
		t.Fatalf("still %v, want every seeded task", got)
	}
	cur := demoInfo{Tasks: []string{"a", "b"}, Still: []string{"b"}}
	if got := cur.stillTasks(); len(got) != 1 || !got["b"] {
		t.Fatalf("still %v, want b only", got)
	}
	// An empty list survives the marker's round trip: no seeded task is still.
	b, err := json.Marshal(demoInfo{Tasks: []string{"a"}, Still: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	var back demoInfo
	if err := json.Unmarshal(b, &back); err != nil || len(back.stillTasks()) != 0 {
		t.Fatalf("still %v (%v), want none", back.stillTasks(), err)
	}
}

// KIN-191: the demo agent's change stays inside a plain directory of the step's scope, else in the demo scope.
func TestDemoChangedFileStaysInAPlainScopeDirectory(t *testing.T) {
	t.Parallel()
	for scope, want := range map[string]string{"internal/cards/": "internal/cards/change-notes.md",
		"pyproject.toml": "demo/change-notes.md", ".": "demo/change-notes.md", "": "demo/change-notes.md",
		"../x": "demo/change-notes.md", "/exporters": "exporters/change-notes.md"} {
		if got := demoChangedFile(workflowapp.Assignment{Scope: []string{scope}}); got != want {
			t.Errorf("scope %q: %s, want %s", scope, got, want)
		}
	}
	if got := demoChangedFile(workflowapp.Assignment{}); got != "demo/change-notes.md" {
		t.Errorf("no scope: %s", got)
	}
}

// KIN-421: in demo mode the demo runner answers a task chat question like a CLI: it streams a fake answer through the
// live answer window and completes the turn, so the chat can be shown (and tested end to end) without a real runner.
func TestDemoRunnerAnswersTheTaskChat(t *testing.T) {
	t.Parallel()
	dir := seededDemo(t)
	marker, err := readDemo(dir)
	if err != nil || marker == nil || len(marker.Tasks) == 0 {
		t.Fatalf("marker %+v, %v", marker, err)
	}
	base, stop := startServe(t, dir, "--demo-pace", "5ms")
	defer stop()
	s := newHTTPSession(t, base)
	s.must(200, "POST", "/api/auth/login", `{"login":"`+demoLogin+`","password":"`+demoPassword+`"}`)
	task := marker.Tasks[0]
	s.must(202, "POST", "/api/tasks/"+task+"/chat/messages", `{"text":"What is left?"}`)
	deadline := time.Now().Add(e2eWait)
	for {
		_, body := s.do("GET", "/api/tasks/"+task+"/chat", "")
		var c struct {
			Messages []struct {
				Role  string `json:"role"`
				Text  string `json:"text"`
				Agent string `json:"agent"`
				Turn  *struct {
					State string `json:"state"`
				} `json:"turn"`
			} `json:"messages"`
			Active *struct{} `json:"active"`
		}
		if err := json.Unmarshal([]byte(body), &c); err != nil {
			t.Fatalf("chat %s: %v", body, err)
		}
		if len(c.Messages) == 2 && c.Active == nil {
			q, a := c.Messages[0], c.Messages[1]
			if q.Turn == nil || q.Turn.State != "ANSWERED" || a.Role != "assistant" || a.Text == "" || a.Agent == "" {
				t.Fatalf("chat %s", body)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no answer: %.800s", body)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

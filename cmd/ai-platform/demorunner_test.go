package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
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
	if err != nil || marker == nil || len(marker.Tasks) != 25 {
		t.Fatalf("marker %+v, %v: want the 25 seeded tasks", marker, err)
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

// AC (KIN-169, KIN-184): outside demo mode nothing changes: no review loop for mock plans, no demo planner behind
// "Plan with AI" and no in-process runner.
func TestNoDemoRunnerOutsideDemoMode(t *testing.T) {
	t.Parallel()
	wf := &workflowapp.Service{}
	if gh := wireDemoMode(nil, wf); gh != nil {
		t.Fatal("demo GitHub wired without the demo marker")
	}
	startDemoRunner(t.Context(), nil, wf, nil, time.Millisecond, nil)()
	if wf.MockReviewLoop || wf.DemoPlanner || wf.Runners != nil || wf.Dispatcher != nil || wf.PullRequests != nil || wf.CI != nil {
		t.Fatalf("the workflow was rewired outside demo mode: %+v", wf)
	}
}

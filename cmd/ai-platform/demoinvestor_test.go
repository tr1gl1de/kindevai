package main

import (
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// The investor demo (KIN-183, KIN-184): a fresh clock, a dataset that looks set up and complete, and a live path
// without dead ends.

func signInDemo(t *testing.T, base string) *httpSession {
	t.Helper()
	s := newHTTPSession(t, base)
	s.must(200, "POST", "/api/auth/login", `{"login":"`+demoLogin+`","password":"`+demoPassword+`"}`)
	return s
}

// AC (KIN-183): `make demo` seeds relative to the wall clock: the dataset covers the 30 days before now, the newest
// task is minutes old, and the marker says the clock is not pinned. --now pins it (the visual suite).
func TestDemoSeedsRelativeToTheWallClock(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "demo")
	start := time.Now()
	if err := run(t.Context(), []string{"demo", "--seed-only", "--data-dir", dir}, io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	d, err := readDemo(dir)
	if err != nil || d == nil {
		t.Fatalf("marker %+v, %v", d, err)
	}
	if d.Clock != demoClockWall || d.SeededAt.Before(start.Add(-time.Minute)) || d.SeededAt.After(time.Now()) {
		t.Fatalf("marker clock %q seeded at %v, want the wall clock around %v", d.Clock, d.SeededAt, start)
	}
	if at := demoClockFor(d)(); time.Until(at).Abs() > time.Minute {
		t.Errorf("the dashboard clock of a wall-clock demo reads %v, want now", at)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db", "platform.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var oldest, newest string
	if err := db.QueryRowContext(t.Context(), "SELECT MIN(created_at), MAX(created_at) FROM tasks").Scan(&oldest, &newest); err != nil {
		t.Fatal(err)
	}
	o, err1 := time.Parse(time.RFC3339Nano, oldest)
	n, err2 := time.Parse(time.RFC3339Nano, newest)
	if err1 != nil || err2 != nil {
		t.Fatalf("created_at %q %q: %v %v", oldest, newest, err1, err2)
	}
	if time.Since(o) > 31*24*time.Hour || time.Since(n) > time.Hour || n.After(time.Now()) {
		t.Errorf("tasks created %v .. %v, want within the 30 days before now", o, n)
	}

	pinned := seededDemo(t)
	p, err := readDemo(pinned)
	if err != nil || p.Clock != demoClockPinned || !demoClockFor(p)().Equal(demoEpoch) {
		t.Fatalf("a pinned seed: marker %+v, %v", p, err)
	}
}

// AC (KIN-183): the demo prints a localhost URL, and passkey sign-in is offered there (WebAuthn allows
// http://localhost without a public URL), while 127.0.0.1 still says no.
func TestDemoOffersPasskeysOnLocalhost(t *testing.T) {
	t.Parallel()
	for addr, want := range map[string]string{"127.0.0.1:8283": "localhost:8283", "[::1]:80": "localhost:80",
		"localhost:9": "localhost:9", ":8080": "localhost:8080"} {
		if got := displayAddr(addr); got != want {
			t.Errorf("displayAddr(%q) = %q, want %q", addr, got, want)
		}
	}
	dir := seededDemo(t)
	base, stop := startServe(t, dir)
	defer stop()
	methods := func(host string) map[string]any {
		req, _ := http.NewRequestWithContext(t.Context(), "GET", base+"/api/auth/methods", nil)
		req.Host = host
		resp, err := newClient(t).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return m
	}
	port := base[strings.LastIndex(base, ":")+1:]
	if m := methods("localhost:" + port); m["passkey"] != true {
		t.Errorf("methods on localhost = %v, want passkey", m)
	}
	if m := methods("127.0.0.1:" + port); m["passkey"] == true {
		t.Errorf("methods on 127.0.0.1 = %v, want no passkey", m)
	}
}

// AC (KIN-183): the demo looks set up and complete: the setup guide is done with, seeded completed tasks carry
// files, the online runner build-01 reports its mirrors and offers the terminal, and no storage report is stale.
func TestDemoDatasetLooksComplete(t *testing.T) {
	t.Parallel()
	dir := seededDemo(t)
	base, stop := startServe(t, dir)
	defer stop()
	s := signInDemo(t, base)
	if g := s.must(200, "GET", "/api/setup/guide", ""); g["dismissed"] != true {
		t.Errorf("setup guide %v, want dismissed in the demo", g)
	}

	_, body := s.do("GET", "/api/tasks", "")
	var list struct {
		Tasks []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	withFiles := 0
	for _, x := range list.Tasks {
		if x.State != "COMPLETED" {
			continue
		}
		var d liveDetail
		_, b := s.do("GET", "/api/tasks/"+x.ID, "")
		if err := json.Unmarshal([]byte(b), &d); err != nil {
			t.Fatal(err)
		}
		if len(d.Artifacts) > 0 {
			withFiles++
		}
	}
	if withFiles < 2 {
		t.Errorf("%d seeded completed tasks have files, want at least 2", withFiles)
	}

	_, body = s.do("GET", "/api/runners", "")
	var runners []struct {
		ID           string `json:"id"`
		Hostname     string `json:"hostname"`
		Capabilities *struct {
			Terminal bool `json:"terminal"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal([]byte(body), &runners); err != nil {
		t.Fatalf("runners %s: %v", body, err)
	}
	i := slices.IndexFunc(runners, func(r struct {
		ID           string `json:"id"`
		Hostname     string `json:"hostname"`
		Capabilities *struct {
			Terminal bool `json:"terminal"`
		} `json:"capabilities"`
	}) bool {
		return r.Hostname == "build-01"
	})
	if i < 0 {
		t.Fatalf("no build-01 in %s", body)
	}
	build01 := runners[i].ID
	_, body = s.do("GET", "/api/runners/"+build01, "")
	if !strings.Contains(body, `"terminal":true`) {
		t.Errorf("build-01 does not offer the terminal: %.400s", body)
	}
	var mirrors struct {
		MeasuredAt *time.Time `json:"measuredAt"`
		Mirrors    []struct {
			Repository string `json:"repository"`
			Bytes      int64  `json:"bytes"`
		} `json:"mirrors"`
	}
	_, body = s.do("GET", "/api/runners/"+build01+"/mirrors", "")
	if err := json.Unmarshal([]byte(body), &mirrors); err != nil || mirrors.MeasuredAt == nil || len(mirrors.Mirrors) == 0 {
		t.Errorf("build-01 mirrors %s: %v", body, err)
	}

	_, body = s.do("GET", "/api/storage/overview", "")
	if strings.Contains(body, `"stale":true`) {
		// The online runners' disks are refreshed by the demo's heartbeats; the offline one has no disk report.
		time.Sleep(500 * time.Millisecond)
		if _, body = s.do("GET", "/api/storage/overview", ""); strings.Contains(body, `"stale":true`) {
			t.Errorf("a stale storage report in the demo: %.600s", body)
		}
	}
}

// AC (KIN-184): in demo mode "Plan with AI" on a CREATED task — a seeded one and a new one — plays to COMPLETED with
// a merged pull request, without other clicks; live pull request numbers never collide with seeded ones.
func TestDemoPlanWithAIReachesTheMerge(t *testing.T) {
	t.Parallel()
	dir := seededDemo(t)
	marker, err := readDemo(dir)
	if err != nil || len(marker.PullRequests) == 0 {
		t.Fatalf("marker %+v, %v: want the seeded pull request numbers", marker, err)
	}
	seededPRs := map[string]bool{}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db", "platform.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer db.Close()
		rows, err := db.QueryContext(t.Context(), "SELECT repository, pr_number FROM change_set_artifacts WHERE pr_number > 0")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var repo string
			var n int
			if err := rows.Scan(&repo, &n); err != nil {
				t.Fatal(err)
			}
			seededPRs[repo+"#"+strconv.Itoa(n)] = true
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}()

	base, stop := startServe(t, dir, "--demo-pace", "5ms")
	defer stop()
	s := signInDemo(t, base)
	_, body := s.do("GET", "/api/tasks", "")
	var list struct {
		Tasks []struct {
			ID, State, Title string
			ProjectID        string `json:"projectId"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	var seeded, project string
	for _, x := range list.Tasks {
		if x.State == "CREATED" && x.Title == "Accessibility fixes for the booking flow" {
			seeded, project = x.ID, x.ProjectID
		}
	}
	if seeded == "" {
		t.Fatalf("no seeded CREATED task in %.400s", body)
	}
	created := s.must(201, "POST", "/api/tasks", `{"projectId":"`+project+`","title":"Show a receipt link after payment"}`)
	fresh, _ := created["task"].(map[string]any)["id"].(string)
	for _, id := range []string{seeded, fresh} {
		s.must(202, "POST", "/api/tasks/"+id+"/plan", "")
	}
	for _, id := range []string{seeded, fresh} {
		deadline := time.Now().Add(e2eWait)
		for {
			_, b := s.do("GET", "/api/tasks/"+id, "")
			var d liveDetail
			if err := json.Unmarshal([]byte(b), &d); err != nil {
				t.Fatal(err)
			}
			if d.Task.State == "COMPLETED" {
				if len(d.PullRequests) != 1 || d.PullRequests[0].Merge != "merged" {
					t.Fatalf("task %s: %+v", id, d.PullRequests)
				}
				var pr struct {
					PullRequests []struct {
						Repository string `json:"repository"`
						Number     int    `json:"number"`
					} `json:"pullRequests"`
				}
				_ = json.Unmarshal([]byte(b), &pr)
				if k := pr.PullRequests[0].Repository + "#" + strconv.Itoa(pr.PullRequests[0].Number); seededPRs[k] {
					t.Errorf("live pull request %s collides with a seeded one", k)
				}
				var plan struct {
					Revision struct {
						CreatedBy string `json:"createdBy"`
						Summary   string `json:"summary"`
						Steps     []struct {
							Key, Title string
							Scope      []string
						} `json:"steps"`
					} `json:"revision"`
				}
				_ = json.Unmarshal([]byte(b), &plan)
				// Copy a presenter shows: no mock jargon, no raw scenario value (the UI names the demo planner).
				if r := plan.Revision; r.CreatedBy != workflowapp.MockPlanner || len(r.Steps) != 1 ||
					strings.Contains(strings.ToLower(r.Summary+r.Steps[0].Title+r.Steps[0].Key+
						strings.Join(r.Steps[0].Scope, " ")), "mock") || r.Steps[0].Key == "success" {
					t.Errorf("task %s plan %+v", id, r)
				}
				break
			}
			if d.Task.State == "FAILED" || d.Task.State == "BLOCKED" || time.Now().After(deadline) {
				t.Fatalf("task %s stayed %s: %.600s", id, d.Task.State, b)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// AC (KIN-184): approving a seeded merge that waits for the Owner (integrate_dev, CI passed) merges it in the demo —
// no dead end — while a seeded pull request whose CI is still running stays as seeded.
func TestDemoApprovedSeededMergeCompletes(t *testing.T) {
	t.Parallel()
	dir := seededDemo(t)
	base, stop := startServe(t, dir, "--demo-pace", "5ms")
	defer stop()
	s := signInDemo(t, base)
	_, body := s.do("GET", "/api/approvals?state=pending", "")
	var pending []struct {
		ID           string `json:"id"`
		TaskID       string `json:"taskId"`
		TaskTitle    string `json:"taskTitle"`
		PlanRevision int    `json:"planRevision"`
		PlanHash     string `json:"planHash"`
		Scope        string `json:"scope"`
	}
	if err := json.Unmarshal([]byte(body), &pending); err != nil {
		t.Fatalf("approvals %s: %v", body, err)
	}
	i := slices.IndexFunc(pending, func(a struct {
		ID           string `json:"id"`
		TaskID       string `json:"taskId"`
		TaskTitle    string `json:"taskTitle"`
		PlanRevision int    `json:"planRevision"`
		PlanHash     string `json:"planHash"`
		Scope        string `json:"scope"`
	}) bool {
		return a.Scope == "integrate_dev" && a.TaskTitle == "Backfill job for the Q3 ledger"
	})
	if i < 0 {
		t.Fatalf("no pending merge approval of the backfill task: %s", body)
	}
	a := pending[i]
	s.stepUpPass = demoPassword // KIN-441: an L2/L3 approval needs a step-up
	s.must(200, "POST", "/api/approvals/"+a.ID+"/approve",
		`{"planRevision":`+strconv.Itoa(a.PlanRevision)+`,"planHash":"`+a.PlanHash+`","comment":""}`)
	deadline := time.Now().Add(e2eWait)
	for {
		_, b := s.do("GET", "/api/tasks/"+a.TaskID, "")
		var d liveDetail
		if err := json.Unmarshal([]byte(b), &d); err != nil {
			t.Fatal(err)
		}
		if d.Task.State == "COMPLETED" && len(d.PullRequests) == 1 && d.PullRequests[0].Merge == "merged" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the approved merge stayed %s: %.600s", d.Task.State, b)
		}
		time.Sleep(20 * time.Millisecond)
	}
	_, body = s.do("GET", "/api/tasks", "")
	if !strings.Contains(body, `"title":"Biometric sign-in on Android"`) {
		t.Fatalf("tasks %.300s", body)
	}
}

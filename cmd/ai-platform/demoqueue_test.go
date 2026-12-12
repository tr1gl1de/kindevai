package main

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	trackerhttp "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
)

// AC (KIN-247, flow test and screens on the demo seed): the served demo has work running on both online runners, work
// queued behind them in priority order with an estimate, work held for the Owner, and blockers of several kinds with
// a chain of cards; everything reads as of the seed's "now", on any day.
func TestDemoShowsBlockersAndAQueue(t *testing.T) {
	t.Parallel()
	base, stop := startServe(t, seededDemo(t))
	defer stop()
	s := newHTTPSession(t, base)
	s.must(200, "POST", "/api/auth/login", `{"login":"`+demoLogin+`","password":"`+demoPassword+`"}`)

	_, body := s.do("GET", "/api/agent-queues", "")
	var q workflowhttp.AgentQueuesView
	if err := json.Unmarshal([]byte(body), &q); err != nil {
		t.Fatalf("queues %s: %v", body, err)
	}
	if !q.GeneratedAt.Equal(demoEpoch) {
		t.Errorf("queues read as of %v, want the seed's now", q.GeneratedAt)
	}
	running := map[string]bool{}
	for _, it := range q.Running {
		if it.ElapsedMs <= 0 || it.ElapsedMs > time.Hour.Milliseconds() || it.ETA == nil || it.ETA.FinishInMs <= 0 {
			t.Errorf("running %s: elapsed %d ms, eta %+v", it.TaskTitle, it.ElapsedMs, it.ETA)
		}
		running[it.TaskTitle] = true
	}
	if len(running) != 2 || !running["Retry failed card captures with backoff"] || !running["Add Apple Pay to checkout"] {
		t.Errorf("running %v", running)
	}
	type row struct{ title, reason, priority string }
	var order []row
	held := 0
	for _, it := range q.Queue {
		if it.Position == 0 {
			held++
			continue
		}
		order = append(order, row{it.TaskTitle, it.WaitReason, it.Priority})
		// Planner runs have no samples to estimate from.
		if it.WaitReason == "runners_busy" && it.Phase != "plan" && it.ETA == nil {
			t.Errorf("%s waits for busy runners without an estimate", it.TaskTitle)
		}
	}
	want := []row{
		{"Alert on ingestion lag over 5 minutes", "runners_busy", ""},
		{"Add 3-D Secure 2 challenge flow", "runners_busy", "high"},
		{"Offline maps for saved trips", "pinned_runner_offline", ""},
		{"Haptic feedback on successful booking", "runners_busy", ""},
	}
	if !slices.Equal(order, want) || held == 0 {
		t.Errorf("queue %+v (held %d), want %+v", order, held, want)
	}

	_, body = s.do("GET", "/api/blockers", "")
	var b trackerhttp.BlockersView
	if err := json.Unmarshal([]byte(body), &b); err != nil {
		t.Fatalf("blockers %s: %v", body, err)
	}
	kinds := map[string]int{}
	chain := 0
	for _, x := range b.Blockers {
		kinds[x.Kind]++
		chain = max(chain, x.ChainLength)
		if x.Since.After(demoEpoch) {
			t.Errorf("%s (%s) blocked since %v, after the seed's now", x.Title, x.Kind, x.Since)
		}
	}
	for _, k := range []string{"approval_plan", "approval_merge", "merge_failed", "failed", "review_findings", "pinned_runner_offline",
		"dependency", "manual", "planning_queued"} {
		if kinds[k] == 0 {
			t.Errorf("no %s blocker in %v", k, kinds)
		}
	}
	if chain != 2 {
		t.Errorf("longest chain %d, want 2", chain)
	}
}

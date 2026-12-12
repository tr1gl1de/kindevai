package domain

import "testing"

func TestPickRunner(t *testing.T) {
	t.Parallel()
	git := func(id string) RunnerCandidate {
		return RunnerCandidate{ID: id, Tools: []string{"git", "claude"}, DiskHeavyAllowed: true}
	}
	full := RunnerCandidate{ID: "a-full", Tools: []string{"git"}, DiskHeavyAllowed: false}
	noGit := RunnerCandidate{ID: "a-nogit", Tools: []string{"claude"}, DiskHeavyAllowed: true}
	tests := []struct {
		name  string
		cands []RunnerCandidate
		caps  []string
		held  map[string]int
		want  string // "" = no runner
	}{
		{"no candidates", nil, []string{"git"}, nil, ""},
		{"only ineligible candidates", []RunnerCandidate{full, noGit}, []string{"git"}, nil, ""},
		{"no capabilities needed still needs disk", []RunnerCandidate{full}, nil, nil, ""},
		{"equal load ties by id", []RunnerCandidate{git("r2"), git("r1"), git("r3")}, []string{"git"}, nil, "r1"},
		{"least loaded wins over a lower id", []RunnerCandidate{git("r1"), git("r2")}, []string{"git"},
			map[string]int{"r1": 1}, "r2"},
		{"fewest held steps", []RunnerCandidate{git("r1"), git("r2"), git("r3")}, []string{"git"},
			map[string]int{"r1": 3, "r2": 2, "r3": 5}, "r2"},
		{"load tie among the least loaded ties by id", []RunnerCandidate{git("r3"), git("r2"), git("r1")}, []string{"git"},
			map[string]int{"r1": 2, "r2": 1, "r3": 1}, "r2"},
		{"idle ineligible runners never win", []RunnerCandidate{full, noGit, git("r1")}, []string{"git"},
			map[string]int{"r1": 7}, "r1"},
		{"missing one of several capabilities", []RunnerCandidate{git("r1"), {ID: "r0", Tools: []string{"git"},
			DiskHeavyAllowed: true}}, []string{"git", "claude"}, map[string]int{"r1": 4}, "r1"},
		{"load of unknown runners is ignored", []RunnerCandidate{git("r2")}, []string{"git"},
			map[string]int{"r1": 0, "gone": 9}, "r2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := PickRunner(tt.cands, tt.caps, tt.held)
			if ok != (tt.want != "") || got.ID != tt.want {
				t.Fatalf("PickRunner = %q, %v; want %q", got.ID, ok, tt.want)
			}
		})
	}
}

// The choice does not depend on the order the candidates are listed in.
func TestPickRunnerIsOrderIndependent(t *testing.T) {
	t.Parallel()
	a := RunnerCandidate{ID: "a", Tools: []string{"git"}, DiskHeavyAllowed: true}
	b := RunnerCandidate{ID: "b", Tools: []string{"git"}, DiskHeavyAllowed: true}
	c := RunnerCandidate{ID: "c", Tools: []string{"git"}, DiskHeavyAllowed: true}
	held := map[string]int{"a": 1}
	for _, order := range [][]RunnerCandidate{{a, b, c}, {c, b, a}, {b, a, c}, {c, a, b}} {
		if got, _ := PickRunner(order, []string{"git"}, held); got.ID != "b" {
			t.Fatalf("order %v picked %q", order, got.ID)
		}
	}
}

// KIN-76: a runner's parallel-step limit, its recent attempt failures and its disk level, and the order in which they
// rank: at the limit a runner is no candidate; then not failing before failing, ok disk before warning before high,
// fewer held steps, smaller id.
func TestPickRunnerFactors(t *testing.T) {
	t.Parallel()
	r := func(id string, opts ...func(*RunnerCandidate)) RunnerCandidate {
		c := RunnerCandidate{ID: id, Tools: []string{"git"}, DiskHeavyAllowed: true}
		for _, o := range opts {
			o(&c)
		}
		return c
	}
	limit := func(n int) func(*RunnerCandidate) { return func(c *RunnerCandidate) { c.MaxParallel = n } }
	fails := func(n int) func(*RunnerCandidate) { return func(c *RunnerCandidate) { c.RecentFailures = n } }
	disk := func(l DiskLevel) func(*RunnerCandidate) { return func(c *RunnerCandidate) { c.Disk = l } }
	tests := []struct {
		name  string
		cands []RunnerCandidate
		held  map[string]int
		want  string // "" = no runner
	}{
		{"at its limit a runner is no candidate", []RunnerCandidate{r("r1", limit(2))}, map[string]int{"r1": 2}, ""},
		{"over its limit (limit lowered) neither", []RunnerCandidate{r("r1", limit(1))}, map[string]int{"r1": 3}, ""},
		{"below its limit it is", []RunnerCandidate{r("r1", limit(2))}, map[string]int{"r1": 1}, "r1"},
		{"no limit (0) is unlimited", []RunnerCandidate{r("r1")}, map[string]int{"r1": 50}, "r1"},
		{"a full runner leaves the step to a busier one", []RunnerCandidate{r("r1", limit(1)), r("r2")},
			map[string]int{"r1": 1, "r2": 4}, "r2"},
		{"one failure is no penalty", []RunnerCandidate{r("r1", fails(1)), r("r2")}, nil, "r1"},
		{"a failing runner ranks after a clean one", []RunnerCandidate{r("r1", fails(FailingAttempts)), r("r2")},
			nil, "r2"},
		{"a failing runner stays eligible", []RunnerCandidate{r("r1", fails(9))}, nil, "r1"},
		{"failing outranks load", []RunnerCandidate{r("r1", fails(2)), r("r2")}, map[string]int{"r2": 5}, "r2"},
		{"disk warning ranks below ok", []RunnerCandidate{r("r1", disk(DiskWarning)), r("r2")}, nil, "r2"},
		{"disk high ranks below warning", []RunnerCandidate{r("r1", disk(DiskHigh)), r("r2", disk(DiskWarning))},
			nil, "r2"},
		{"disk outranks load", []RunnerCandidate{r("r1", disk(DiskWarning)), r("r2")}, map[string]int{"r2": 5}, "r2"},
		{"failing outranks disk", []RunnerCandidate{r("r1", fails(2)), r("r2", disk(DiskHigh))}, nil, "r2"},
		{"all failing: disk then load decide", []RunnerCandidate{r("r1", fails(3), disk(DiskWarning)),
			r("r2", fails(2)), r("r3", fails(2))}, map[string]int{"r2": 1}, "r3"},
		{"critical disk is still never picked", []RunnerCandidate{{ID: "r0", Tools: []string{"git"}}, r("r1", fails(5))},
			nil, "r1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := PickRunner(tt.cands, []string{"git"}, tt.held)
			if ok != (tt.want != "") || got.ID != tt.want {
				t.Fatalf("PickRunner = %q, %v; want %q", got.ID, ok, tt.want)
			}
		})
	}
}

// KIN-76: a step that only runners at their limit could take waits for a runner, and the reason says they are busy.
func TestPickRouteRunnersAtLimit(t *testing.T) {
	t.Parallel()
	busy := RunnerCandidate{ID: "r1", Tools: []string{"git", "claude"}, DiskHeavyAllowed: true, MaxParallel: 1}
	chain := []AgentChoice{{Agent: "claude"}}
	_, _, reason, ok := PickRoute([]RunnerCandidate{busy}, []string{"git"}, map[string]int{"r1": 1}, chain, nil, nil)
	if ok || reason.Code != WaitRunner || reason.Detail != DetailRunnersAtLimit {
		t.Fatalf("PickRoute = %v %+v", ok, reason)
	}
	if !AtLimit([]RunnerCandidate{busy}, []string{"git"}, map[string]int{"r1": 1}) ||
		AtLimit([]RunnerCandidate{busy}, []string{"git"}, nil) {
		t.Fatal("AtLimit")
	}
	if c, _, _, ok := PickRoute([]RunnerCandidate{busy}, []string{"git"}, nil, chain, nil, nil); !ok || c.ID != "r1" {
		t.Fatalf("below the limit: %q %v", c.ID, ok)
	}
}

// KIN-142: a runner whose CLI is at 90% or more of a usage window ranks below the others for that CLI only, and is
// still picked when it is the only one.
func TestPickRouteRanksRunnersNearTheirCLIUsageLimitLower(t *testing.T) {
	t.Parallel()
	tools := []string{"git", "claude", "codex"}
	r1 := RunnerCandidate{ID: "r1", Tools: tools, DiskHeavyAllowed: true}
	r2 := RunnerCandidate{ID: "r2", Tools: tools, DiskHeavyAllowed: true}
	near := func(runner, agent string) bool { return runner == "r1" && agent == "claude" }
	cands := []RunnerCandidate{r1, r2}
	held := map[string]int{"r2": 3} // r2 is busier: without usage data r1 would win
	if c, _, _, ok := PickRoute(cands, nil, held, []AgentChoice{{Agent: "claude"}}, nil, near); !ok || c.ID != "r2" || c.NearLimit {
		t.Fatalf("claude: %q %v", c.ID, ok)
	}
	if c, _, _, ok := PickRoute(cands, nil, held, []AgentChoice{{Agent: "codex"}}, nil, near); !ok || c.ID != "r1" {
		t.Fatalf("codex: %q %v", c.ID, ok)
	}
	if c, _, _, ok := PickRoute([]RunnerCandidate{r1}, nil, nil, []AgentChoice{{Agent: "claude"}}, nil, near); !ok || c.ID != "r1" || !c.NearLimit {
		t.Fatalf("only runner: %q %v", c.ID, ok)
	}
	// A failing runner still ranks after one that is merely near its limit.
	failing := r2
	failing.RecentFailures = FailingAttempts
	if c, _, _, ok := PickRoute([]RunnerCandidate{r1, failing}, nil, nil, []AgentChoice{{Agent: "claude"}}, nil, near); !ok || c.ID != "r1" {
		t.Fatalf("failing vs near: %q %v", c.ID, ok)
	}
}

// KIN-289: a runner whose public address nobody confirmed takes no CLI step but still the others; one whose address
// check fails ranks last and is never skipped.
func TestPickRouteAndTheEgressAddressCheck(t *testing.T) {
	t.Parallel()
	r := func(id string, noAI, failing bool) RunnerCandidate {
		return RunnerCandidate{ID: id, Tools: []string{"git", "claude"}, DiskHeavyAllowed: true, NoAI: noAI, EgressFailing: failing}
	}
	chain := []AgentChoice{{Agent: "claude"}}
	for _, c := range []struct {
		name  string
		cands []RunnerCandidate
		held  map[string]int
		want  string
	}{
		{"undecided is left out", []RunnerCandidate{r("a", true, false), r("b", false, false)}, map[string]int{"b": 5}, "b"},
		{"failing ranks last", []RunnerCandidate{r("a", false, true), r("b", false, false)}, map[string]int{"b": 5}, "b"},
		{"failing alone is still tried", []RunnerCandidate{r("a", false, true)}, nil, "a"},
	} {
		got, _, _, ok := PickRoute(c.cands, []string{"git"}, c.held, chain, nil, nil)
		if !ok || got.ID != c.want {
			t.Errorf("%s: %q %v", c.name, got.ID, ok)
		}
	}
	_, _, why, ok := PickRoute([]RunnerCandidate{r("a", true, false)}, nil, nil, chain, nil, nil)
	if ok || why.Code != WaitRunner || why.Detail != DetailEgressUndecided {
		t.Fatalf("undecided only: %v %+v", ok, why)
	}
	if got, ok := PickRunner([]RunnerCandidate{r("a", true, false)}, []string{"git"}, nil); !ok || got.ID != "a" {
		t.Fatal("a step without a CLI must still run there")
	}
}

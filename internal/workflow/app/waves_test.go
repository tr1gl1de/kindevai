package app

import (
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

func item(id, issue, repo string, areas []string, migration bool) startItem {
	t := domain.Task{ID: id, ProjectID: "p1", YouTrackIssue: issue}
	return startItem{Task: t, Wave: domain.WaveTask{ID: id, Number: issueNumber(t, 0), Repos: []string{repo}, Areas: areas, Migration: migration}}
}

func rank(items ...startItem) []startItem {
	for i := range items {
		items[i].Wave.Priority = i
	}
	return items
}

// KIN-536 review: two tasks with the same issue number (LOC-5, KIN-5) share a port slot and must not start together;
// each is matched back to its own wave, not by number.
func TestDecideStartsMatchesTasksByIDNotNumber(t *testing.T) {
	t.Parallel()
	a, b := item("a", "LOC-5", "api", []string{"api:x"}, false), item("b", "KIN-5", "web", []string{"web:y"}, false)
	start, hold := decideStarts(rank(a, b), nil, map[string]int{"p1": 6})
	if !start["a"] || start["b"] || hold["b"].Wait != WaitTaskOverlap || hold["b"].Detail != "LOC-5" {
		t.Fatalf("start %v hold %+v", start, hold)
	}
}

// A task waiting for running work is not overtaken by later tasks that conflict with it (no starvation).
func TestDecideStartsDoesNotBackfillPastABlockedTask(t *testing.T) {
	t.Parallel()
	running := item("run", "KIN-1", "api", []string{"api:db"}, false)
	big := item("big", "KIN-2", "api", nil, false) // the whole repo: waits for run
	small := item("small", "KIN-3", "api", []string{"api:ui"}, false)
	other := item("other", "KIN-4", "web", nil, false)
	start, hold := decideStarts(rank(big, small, other), map[string][]startItem{"p1": {running}}, map[string]int{"p1": 6})
	if start["big"] || start["small"] || !start["other"] {
		t.Fatalf("start %v", start)
	}
	if hold["big"].Wait != WaitTaskOverlap || hold["big"].Detail != "KIN-1" || hold["small"].Detail != "KIN-2" {
		t.Fatalf("hold %+v", hold)
	}
	// Once the running task is done the big one starts first.
	start, _ = decideStarts(rank(big, small, other), nil, map[string]int{"p1": 6})
	if !start["big"] || start["small"] {
		t.Fatalf("after: %v", start)
	}
}

func TestDecideStartsNamesMigrationLaneAndSlots(t *testing.T) {
	t.Parallel()
	m1, m2 := item("m1", "KIN-1", "api", []string{"api:a"}, true), item("m2", "KIN-2", "web", []string{"web:b"}, true)
	n := item("n", "KIN-3", "docs", []string{"docs:c"}, false)
	start, hold := decideStarts(rank(m1, m2, n), nil, map[string]int{"p1": 1})
	if !start["m1"] || hold["m2"].Wait != WaitMigrationLane || hold["m2"].Detail != "KIN-1" || hold["n"].Wait != WaitTaskSlots {
		t.Fatalf("start %v hold %+v", start, hold)
	}
}

func TestTouchesOfScopes(t *testing.T) {
	t.Parallel()
	step := func(scope ...string) domain.Plan {
		return domain.Plan{Steps: []domain.PlanStep{{Key: "s", Repository: "api", Scope: scope}}}
	}
	for _, tc := range []struct {
		name  string
		scope []string
		areas []string // nil: the whole repository
		migr  bool
	}{
		{"bounded context", []string{"internal/workflow/app/x.go", "internal/runners/"}, []string{"api:internal/workflow", "api:internal/runners"}, false},
		{"cmd", []string{"cmd/ai-platform/main.go"}, []string{"api:cmd/ai-platform"}, false},
		{"dot dir stays", []string{"./.github/workflows/ci.yml"}, []string{"api:.github"}, false},
		{"leading slash", []string{"/web/src"}, []string{"api:web"}, false},
		{"backslash", []string{`web\src\x.ts`}, []string{"api:web"}, false},
		{"glob **", []string{"**/x.go"}, nil, false},
		{"glob *", []string{"internal/*.go"}, nil, false},
		{"brace", []string{"{a,b}/x"}, nil, false},
		{"parent", []string{"../other/x"}, nil, false},
		{"parent inside", []string{"a/../../x"}, nil, false},
		{"empty scope", nil, nil, false},
		{"migrations dir", []string{"internal/platform/db/migrations/"}, []string{"api:internal/platform"}, true},
	} {
		got := touchesOf(step(tc.scope...))
		if !slices.Equal(got.areas, tc.areas) || got.migration != tc.migr {
			t.Errorf("%s: areas %v migration %v, want %v %v", tc.name, got.areas, got.migration, tc.areas, tc.migr)
		}
	}
}

func TestFreeSlots(t *testing.T) {
	t.Parallel()
	r := func(id string, limit int) Candidate { return Candidate{ID: id, MaxParallel: limit} }
	for _, tc := range []struct {
		name  string
		cands []Candidate
		held  map[string]int
		alert bool
		want  int
	}{
		{"no runner: bounded by the ceiling", nil, nil, false, 6},
		{"a runner without an owner value counts as the ceiling", []Candidate{r("r1", 0)}, nil, false, 6},
		{"a limit above the ceiling is cut", []Candidate{r("r1", 20)}, nil, false, 6},
		{"shared runner: other projects' steps count", []Candidate{r("r1", 4)}, map[string]int{"r1": 3}, false, 1},
		{"two runners add up", []Candidate{r("r1", 2), r("r2", 3)}, map[string]int{"r1": 1}, false, 4},
		{"full: one task starts to raise the alert", []Candidate{r("r1", 2)}, map[string]int{"r1": 2}, false, 1},
		{"full and the alert is out: none", []Candidate{r("r1", 2)}, map[string]int{"r1": 2}, true, 0},
	} {
		if got := freeSlots(tc.cands, tc.held, 6, tc.alert); got != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, got, tc.want)
		}
	}
}

package domain

import (
	"errors"
	"strings"
	"testing"
)

// resolve runs the merging implementation of a conflict round: the runner reports the conflicts, then the attempt's
// end with the merge's outcome (into: the merged commit, "" when the merge was dropped) and the handoff summary.
func resolve(t *testing.T, e *Execution, id string, conflicts []ConflictFile, into string, unresolved []string, summary string) (stop string) {
	t.Helper()
	f := runPhase(t, e, id, "r1", implClaim)
	stop, _, err := e.RecordConflicts(id, "r1", f, conflicts, len(conflicts))
	if err != nil {
		t.Fatal(err)
	}
	if stop != "" {
		return stop
	}
	if !e.RecordTests(id, "r1", f, TestRun{Command: "make test", ExitCode: 0}) {
		t.Fatal("tests not recorded")
	}
	base := "dev2"
	if into == "" {
		base = "head1"
	}
	e.RecordChanges(id, "r1", f, WorkChanges{BaseSHA: base, HeadSHA: "merge1", Files: []string{"api/x.go"}, Total: 1,
		MergedInto: into, Unresolved: unresolved})
	e.RecordAgentReport(id, "r1", f, AgentReport{Result: `{"summary":"` + summary + `","docs":[],"openQuestions":[]}`})
	if err := e.Succeed(id, "r1", f, t0); err != nil {
		t.Fatal(err)
	}
	return ""
}

var oneConflict = []ConflictFile{{Path: "api/x.go", Lines: 12}}

// KIN-389: a conflicting published step is reopened for a resolution round: the implementer merges the integration
// branch (told it is a conflict resolution), the resolution is reviewed and pushed as a fast-forward of the branch;
// the published resolution says what conflicted and how the agent resolved it.
func TestAConflictRoundResolvesReviewsAndPublishes(t *testing.T) {
	t.Parallel()
	e, id := published(t)
	if err := e.ReopenForConflict(id, t0); err != nil {
		t.Fatal(err)
	}
	s := e.Step(id)
	if e.State != ExecutionRunning || s.State != StepReady || !s.MergesBase() || s.ConflictRound != 1 || s.PinnedRunner != "r1" {
		t.Fatalf("reopened: %s %s merges %v round %d", e.State, s.State, s.MergesBase(), s.ConflictRound)
	}
	if fb := s.RetryFeedback(); !strings.Contains(fb, "conflict resolution round 1 of 3") {
		t.Fatalf("feedback %q", fb)
	}
	if stop := resolve(t, &e, id, oneConflict, "dev2", nil, "kept both handlers"); stop != "" {
		t.Fatal(stop)
	}
	if e.Step(id).MergesBase() || e.Step(id).Phase != PhaseReview {
		t.Fatalf("after the resolution: phase %s", e.Step(id).Phase)
	}
	reviewWith(t, &e, id, `{"verdict":"approve","summary":"ok","findings":[]}`)
	publishHead(t, &e, id, "merge1")
	s = e.Step(id)
	p, ok := s.Published()
	if e.State != ExecutionSucceeded || !ok || p.HeadSHA != "merge1" || s.Resolving {
		t.Fatalf("published %+v %v, execution %s resolving %v", p, ok, e.State, s.Resolving)
	}
	r, ok := s.LastResolution()
	if !ok || r.Round != 1 || r.Summary != "kept both handlers" || !r.Approved || r.Tests != TestsPassed ||
		len(r.Files) != 1 || r.Files[0] != "api/x.go" || r.Beyond {
		t.Fatalf("resolution %+v %v", r, ok)
	}
}

// KIN-389: conflicts left unresolved, or a merge the agent dropped, fail the attempt; after the attempt budget the
// round stops for a person and the step is back on its published work.
func TestAnUnresolvedConflictStopsTheRoundAfterTheAttempts(t *testing.T) {
	t.Parallel()
	e, id := published(t)
	if err := e.ReopenForConflict(id, t0); err != nil {
		t.Fatal(err)
	}
	resolve(t, &e, id, oneConflict, "", []string{"api/x.go"}, "")
	s := e.Step(id)
	if e.State != ExecutionRunning || s.State != StepReady || !s.MergesBase() ||
		!strings.Contains(s.RetryFeedback(), "the conflicts are not resolved in api/x.go") {
		t.Fatalf("after one failure: %s %s %q", e.State, s.State, s.RetryFeedback())
	}
	resolve(t, &e, id, oneConflict, "", nil, "")
	s = e.Step(id)
	p, ok := s.Published()
	if e.State != ExecutionSucceeded || s.State != StepSucceeded || s.Resolving || s.ConflictStop != ConflictStopFailed ||
		!ok || p.HeadSHA != "head1" {
		t.Fatalf("stopped: %s %s resolving %v stop %q published %+v", e.State, s.State, s.Resolving, s.ConflictStop, p)
	}
	if last := s.Attempts[len(s.Attempts)-1]; !strings.Contains(last.Error, "never abort, reset or rebase") {
		t.Fatalf("last attempt: %q", last.Error)
	}
	if _, ok := s.LastResolution(); ok {
		t.Fatal("a stopped round published a resolution")
	}
}

// KIN-389: conflicts over the limits, or in protected, generated or binary files, stop the round at once; a person's
// leave allows one more round beyond the limits, which then never stops on them.
func TestConflictLimitsStopTheRoundUnlessAPersonAllowsIt(t *testing.T) {
	t.Parallel()
	many := make([]ConflictFile, MaxConflictFiles+1)
	for i := range many {
		many[i] = ConflictFile{Path: "api/f" + string(rune('a'+i)) + ".go", Lines: 2}
	}
	for name, c := range map[string]struct {
		files []ConflictFile
		stop  string
	}{
		"files":     {many, ConflictStopTooLarge},
		"lines":     {[]ConflictFile{{Path: "api/x.go", Lines: MaxConflictLines + 1}}, ConflictStopTooLarge},
		"binary":    {[]ConflictFile{{Path: "api/logo.png", Binary: true}}, ConflictStopProtected},
		"lockfile":  {[]ConflictFile{{Path: "web/package-lock.json", Lines: 4}}, ConflictStopProtected},
		"workflow":  {[]ConflictFile{{Path: ".github/workflows/ci.yml", Lines: 4}}, ConflictStopProtected},
		"migration": {[]ConflictFile{{Path: "internal/platform/db/migrations/0089_x.sql", Lines: 4}}, ConflictStopProtected},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, id := published(t)
			if err := e.ReopenForConflict(id, t0); err != nil {
				t.Fatal(err)
			}
			f := runPhase(t, &e, id, "r1", implClaim)
			stop, why, err := e.RecordConflicts(id, "r1", f, c.files, len(c.files))
			if err != nil || stop != c.stop || why == "" {
				t.Fatalf("stop %q why %q err %v", stop, why, err)
			}
			if err := e.StopResolution(id, stop, why, t0); err != nil {
				t.Fatal(err)
			}
			s := e.Step(id)
			if e.State != ExecutionSucceeded || s.State != StepSucceeded || s.ConflictStop != c.stop {
				t.Fatalf("stopped: %s %s %q", e.State, s.State, s.ConflictStop)
			}
			if !s.AllowConflictRound() || s.ConflictStop != "" || !s.ConflictAllowed {
				t.Fatal("the person's leave was not recorded")
			}
			if err := e.ReopenForConflict(id, t0); err != nil {
				t.Fatal(err)
			}
			if stop := resolve(t, &e, id, c.files, "dev2", nil, "resolved anyway"); stop != "" {
				t.Fatalf("a round beyond the limits stopped: %s", stop)
			}
			reviewWith(t, &e, id, `{"verdict":"approve","summary":"ok","findings":[]}`)
			publishHead(t, &e, id, "merge1")
			if r, ok := e.Step(id).LastResolution(); !ok || !r.Beyond || r.Round != 2 {
				t.Fatalf("resolution %+v %v", r, ok)
			}
		})
	}
}

// KIN-389: at most MaxConflictRounds rounds per step; then ErrConflictBudgetExhausted and nothing changes.
func TestConflictRoundsAreBounded(t *testing.T) {
	t.Parallel()
	e, id := published(t)
	for i := range MaxConflictRounds {
		if err := e.ReopenForConflict(id, t0); err != nil {
			t.Fatalf("round %d: %v", i+1, err)
		}
		resolve(t, &e, id, oneConflict, "dev2", nil, "ok")
		reviewWith(t, &e, id, `{"verdict":"approve","summary":"ok","findings":[]}`)
		publishHead(t, &e, id, "merge1")
	}
	before := e.Clone()
	if err := e.ReopenForConflict(id, t0); !errors.Is(err, ErrConflictBudgetExhausted) {
		t.Fatalf("%v", err)
	}
	if e.State != before.State || e.Step(id).State != StepSucceeded {
		t.Fatal("a refused round changed the execution")
	}
}

// KIN-389: a resolution the review keeps rejecting stops the round instead of failing the task.
func TestARejectedResolutionStopsTheRound(t *testing.T) {
	t.Parallel()
	e, id := published(t)
	if err := e.ReopenForConflict(id, t0); err != nil {
		t.Fatal(err)
	}
	resolve(t, &e, id, oneConflict, "dev2", nil, "ok")
	for range MaxFixRounds {
		reviewWith(t, &e, id, changes)
		implement(t, &e, id)
	}
	reviewWith(t, &e, id, changes)
	s := e.Step(id)
	if e.State != ExecutionSucceeded || s.State != StepSucceeded || s.ConflictStop != ConflictStopFailed {
		t.Fatalf("%s %s %q", e.State, s.State, s.ConflictStop)
	}
}

func TestProtectedConflictPath(t *testing.T) {
	t.Parallel()
	for p, want := range map[string]bool{
		"api/handler.go": false, "README.md": false, "docs/guide.md": false, "web/src/app.tsx": false,
		"go.sum": true, "web/yarn.lock": true, "CLAUDE.md": true, "sub/AGENTS.md": true, ".claude/settings.json": true,
		".github/workflows/ci.yml": true, "vendor/x/y.go": true, "web/dist/app.js": true, "app.min.js": true,
		"api/types.pb.go": true, "db/migrations/001.sql": true, ".env.local": true, "pkg/zz_generated.deepcopy.go": true,
	} {
		if got := ProtectedConflictPath(p); got != want {
			t.Errorf("%s: %v, want %v", p, got, want)
		}
	}
}

// KIN-389 (owner): what a person reads about a resolution is prose: no code, diff or conflict markers.
func TestPlainWordsDropsCode(t *testing.T) {
	t.Parallel()
	in := "Both tasks changed the login check in `auth.go`.\n```go\nif err != nil {\n\treturn err\n}\n```\n" +
		"<<<<<<< HEAD\n=======\n>>>>>>> dev\n+\tnewLine()\nI kept dev's rate limit and the task's `if user == nil { panic() }` guard.\n"
	got := PlainWords(in)
	want := "Both tasks changed the login check in auth.go. I kept dev's rate limit and the task's … guard."
	if got != want {
		t.Fatalf("got %q\nwant %q", got, want)
	}
	if PlainWords("```\nx := 1\n```") != "" {
		t.Fatal("code only is no summary")
	}
}

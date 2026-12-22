package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// togetherEnv is a task over two repositories (web depends on api) with both pull requests open: api#40 at h-api, web#41 at
// h-web.
func togetherEnv(t *testing.T) (ciEnv, domain.Task) {
	t.Helper()
	e := newCIEnv()
	e.svc.Access = fakeAccess{"owner": {"p1": RoleOwner}}
	e.pool.set("p1", cliRunner("r1", "claude", "codex"))
	task := e.task(t, apiThenWeb())
	for _, key := range []string{"api", "web"} {
		e.publishStep(t, task, key, "h-"+key)
		if err := e.drain(t); err != nil {
			t.Fatal(err)
		}
	}
	return e, task
}

func (e ciEnv) art(t *testing.T, taskID, repository string) domain.GitArtifact {
	t.Helper()
	arts, err := e.svc.TaskChangeSet(t.Context(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range arts {
		if a.Repository == repository {
			return a
		}
	}
	t.Fatalf("no pull request in %s: %+v", repository, arts)
	return domain.GitArtifact{}
}

// checkCI sets the CI of the repository's head and has it checked.
func (e ciEnv) checkCI(t *testing.T, taskID, repository string, st CIStatus, delivery string) {
	t.Helper()
	a := e.art(t, taskID, repository)
	e.ci.set(a.HeadSHA, st)
	e.ciEvent(t, a, delivery)
}

func (e ciEnv) mergedRepositories() string {
	var out []string
	for _, m := range e.ci.merged() {
		out = append(out, m.Repository)
	}
	return strings.Join(out, " ")
}

// AC: no first merge before every pull request of the task is green; then in the order of dependsOn.
func TestNothingIsMergedBeforeAllPullRequestsAreGreen(t *testing.T) {
	t.Parallel()
	e, task := togetherEnv(t)
	e.checkCI(t, task.ID, "api", CIStatus{State: domain.CIPassed}, "d1")
	if got := e.mergedRepositories(); got != "" {
		t.Fatalf("merged %q while the CI of web runs", got)
	}
	a := e.art(t, task.ID, "api")
	if a.Merge != domain.MergeWaiting || !strings.HasPrefix(a.MergeError, domain.HoldOthers) || !strings.Contains(a.MergeError, "web#41 (CI has not finished)") {
		t.Fatalf("why api waits: %q %q", a.Merge, a.MergeError)
	}
	if got := e.audit.last(KindMergeHeld); got.Details["reasonCode"] != ReasonOthersNotReady {
		t.Fatalf("audit %+v", got)
	}
	e.checkCI(t, task.ID, "web", CIStatus{State: domain.CIPassed}, "d2")
	if got := e.mergedRepositories(); got != "api web" {
		t.Fatalf("merged %q", got)
	}
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted {
		t.Fatalf("task %s", tk.State)
	}
}

// AC: red CI in one repository: nothing is merged, its step gets a fix round, and the new head is waited for.
func TestRedCIInOneRepositoryMergesNothing(t *testing.T) {
	t.Parallel()
	e, task := togetherEnv(t)
	e.checkCI(t, task.ID, "web", CIStatus{State: domain.CIFailed, Detail: "unit failed"}, "d1")
	e.checkCI(t, task.ID, "api", CIStatus{State: domain.CIPassed}, "d2")
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskRunning || e.mergedRepositories() != "" {
		t.Fatalf("task %s, merged %q", tk.State, e.mergedRepositories())
	}
	fix := e.publishStep(t, task, "web", "h-web2")
	if !strings.Contains(fix.Prompt, "unit failed") || !strings.Contains(fix.Prompt, "did api") {
		t.Fatalf("fix round prompt:\n%s", fix.Prompt)
	}
	if err := e.drain(t); err != nil {
		t.Fatal(err)
	}
	e.checkCI(t, task.ID, "api", CIStatus{State: domain.CIPassed}, "d3")
	if got := e.mergedRepositories(); got != "" {
		t.Fatalf("merged %q before the new head is green", got)
	}
	e.checkCI(t, task.ID, "web", CIStatus{State: domain.CIPassed}, "d4")
	if got := e.mergedRepositories(); got != "api web" {
		t.Fatalf("merged %q", got)
	}
}

func (e ciEnv) bothGreen(t *testing.T, task domain.Task, delivery string) {
	t.Helper()
	for _, r := range []string{"api", "web"} {
		e.ci.set(e.art(t, task.ID, r).HeadSHA, CIStatus{State: domain.CIPassed})
	}
	e.ciEvent(t, e.art(t, task.ID, "web"), delivery+"-web")
	e.ciEvent(t, e.art(t, task.ID, "api"), delivery+"-api")
}

// AC: a later merge fails: the task says what is merged, what is not and what to do; the Owner's retry goes on from there.
func TestAFailedLaterMergeSaysWhatIsMerged(t *testing.T) {
	t.Parallel()
	e, task := togetherEnv(t)
	e.ci.mergeErrs = map[string]error{"web": messaging.Permanent(fmt.Errorf("GitHub refused the merge"))}
	e.bothGreen(t, task, "d1")
	tk, _ := e.state(t, task.ID)
	if tk.State != domain.TaskBlocked || tk.BlockReason != domain.WaitCI {
		t.Fatalf("task %s %s", tk.State, tk.BlockReason)
	}
	for _, want := range []string{"GitHub refused the merge", "Merged and staying merged: api#40.", "Not merged: web#41.", "retry the merge", "revert"} {
		if !strings.Contains(tk.Reason.Detail, want) {
			t.Errorf("no %q in: %s", want, tk.Reason.Detail)
		}
	}
	e.ci.mergeErrs = nil
	if _, err := e.svc.RetryMergeAs(t.Context(), owner, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.drain(t); err != nil {
		t.Fatal(err)
	}
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted || e.mergedRepositories() != "api web web" {
		t.Fatalf("after the retry: %s, merged %q", tk.State, e.mergedRepositories())
	}
}

// What GitHub already knows will fail is found before the first merge, whichever pull request it is.
func TestAKnownObstacleHoldsAllMerges(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]PullRequestCheck{"rule": {Blocked: true}, "status": {NotGreen: true}, "unknown": {Unknown: true}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, task := togetherEnv(t)
			e.ci.checks = map[string]PullRequestCheck{"web": c, "api": {Clean: true}}
			e.bothGreen(t, task, "d1")
			if a := e.art(t, task.ID, "web"); e.mergedRepositories() != "" || a.Merge != domain.MergeWaiting || a.MergeError == "" {
				t.Fatalf("merged %q, web %s %q", e.mergedRepositories(), a.Merge, a.MergeError)
			}
			e.clock.Add(domain.NoCIBlockAfter + time.Minute)
			e.bothGreen(t, task, "d2")
			tk, _ := e.state(t, task.ID)
			if tk.State != domain.TaskBlocked || e.mergedRepositories() != "" || strings.Contains(tk.Reason.Detail, "staying merged") {
				t.Fatalf("half an hour later: %s %q, merged %q", tk.State, tk.Reason.Detail, e.mergedRepositories())
			}
			e.ci.checks = nil
			if _, err := e.svc.RetryMergeAs(t.Context(), owner, task.ID); err != nil {
				t.Fatal(err)
			}
			if err := e.drain(t); err != nil {
				t.Fatal(err)
			}
			if got := e.mergedRepositories(); got != "api web" {
				t.Fatalf("after the retry: merged %q", got)
			}
		})
	}
}

// KIN-389: a pull request that conflicts is found before the first merge; the agent resolves that repository (its
// step only), and nothing is merged until every pull request is green again.
func TestAConflictBeforeTheFirstMergeIsResolvedFirst(t *testing.T) {
	t.Parallel()
	e, task := togetherEnv(t)
	e.ci.checks = map[string]PullRequestCheck{"web": {Conflict: true}, "api": {Clean: true}}
	e.bothGreen(t, task, "d1")
	tk, ex := e.state(t, task.ID)
	if tk.State != domain.TaskRunning || e.mergedRepositories() != "" || !ex.StepByKey("web").Resolving || ex.StepByKey("api").Resolving {
		t.Fatalf("task %s merged %q web %+v", tk.State, e.mergedRepositories(), ex.StepByKey("web"))
	}
}

func TestAMovedHeadElsewhereBlocksBeforeAnythingIsMerged(t *testing.T) {
	t.Parallel()
	e, task := togetherEnv(t)
	e.ci.checkErrs = map[string]error{"web": ErrHeadMoved}
	e.bothGreen(t, task, "d1")
	tk, _ := e.state(t, task.ID)
	if tk.State != domain.TaskBlocked || e.mergedRepositories() != "" || !strings.Contains(tk.Reason.Detail, "web#41") {
		t.Fatalf("%s %q, merged %q", tk.State, tk.Reason.Detail, e.mergedRepositories())
	}
}

// Somebody merged the later pull request on GitHub: that is no obstacle.
func TestAPullRequestMergedByHandDoesNotHoldTheOthers(t *testing.T) {
	t.Parallel()
	e, task := togetherEnv(t)
	e.ci.checks = map[string]PullRequestCheck{"web": {Merged: true, Unknown: true}}
	e.onGitHub("web", byPerson("h-web"))
	e.bothGreen(t, task, "d1")
	if got := e.mergedRepositories(); got != "api" { // KIN-611: web is recorded as merged on GitHub, not asked for
		t.Fatalf("merges asked %q", got)
	}
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted {
		t.Fatalf("task %s: %s", tk.State, tk.Reason.Detail)
	}
}

// A green pull request does not wake a task that another one holds: the CI reconciliation would otherwise unblock and block
// it again every minute, each time with a notification.
func TestAGreenPullRequestDoesNotWakeATaskAnotherOneHolds(t *testing.T) {
	t.Parallel()
	blocked := func(t *testing.T, e ciEnv, task domain.Task) domain.Task {
		t.Helper()
		tk, _ := e.state(t, task.ID)
		if tk.State != domain.TaskBlocked || tk.BlockReason != domain.WaitCI {
			t.Fatalf("task %s %s", tk.State, tk.BlockReason)
		}
		return tk
	}
	for name, hold := range map[string]func(t *testing.T, e ciEnv, task domain.Task){
		"a refused merge": func(t *testing.T, e ciEnv, task domain.Task) {
			e.ci.checkErrs = map[string]error{"web": ErrHeadMoved}
			e.bothGreen(t, task, "d1")
		},
		"no CI": func(t *testing.T, e ciEnv, task domain.Task) {
			e.checkCI(t, task.ID, "web", CIStatus{State: domain.CIPending, NoChecks: true}, "d1")
			e.clock.Add(domain.NoCIBlockAfter + time.Minute)
			e.checkCI(t, task.ID, "web", CIStatus{State: domain.CIPending, NoChecks: true}, "d2")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, task := togetherEnv(t)
			hold(t, e, task)
			before := blocked(t, e, task)
			for i := range 3 {
				e.clock.Add(time.Minute)
				e.checkCI(t, task.ID, "api", CIStatus{State: domain.CIPassed}, fmt.Sprint("again", i))
			}
			if after := blocked(t, e, task); after.Version != before.Version {
				t.Fatalf("the task changed %d times", after.Version-before.Version)
			}
			if got := e.mergedRepositories(); got != "" {
				t.Fatalf("merged %q", got)
			}
		})
	}
}

// Once the obstacle is gone by itself, the green checks take the task on without the Owner.
func TestATaskBlockedOnMissingCIGoesOnOnceAllAreGreen(t *testing.T) {
	t.Parallel()
	e, task := togetherEnv(t)
	e.checkCI(t, task.ID, "api", CIStatus{State: domain.CIPassed}, "d0")
	e.checkCI(t, task.ID, "web", CIStatus{State: domain.CIPending, NoChecks: true}, "d1")
	e.clock.Add(domain.NoCIBlockAfter + time.Minute)
	e.checkCI(t, task.ID, "web", CIStatus{State: domain.CIPending, NoChecks: true}, "d2")
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskBlocked {
		t.Fatalf("task %s", tk.State)
	}
	e.checkCI(t, task.ID, "web", CIStatus{State: domain.CIPassed}, "d3")
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted || e.mergedRepositories() != "api web" {
		t.Fatalf("task %s, merged %q", tk.State, e.mergedRepositories())
	}
}

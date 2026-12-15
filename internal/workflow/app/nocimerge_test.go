package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-436: a repository without any CI is merged like after a green CI, by default, once the merge is allowed. The
// approvals context answers MayMergeWithoutCI (no "require CI", no pause, no "ask me"); a default that nobody set
// has no author.

// noCIDefaultEnv is a task whose merge the risk policy allows, in a project that does not require CI.
func noCIDefaultEnv() ciEnv {
	e := newCIEnv()
	e.gate.withoutCI = &Allowance{}
	e.ci.check = PullRequestCheck{Clean: true}
	return e
}

func TestTheNoCIWindowIsThreeMinutes(t *testing.T) {
	t.Parallel()
	if domain.NoCIMergeAfter != 3*time.Minute {
		t.Fatalf("NoCIMergeAfter = %s", domain.NoCIMergeAfter)
	}
}

// Acceptance: 0 check runs and 0 statuses, the window passed, the merge is allowed → merged with the reason
// "no CI checks configured".
func TestNoCIChecksConfiguredMergesAfterTheWindow(t *testing.T) {
	t.Parallel()
	e := noCIDefaultEnv()
	task, _ := e.opened(t)
	e.ci.set("h1", noChecks())
	e.reconcile(t)
	e.clock.Add(domain.NoCIMergeAfter - time.Second)
	e.reconcile(t)
	if len(e.ci.merged()) != 0 {
		t.Fatal("merged inside the window")
	}
	e.clock.Add(time.Second)
	e.reconcile(t)
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted || len(e.ci.merged()) != 1 {
		t.Fatalf("task %s merges %v", tk.State, e.ci.merged())
	}
	m, ok := e.auditEntry(KindMerged)
	if !ok || m.Details["ciWaived"] != "true" || m.Details["ciWaivedReason"] != NoCIChecksConfigured {
		t.Errorf("audit %+v", m)
	}
	if !slices.Equal(e.gate.recorded, []string{"merge_without_ci api h1 "}) {
		t.Errorf("recorded %v", e.gate.recorded)
	}
}

// Acceptance: CI that starts inside the window is waited for; nothing is merged without it.
func TestCIThatStartsInsideTheWindowIsAwaited(t *testing.T) {
	t.Parallel()
	e := noCIDefaultEnv()
	task, _ := e.opened(t)
	e.ci.set("h1", noChecks())
	e.reconcile(t)
	e.clock.Add(domain.NoCIMergeAfter - time.Minute)
	e.ci.set("h1", CIStatus{State: domain.CIPending})
	for range 5 {
		e.reconcile(t)
		e.clock.Add(domain.NoCIMergeAfter)
	}
	if len(e.ci.merged()) != 0 {
		t.Fatalf("merged without waiting for CI: %v", e.ci.merged())
	}
	if a := e.artifact(t, task.ID); a.CIWaivedHead != "" {
		t.Fatalf("waived: %+v", a)
	}
	e.ci.set("h1", CIStatus{State: domain.CIPassed})
	e.reconcile(t)
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted {
		t.Fatalf("after green CI: %s", tk.State)
	}
	if m, _ := e.auditEntry(KindMerged); m.Details["ciWaived"] != "" {
		t.Errorf("a green merge says CI was waived: %+v", m)
	}
}

// Acceptance: a check that appears after the decision is waited for: the Control Plane reads the status again
// right before the merge.
func TestACheckThatAppearsAfterTheDecisionIsAwaited(t *testing.T) {
	t.Parallel()
	e := noCIDefaultEnv()
	task, _ := e.opened(t)
	e.ci.set("h1", noChecks())
	e.reconcile(t)
	e.clock.Add(domain.NoCIMergeAfter)
	e.ci.onCheck = func() { // GitHub is asked whether the repository has CI: meanwhile a check run starts
		e.ci.onCheck = nil
		e.ci.status["h1"] = CIStatus{State: domain.CIPending}
	}
	e.reconcile(t)
	if len(e.ci.merged()) != 0 {
		t.Fatalf("merged past a running check: %v", e.ci.merged())
	}
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskVerifying {
		t.Fatalf("task %s", tk.State)
	}
}

// Acceptance: a required check (or anything else GitHub holds the pull request for) that never reports blocks the
// merge with a reason that says so, and the task goes to the Owner after NoCIBlockAfter.
func TestARequiredCheckThatNeverReportsHoldsTheMergeWithAReason(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		check PullRequestCheck
		want  string
		code  string
	}{
		"required check":         {PullRequestCheck{Blocked: true}, "required check", ReasonRequiredMissing},
		"behind its base":        {PullRequestCheck{Behind: true}, "behind", ReasonBranchBehind},
		"draft":                  {PullRequestCheck{Draft: true}, "draft", ReasonDraft},
		"workflows on the base":  {PullRequestCheck{Clean: true, HasCI: true}, "does have CI", ReasonHasCI},
		"a commit status is red": {PullRequestCheck{NotGreen: true}, "not green", ReasonStatusNotGreen},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := noCIDefaultEnv()
			e.ci.check = tc.check
			task, _ := e.opened(t)
			e.ci.set("h1", noChecks())
			e.reconcile(t)
			e.clock.Add(domain.NoCIBlockAfter + time.Minute)
			e.reconcile(t)
			tk, _ := e.state(t, task.ID)
			if tk.State != domain.TaskBlocked || tk.BlockReason != domain.WaitCI || len(e.ci.merged()) != 0 {
				t.Fatalf("%s %s merges %v", tk.State, tk.BlockReason, e.ci.merged())
			}
			if !strings.Contains(tk.Reason.Detail, tc.want) {
				t.Errorf("the reason does not say why: %s", tk.Reason.Detail)
			}
			if h, ok := e.auditEntry(KindCIMissing); !ok || h.Details["reasonCode"] != tc.code {
				t.Errorf("audit %+v, want reason code %s", h, tc.code)
			}
		})
	}
}

// Acceptance: "require CI" on → no merge without checks; the task is blocked after NoCIBlockAfter as before.
func TestRequireCIKeepsTheThirtyMinuteBlock(t *testing.T) {
	t.Parallel()
	e := newCIEnv() // MayMergeWithoutCI answers nil: the project requires CI
	e.ci.check = PullRequestCheck{Clean: true}
	task, _ := e.opened(t)
	e.ci.set("h1", noChecks())
	e.reconcile(t)
	e.clock.Add(domain.NoCIMergeAfter + time.Minute)
	e.reconcile(t)
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskVerifying || len(e.ci.merged()) != 0 {
		t.Fatalf("%s merges %v", tk.State, e.ci.merged())
	}
	e.clock.Add(domain.NoCIBlockAfter)
	e.reconcile(t)
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskBlocked || tk.BlockReason != domain.WaitCI {
		t.Fatalf("%s %s", tk.State, tk.BlockReason)
	}
}

// Acceptance: a merge the policy does not allow is not made: it waits for the Owner's approval.
func TestNoCIDoesNotMergeWhatThePolicyDoesNotAllow(t *testing.T) {
	t.Parallel()
	e := noCIDefaultEnv()
	e.gate.approved = false
	task, _ := e.opened(t)
	e.ci.set("h1", noChecks())
	e.reconcile(t)
	e.clock.Add(domain.NoCIMergeAfter)
	e.reconcile(t)
	a := e.artifact(t, task.ID)
	if len(e.ci.merged()) != 0 || a.Merge != domain.MergeWaiting || !strings.Contains(a.MergeError, "not approved") {
		t.Fatalf("%+v merges %v", a, e.ci.merged())
	}
	e.gate.set(true)
	e.clock.Add(time.Minute)
	e.reconcile(t)
	if tk, _ := e.state(t, task.ID); tk.State != domain.TaskCompleted {
		t.Fatalf("after the approval: %s", tk.State)
	}
}

// Acceptance: the review must pass: a head that is not the reviewed and published commit is never merged, CI or not.
func TestNoCIDoesNotMergeAnUnreviewedHead(t *testing.T) {
	t.Parallel()
	e := noCIDefaultEnv()
	task, a := e.opened(t)
	a.HeadSHA = "h2" // pushed after the review: not published
	if err := e.svc.ChangeSets.SaveArtifact(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	e.ci.set("h2", noChecks())
	for range 3 {
		e.reconcile(t)
		e.clock.Add(domain.NoCIMergeAfter)
	}
	if len(e.ci.merged()) != 0 {
		t.Fatalf("merged %v", e.ci.merged())
	}
	if a := e.artifact(t, task.ID); !strings.Contains(a.MergeError, "reviewed") {
		t.Errorf("held for %q", a.MergeError)
	}
}

// A new push starts the window again.
func TestANewPushStartsTheWindowAgain(t *testing.T) {
	t.Parallel()
	a := domain.GitArtifact{State: domain.ArtifactOpen, HeadSHA: "h1"}
	a.RecordNoChecks("h1", t0)
	a.HeadSHA = "h2"
	a.RecordNoChecks("h2", t0.Add(2*time.Minute))
	if got := a.NoChecksFor(t0.Add(3 * time.Minute)); got != time.Minute {
		t.Fatalf("the window of h2 is %s old", got)
	}
}

// KIN-436: a waiver decided on h1 is not carried to h2. The new head waits its own window, and nothing is merged
// on the strength of h1's decision.
func TestAPushAfterTheWaiverStartsOver(t *testing.T) {
	t.Parallel()
	e := noCIDefaultEnv()
	e.gate.approved = false // the waiver is decided, the merge waits for the Owner
	task, _ := e.opened(t)
	e.ci.set("h1", noChecks())
	e.reconcile(t)
	e.clock.Add(domain.NoCIMergeAfter)
	e.reconcile(t)
	a := e.artifact(t, task.ID)
	if a.CIWaivedHead != "h1" || !a.CIWaivedByPolicy {
		t.Fatalf("no waiver on h1: %+v", a)
	}
	a.HeadSHA = "h2" // a fix pushed meanwhile
	if err := e.svc.ChangeSets.SaveArtifact(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	e.ci.set("h2", noChecks())
	e.gate.set(true)
	e.clock.Add(time.Minute)
	e.reconcile(t)
	a = e.artifact(t, task.ID)
	if a.CIWaivedOnHead() || a.CIWaivedHead == "h1" || len(e.ci.merged()) != 0 {
		t.Fatalf("h1's waiver carried to h2: %+v merges %v", a, e.ci.merged())
	}
	if got := a.NoChecksFor(e.clock.Now()); got != 0 {
		t.Fatalf("h2's window did not start over: %s", got)
	}
}

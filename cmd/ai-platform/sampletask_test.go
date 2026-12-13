package main

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	approvals "github.com/tr1gl1de/kindevai/internal/approvals/domain"
	identityhttp "github.com/tr1gl1de/kindevai/internal/identity/adapters/httpapi"
	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	identityapp "github.com/tr1gl1de/kindevai/internal/identity/app"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	trackerhttp "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// withGuide serves the setup guide's API next to the tracker's, wired like serve.
func (e *acceptanceEnv) withGuide(t *testing.T) *identityapp.SetupGuideService {
	t.Helper()
	d := e.cp.inst.DB
	guide := &identityapp.SetupGuideService{Store: identitydb.NewSetupGuideStore(d), Tx: db.Transactor{DB: d},
		Audit: e.trk.Service.Audit, Now: time.Now, Repositories: guideRepository{integrationsdb.New(d)}}
	wireSampleTask(guide, e.trk, workflowdb.New(d), e.cp.wf, e.cp.approvals)
	(&identityhttp.SetupGuideHandler{Service: guide}).Register(e.api)
	return guide
}

func (e *acceptanceEnv) guide(t *testing.T) identityhttp.SetupGuide {
	t.Helper()
	var v identityhttp.SetupGuide
	e.call(t, ownerP, "GET", "/api/setup/guide", nil, 200, &v)
	return v
}

// KIN-282: the guide's first task changes only the README, which the risk policy (L0) and here also the project's
// autonomy would start and merge with nobody asked. It must not: the Owner approves the plan and the merge. It reaches
// a pull request into dev, which finishes the guide, and nothing is written to main/master.
func TestSampleTaskNeverStartsOrMergesWithoutTheOwner(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	e.withGuide(t)
	e.autonomy(t, approvals.Autonomy{Start: true, Merge: true, MergeWithoutCI: true, ReleasePR: true})
	eventually(t, "the repository read from GitHub", func() bool {
		r := e.guide(t).Repository
		return r != nil && r.Ready && r.ProjectID == "p1" && r.FullName == "acme/app"
	})

	var started, again identityhttp.SampleTaskResponse
	e.call(t, ownerP, "POST", "/api/setup/sample-task", identityhttp.SampleTaskRequest{Language: "ru"}, 200, &started)
	e.call(t, ownerP, "POST", "/api/setup/sample-task", identityhttp.SampleTaskRequest{Language: "ru"}, 200, &again)
	if started.TaskID == "" || again.TaskID != started.TaskID {
		t.Fatalf("a second click started another task: %q, %q", started.TaskID, again.TaskID)
	}
	var cards int
	var title, assignee string
	if err := e.cp.inst.DB.QueryRowContext(t.Context(), "SELECT count(*), max(title), max(assignee) FROM tracker_issues").Scan(&cards, &title, &assignee); err != nil ||
		cards != 1 || !strings.Contains(title, "README") || assignee != "agent" {
		t.Fatalf("%d cards, %q for %q, %v", cards, title, assignee, err)
	}
	if n := e.auditCount(t, identityapp.KindSampleTaskStarted); n != 1 {
		t.Fatalf("%d starts audited, want 1", n)
	}

	// The planner gets the card's text and answers with a plan of risk L0, as a README change is. Its scope is the file
	// the played implementer writes.
	if err := e.cp.wf.Schedule(t.Context()); err != nil {
		t.Fatal(err)
	}
	a := lastAssign(t, e.cp, e.runnerID)
	if a.Role != "planner" || !strings.Contains(a.Prompt, "Другие файлы не меняйте") {
		t.Fatalf("planner assignment %+v", a)
	}
	plan := workflow.Plan{Risk: workflow.RiskL0, MaxParallel: 1, Summary: "Describe the project in the README",
		Steps: []workflow.PlanStep{{Key: "readme", Title: "Add the overview", Repository: "acme/app", Scope: []string{"api/**"}}}}
	answer, err := plan.CanonicalJSON()
	if err != nil {
		t.Fatal(err)
	}
	ex, sc := runnerExecutions{e.cp.wf}, runnerScope{apv: e.cp.approvals, wf: e.cp.wf}
	if err := errors.Join(ex.StartAttempt(t.Context(), e.runnerID, a.Step, a.Fence, time.Now(), a.Adapter),
		sc.CheckChanges(t.Context(), e.runnerID, a.Step, a.Fence, protocol.WorkspaceChanges{}),
		ex.RecordAgentReport(t.Context(), e.runnerID, a.Step, a.Fence, protocol.AgentReport{Session: "s", Result: string(answer)}),
		sc.ChangesMissing(t.Context(), e.runnerID, a.Step, a.Fence)); err != nil {
		t.Fatal(err)
	}
	if d := e.cp.detail(t, started.TaskID); d.Task.State != workflow.TaskAwaitingApproval {
		t.Fatalf("the plan did not wait for the Owner: %s", describe(d))
	}
	if e.guide(t).HasPullRequest {
		t.Fatal("a pull request before any work")
	}
	e.approve(t, e.pendingApproval(t, started.TaskID, approvals.ScopeExecute))

	e.implementAndPublish(t, started.TaskID)
	if !e.guide(t).HasPullRequest {
		t.Fatal("the guide does not see the pull request")
	}
	e.greenCI(t, started.TaskID, "delivery-1")
	for range 3 { // more chances than the merge would need
		if err := e.cp.wf.ReconcileCI(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if got := e.asked(t, started.TaskID); !slices.Equal(got, []approvals.Scope{approvals.ScopeIntegrateDev}) {
		t.Fatalf("asked the Owner for %v", got)
	}
	merges, requests, protected := e.gh.snapshot()
	if len(merges) != 0 || len(protected) != 0 || slices.ContainsFunc(requests, func(r string) bool { return strings.HasSuffix(r, "/merge") }) {
		t.Fatalf("merges %v, writes to main/master %v", merges, protected)
	}
}

// KIN-282: no task is created when it could not work: for somebody else than the Owner, without a ready repository,
// for a project on YouTrack.
func TestSampleTaskIsRefusedWhereItCouldNotWork(t *testing.T) {
	t.Parallel()
	e := newStoppedAcceptanceEnv(t, 0) // GitHub is not read: the repository is not confirmed
	guide := e.withGuide(t)
	ctx, body := t.Context(), identityhttp.SampleTaskRequest{Language: "en"}
	e.call(t, auth.Principal{UserID: "x", Login: "mia"}, "POST", "/api/setup/sample-task", body, 403, nil)
	if got := e.call(t, ownerP, "POST", "/api/setup/sample-task", body, 409, nil); !strings.Contains(got, "sample_no_repository") {
		t.Fatalf("unread repository: %s", got)
	}
	set := func(q string) {
		t.Helper()
		if _, err := e.cp.inst.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	set("UPDATE project_repositories SET gh_sync_status = 'ok', gh_branch_missing = 1")
	if got := e.call(t, ownerP, "POST", "/api/setup/sample-task", body, 409, nil); !strings.Contains(got, "sample_no_repository") {
		t.Fatalf("no integration branch: %s", got)
	}
	set("UPDATE project_repositories SET gh_branch_missing = 0")
	e.column(t, "todo") // the project's board is created with its first read
	set("UPDATE tracker_settings SET provider = 'youtrack' WHERE project_id = 'p1'")
	if got := e.call(t, ownerP, "POST", "/api/setup/sample-task", body, 409, nil); !strings.Contains(got, "sample_tracker") {
		t.Fatalf("project on YouTrack: %s", got)
	}
	if v, err := guide.Guide(ctx, ownerP); err != nil || v.SampleTaskID != "" || e.auditCount(t, identityapp.KindSampleTaskStarted) != 0 {
		t.Fatalf("a refused start left %+v, %v", v, err)
	}
	// A finished sample lets another one start: the first attempt may have failed for a reason the Owner has fixed.
	set("UPDATE tracker_settings SET provider = 'local' WHERE project_id = 'p1'")
	var first, second identityhttp.SampleTaskResponse
	e.call(t, ownerP, "POST", "/api/setup/sample-task", body, 200, &first)
	if _, err := e.cp.wf.CancelTaskAs(ctx, ownerP, first.TaskID, "test"); err != nil {
		t.Fatal(err)
	}
	e.call(t, ownerP, "POST", "/api/setup/sample-task", body, 200, &second)
	if second.TaskID == first.TaskID {
		t.Fatal("a cancelled sample blocks the next one")
	}
	// The sample's card can also run again from the board: its new task asks the Owner like the first one did.
	if _, err := e.cp.wf.CancelTaskAs(ctx, ownerP, second.TaskID, "test"); err != nil {
		t.Fatal(err)
	}
	last, err := e.cp.wf.Task(ctx, second.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	var rerun trackerhttp.RunIssueResponse
	e.call(t, ownerP, "POST", "/api/issues/"+last.LocalIssueKey+"/run", nil, 200, &rerun)
	v, err := e.cp.approvals.TaskAutonomy(ctx, ownerP, rerun.TaskID)
	if err != nil || rerun.TaskID == second.TaskID || v.AskMe == nil {
		t.Fatalf("the card's second run %s is not held: %+v %v", rerun.TaskID, v.AskMe, err)
	}
}

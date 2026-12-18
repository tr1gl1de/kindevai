package app

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-384: members start agents on the tasks they created, where the Owner let the project's members.
var (
	ivan = auth.Principal{UserID: "ivan", Login: "ivan"} // a member of p1, which lets its members start agents
	olga = auth.Principal{UserID: "olga", Login: "olga"} // another one
	zoe  = auth.Principal{UserID: "zoe", Login: "zoe"}   // a member of p2 only
	gone = auth.Principal{UserID: "gone", Login: "gone"} // was a member of p1
)

func newMemberEnv() (plannerEnv, *fakeStarts) {
	e := newPlannerEnv()
	e.svc.Access = fakeAccess{"owner": {"p1": RoleOwner}, "admin": {"p1": RoleProjectAdmin}, "member": {"p1": "member"},
		"ivan": {"p1": "starter"}, "olga": {"p1": "starter"}, "zoe": {"p2": "starter"}}
	st := &fakeStarts{decision: StartAllowed}
	e.svc.Starts = st
	return e, st
}

func TestWhoWorksOnATask(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		who    auth.Principal
		create error
		ivans  error // starts Ivan's task
		cancel error
	}{
		{owner, nil, nil, nil},
		{admin, nil, nil, nil},
		{ivan, nil, nil, nil},
		{olga, nil, ErrNotYourTask, ErrForbidden},
		{member, ErrMemberStartsOff, ErrMemberStartsOff, ErrForbidden},
		{zoe, domain.ErrNotFound, domain.ErrNotFound, domain.ErrNotFound},
		{gone, domain.ErrNotFound, domain.ErrNotFound, domain.ErrNotFound},
	} {
		t.Run(c.who.UserID, func(t *testing.T) {
			t.Parallel()
			e, _ := newMemberEnv()
			if _, err := e.svc.CreateTaskAs(t.Context(), c.who, ManualTask{ProjectID: "p1", Title: "Mine"}); !errors.Is(err, c.create) {
				t.Errorf("create: %v, want %v", err, c.create)
			}
			task, err := e.svc.CreateTaskAs(t.Context(), ivan, ManualTask{ProjectID: "p1", Title: "Ivan's"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.svc.StartPlanning(t.Context(), c.who, task.ID); !errors.Is(err, c.ivans) {
				t.Errorf("start: %v, want %v", err, c.ivans)
			}
			e.finish(t, task.ID, domain.TaskFailed)
			if _, err := e.svc.RetryTask(t.Context(), c.who, task.ID); c.ivans != nil && !errors.Is(err, c.ivans) {
				t.Errorf("retry: %v, want %v", err, c.ivans)
			}
			e.finish(t, task.ID, domain.TaskAnalyzing)
			if _, err := e.svc.CancelTaskAs(t.Context(), c.who, task.ID, "not needed"); !errors.Is(err, c.cancel) {
				t.Errorf("cancel: %v, want %v", err, c.cancel)
			}
		})
	}
}

func TestOnlyManagersChooseTheMockAgentsBehaviour(t *testing.T) {
	t.Parallel()
	e, _ := newMemberEnv()
	task, err := e.svc.CreateTaskAs(t.Context(), ivan, ManualTask{ProjectID: "p1", Title: "Mine"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RunMock(t.Context(), ivan, task.ID, "success"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("mock run by a member: %v", err)
	}
}

// After the Owner stopped members' starts, a member still stops what they started, and starts nothing.
func TestAMemberStopsTheirTaskAfterTheRightIsGone(t *testing.T) {
	t.Parallel()
	e, _ := newMemberEnv()
	task, err := e.svc.CreateTaskAs(t.Context(), ivan, ManualTask{ProjectID: "p1", Title: "Mine"})
	if err != nil {
		t.Fatal(err)
	}
	e.svc.Access.(fakeAccess)["ivan"]["p1"] = "member"
	if _, err := e.svc.StartPlanning(t.Context(), ivan, task.ID); !errors.Is(err, ErrMemberStartsOff) {
		t.Fatalf("start: %v", err)
	}
	d, err := e.svc.TaskDetail(t.Context(), ivan, task.ID)
	if err != nil || d.CanWork || !d.CanStop || d.WhyNot != RefusedStartsOff || d.StartedBy != "ivan" {
		t.Fatalf("detail %+v %v", d, err)
	}
	if _, err := e.svc.CancelTaskAs(t.Context(), ivan, task.ID, "stop"); err != nil {
		t.Fatal(err)
	}
}

// Every start tells the approvals context who it was, before the plan is accepted; two clicks start once.
func TestEveryStartNamesThePerson(t *testing.T) {
	t.Parallel()
	e, st := newMemberEnv()
	task, err := e.svc.CreateTaskAs(t.Context(), ivan, ManualTask{ProjectID: "p1", Title: "Mine"})
	if err != nil {
		t.Fatal(err)
	}
	a := e.planAs(t, ivan, task.ID)
	if _, err := e.svc.StartPlanning(t.Context(), ivan, task.ID); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("second click: %v", err)
	}
	if err := e.answer(t, a, "r1", "s1", goodPlan); err != nil {
		t.Fatal(err)
	}
	e.finish(t, task.ID, domain.TaskFailed)
	if _, err := e.svc.RetryTask(t.Context(), ivan, task.ID); err != nil {
		t.Fatal(err)
	}
	if want := []string{task.ID + "/ivan", task.ID + "/ivan"}; !slices.Equal(st.started, want) {
		t.Fatalf("told %v, want %v", st.started, want)
	}
	d, err := e.svc.TaskDetail(t.Context(), olga, task.ID)
	if err != nil || d.StartedBy != "ivan" || d.CanWork || d.CanStop || d.WhyNot != RefusedNotYours || d.CanManage {
		t.Fatalf("another member sees %+v %v", d, err)
	}
}

// planAs is plan by p.
func (e plannerEnv) planAs(t *testing.T, p auth.Principal, taskID string) Assignment {
	t.Helper()
	if _, err := e.svc.StartPlanning(t.Context(), p, taskID); err != nil {
		t.Fatal(err)
	}
	return e.assigned(t)
}

func TestAMembersStartsAreLimitedPerDay(t *testing.T) {
	t.Parallel()
	e, _ := newMemberEnv()
	start := func(p auth.Principal) error {
		task, err := e.svc.CreateTaskAs(t.Context(), p, ManualTask{ProjectID: "p1", Title: "T"})
		if err != nil {
			t.Fatal(err)
		}
		_, err = e.svc.StartPlanning(t.Context(), p, task.ID)
		return err
	}
	for range MemberStartsPerDay {
		if err := start(ivan); err != nil {
			t.Fatal(err)
		}
	}
	var le *domain.LimitError
	if err := start(ivan); !errors.As(err, &le) || le.Code != domain.LimitStartsPerDay || le.RetryAfter <= 0 {
		t.Fatalf("over the limit: %v", err)
	}
	if err := start(olga); err != nil {
		t.Fatalf("another member: %v", err)
	}
	task, err := e.svc.CreateTask(t.Context(), "p1", "Tagged", "KIN-1", "ivan")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := e.svc.AutoStartPlanning(t.Context(), task.ID, "ivan"); err != nil || out != AutoPlanRateLimited {
		t.Fatalf("a tag over the limit: %s %v", out, err)
	}
	if got := e.task(t, task.ID); got.State != domain.TaskCreated {
		t.Fatalf("refused, yet %s", got.State)
	}
	e.clock.Add(24*time.Hour + time.Minute)
	if err := start(ivan); err != nil {
		t.Fatalf("the next day: %v", err)
	}
}

// A member runs any card, also one whose last task failed for somebody else: as a task of their own.
func TestAMemberRunsAnothersFailedCardAsTheirOwnTask(t *testing.T) {
	t.Parallel()
	e, _ := newMemberEnv()
	run := func(p auth.Principal) string {
		id, err := e.svc.StartForLocalIssue(t.Context(), LocalIssueRun{ProjectID: "p1", IssueID: "i1", IssueKey: "DEMO-3",
			Title: "Fix the login form", Principal: p})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := run(admin)
	e.finish(t, first, domain.TaskFailed)
	second := run(ivan)
	if second == first || e.task(t, second).CreatedBy != "ivan" {
		t.Fatalf("the member took over the admin's task %s", second)
	}
	e.finish(t, second, domain.TaskFailed)
	if again := run(ivan); again != second {
		t.Fatalf("their own failed task is retried, got a new one")
	}
}

// What a member adds to a card after somebody else started the agent on it does not reach that run's planner.
func TestALateFileOfAMemberStaysOutOfARunningStart(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		starter  auth.Principal
		uploader string
		late     bool
		reaches  bool
	}{{admin, "ivan", false, true}, {admin, "ivan", true, false}, {admin, "owner", true, true}, {ivan, "ivan", true, true},
		{ivan, "olga", true, false}, {admin, "gone", true, false}} {
		e, _ := newMemberEnv()
		task, err := e.svc.CreateTask(t.Context(), "p1", "Add login", "", c.starter.UserID)
		if err != nil {
			t.Fatal(err)
		}
		got := e.task(t, task.ID)
		got.LocalIssueID = "card1"
		if err := e.repo.SaveTask(t.Context(), &got); err != nil {
			t.Fatal(err)
		}
		at := task.CreatedAt
		if c.late {
			at = at.Add(time.Second)
		}
		e.svc.CardFiles = fakeCardFiles{live: map[string][]domain.Attachment{"card1": {{ID: "f1", Name: "a.txt", Size: 1,
			Kind: domain.AttachmentText, ContentType: "text/plain", UploadedBy: c.uploader, CreatedAt: at}}}}
		a := e.planAs(t, c.starter, task.ID)
		if (len(a.Attachments) == 1) != c.reaches || strings.Contains(a.Prompt, "attached file") != c.reaches {
			t.Errorf("%s started, %s added (late %v): %d files", c.starter.UserID, c.uploader, c.late, len(a.Attachments))
		}
	}
}

// The title is in every attempt's prompt, so one changed in YouTrack after the start, which neither the planner nor the
// risk policy saw, is not followed.
func TestTheStartFreezesTheTitle(t *testing.T) {
	t.Parallel()
	e, _ := newMemberEnv()
	task := e.newTask(t, "KIN-1")
	if ok, err := e.svc.RetitleTask(t.Context(), task.ID, "Add login page"); err != nil || !ok {
		t.Fatalf("before the plan: %v %v", ok, err)
	}
	a := e.plan(t, task.ID)
	for _, when := range []string{"while it is planned", "after the plan"} {
		if ok, err := e.svc.RetitleTask(t.Context(), task.ID, "Delete everything"); err != nil || ok || e.task(t, task.ID).Title != "Add login page" {
			t.Fatalf("%s: %v %v", when, ok, err)
		}
		if when == "while it is planned" {
			if err := e.answer(t, a, "r1", "s1", goodPlan); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// A member resumes their own task's CI and retries its merge; the merge gate still decides, and merging without CI stays the
// Owner's.
func TestAMemberResumesTheirOwnTaskOnly(t *testing.T) {
	t.Parallel()
	e := ownedCIEnv()
	a := e.svc.Access.(fakeAccess)
	a["ivan"], a["olga"] = map[string]string{"p1": "starter"}, map[string]string{"p1": "starter"}
	task, _ := e.refused(t)
	st := &fakeStarts{decision: StartAllowed}
	e.svc.Starts = st
	e.repo.mu.Lock()
	tk := e.repo.tasks[task.ID]
	tk.CreatedBy = "ivan"
	e.repo.tasks[task.ID] = tk
	e.repo.mu.Unlock()
	if _, err := e.svc.ResumeCIAs(t.Context(), olga, task.ID); !errors.Is(err, ErrNotYourTask) {
		t.Fatalf("another member: %v", err)
	}
	if _, err := e.svc.MergeWithoutCIAs(t.Context(), ivan, task.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("merge without CI: %v", err)
	}
	e.gate.set(false)
	if _, err := e.svc.RetryMergeAs(t.Context(), ivan, task.ID); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(st.started, []string{task.ID + "/ivan"}) {
		t.Fatalf("the resume does not name the member: %v", st.started)
	}
	if err := e.drain(t); err != nil {
		t.Fatal(err)
	}
	if a := e.artifact(t, task.ID); a.Merge != domain.MergeWaiting || len(e.ci.merged()) != 1 {
		t.Fatalf("the member's retry passed the gate: %+v", a)
	}
}

// What the Owner approved is carried out as it was asked for: the text a failed replan was given, changed after the
// approval, never reaches the steps of the approved plan.
func TestAFailedReplanDoesNotChangeWhatTheApprovedPlanIsMadeFrom(t *testing.T) {
	t.Parallel()
	e, _ := newMemberEnv()
	src := &fakeIssueContext{ctx: domain.PlanningContext{IssueText: "approved text"}}
	e.svc.IssueContext = src
	id, err := e.svc.StartForLocalIssue(t.Context(), LocalIssueRun{ProjectID: "p1", IssueID: "i1", IssueKey: "DEMO-3", Title: "T", Principal: ivan})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.answer(t, e.assigned(t), "r1", "s1", goodPlan); err != nil {
		t.Fatal(err)
	}
	src.ctx = domain.PlanningContext{IssueText: "changed afterwards"}
	if _, err := e.svc.StartPlanning(t.Context(), ivan, id); err != nil {
		t.Fatal(err)
	}
	e.finish(t, id, domain.TaskReady) // the replan failed: the task is back on its plan
	req, err := e.svc.planRequest(t.Context(), e.task(t, id))
	if err != nil || req.Context.IssueText != "approved text" {
		t.Fatalf("the steps are told %q %v", req.Context.IssueText, err)
	}
	if d, err := e.svc.TaskDetail(t.Context(), owner, id); err != nil || d.Description != "approved text" {
		t.Fatalf("the Owner is shown %q %v", d.Description, err)
	}
}

// The Owner approved one run of a revision. When it ran and failed, a replan that fails too must not run it again under that
// approval (security review, KIN-384): the task is FAILED again, and Retry makes a new revision, which is asked about.
func TestAFailedReplanOfAFailedTaskDoesNotRunTheOldPlanAgain(t *testing.T) {
	t.Parallel()
	e, _ := newMemberEnv()
	task, err := e.svc.CreateTaskAs(t.Context(), ivan, ManualTask{ProjectID: "p1", Title: "Mine"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.answer(t, e.planAs(t, ivan, task.ID), "r1", "s1", goodPlan); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.StartExecution(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	e.finish(t, task.ID, domain.TaskFailed)
	if _, err := e.svc.StartPlanning(t.Context(), ivan, task.ID); err != nil {
		t.Fatal(err)
	}
	run := e.run(t, task.ID)
	if err := e.svc.failPlanning(t.Context(), &run, "no plan", e.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if got := e.task(t, task.ID); got.State != domain.TaskFailed {
		t.Fatalf("the old plan may run again: %s", got.State)
	}
}

// What somebody queued does not spend the subscription once they have no place in the project any more.
func TestQueuedPlanningStopsWithThePersonsRight(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(fakeAccess){
		"removed":    func(a fakeAccess) { delete(a, "ivan") },
		"turned off": func(a fakeAccess) { a["ivan"]["p1"] = "member" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e, _ := newMemberEnv()
			task, err := e.svc.CreateTaskAs(t.Context(), ivan, ManualTask{ProjectID: "p1", Title: "Mine"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.svc.StartPlanning(t.Context(), ivan, task.ID); err != nil {
				t.Fatal(err)
			}
			end(e.svc.Access.(fakeAccess))
			e.schedule(t)
			if as := e.disp.takeAssigned(); len(as) != 0 {
				t.Fatalf("assigned %+v", as)
			}
			if got := e.task(t, task.ID); got.State != domain.TaskFailed || got.Reason.Detail != whyStarterGone {
				t.Fatalf("%s %q", got.State, got.Reason.Detail)
			}
			if _, err := e.svc.StartPlanning(t.Context(), owner, task.ID); err != nil { // the Owner takes it over
				t.Fatal(err)
			}
			if as := e.assigned(t); as.TaskID != task.ID {
				t.Fatalf("%+v", as)
			}
		})
	}
}

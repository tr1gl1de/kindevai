package workflow

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type fakeTaskBlockers struct {
	list []workflowapp.TaskBlocker
	err  error
}

func (f fakeTaskBlockers) Blockers(context.Context, []string) ([]workflowapp.TaskBlocker, error) {
	return f.list, f.err
}

func TestWorkBlockers(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	got, err := Blockers{Tasks: fakeTaskBlockers{list: []workflowapp.TaskBlocker{
		{ID: "cli_limit/t1", Kind: workflowapp.BlockerCLILimit, Agent: "codex", Since: at, RetryAt: &at, NeedsOwner: true, Planned: true,
			StepKey: "api", Task: domain.Task{ID: "t1", ProjectID: "p1", Title: "One", CreatedBy: "u9", State: domain.TaskBlocked, LocalIssueID: "c1",
				LocalIssueKey: "DEMO-1"}},
		{ID: "failed/t2", Kind: workflowapp.BlockerFailed, Task: domain.Task{ID: "t2", ProjectID: "p2", YouTrackIssue: "LEG-7"}},
	}}}.WorkBlockers(t.Context(), []string{"p1", "p2"})
	if err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if b := got[0]; b.Kind != "cli_limit" || b.CardID != "c1" || b.IssueKey != "DEMO-1" || b.IssueProvider != "local" ||
		b.TaskState != "BLOCKED" || !b.NeedsOwner || !b.Planned || b.RetryAt == nil || b.Agent != "codex" || b.StepKey != "api" || b.TaskCreatedBy != "u9" {
		t.Errorf("local: %+v", b)
	}
	if b := got[1]; b.IssueProvider != "youtrack" || b.IssueKey != "LEG-7" || b.CardID != "" || b.TaskTitle != "" {
		t.Errorf("youtrack: %+v", b)
	}
	sdk, err := Blockers{Tasks: fakeTaskBlockers{list: []workflowapp.TaskBlocker{{ID: "sdk/t3", Kind: workflowapp.BlockerSDKInstallFailed,
		RunnerID: "r1", NeedsOwner: true, SDK: &workflowapp.BlockerSDK{Name: "node", Version: "22.11.0", Code: "download"},
		Task: domain.Task{ID: "t3", ProjectID: "p1"}}}}}.WorkBlockers(t.Context(), []string{"p1"})
	if err != nil || len(sdk) != 1 || sdk[0].Kind != "sdk_install_failed" || sdk[0].RunnerID != "r1" || sdk[0].SDK == nil ||
		sdk[0].SDK.Name != "node" || sdk[0].SDK.Version != "22.11.0" || sdk[0].SDK.Code != "download" || got[0].SDK != nil {
		t.Errorf("sdk: %+v %v", sdk, err)
	}
	if _, err := (Blockers{Tasks: fakeTaskBlockers{err: errors.New("x")}}).WorkBlockers(t.Context(), nil); err == nil {
		t.Error("the error is lost")
	}
}

// The tracker knows who lifts every kind the workflow reports.
func TestEveryWorkflowBlockerKindHasARule(t *testing.T) {
	t.Parallel()
	for _, k := range workflowapp.AllBlockerKinds {
		if !trackerapp.KnownBlockerKind(trackerapp.BlockerKind(k)) {
			t.Errorf("%s has no rule", k)
		}
	}
}

type fakeRights struct {
	got   auth.Principal
	tasks []domain.Task
}

func (f *fakeRights) MayAnswer(_ context.Context, p auth.Principal, tasks []domain.Task) (map[string]bool, error) {
	f.got, f.tasks = p, tasks
	return map[string]bool{"t1": true}, nil
}

// KIN-591: the workflow's own rule is asked about the caller, with what it reads of each task.
func TestAnswerable(t *testing.T) {
	t.Parallel()
	r := &fakeRights{}
	got, err := Blockers{Rights: r}.Answerable(t.Context(), projects.Actor{UserID: "u1", Login: "ivan"},
		[]trackerapp.WorkBlocker{{TaskID: "t1", ProjectID: "p1", TaskCreatedBy: "u1"}})
	if err != nil || !got["t1"] {
		t.Fatalf("%v %v", got, err)
	}
	if r.got.UserID != "u1" || r.got.Login != "ivan" || r.got.Owner || len(r.tasks) != 1 || r.tasks[0].ID != "t1" ||
		r.tasks[0].ProjectID != "p1" || r.tasks[0].CreatedBy != "u1" {
		t.Errorf("asked %+v about %+v", r.got, r.tasks)
	}
}

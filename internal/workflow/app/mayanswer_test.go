package app

import (
	"context"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// countingAccess counts the reads of projects and standings.
type countingAccess struct {
	Access
	visible, starter *int
}

func (c countingAccess) Visible(ctx context.Context, p auth.Principal) (map[string]string, error) {
	*c.visible++
	return c.Access.Visible(ctx, p)
}

func (c countingAccess) Starter(ctx context.Context, projectID, userID string) (Starter, error) {
	*c.starter++
	return c.Access.Starter(ctx, projectID, userID)
}

// KIN-591: the people told that a question waits for them are exactly those AnswerDecision lets answer it.
func TestMayAnswerIsTheRuleOfAnswerDecision(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name        string
		who, author auth.Principal
		may         bool
	}{
		{"the Owner", owner, ivan, true},
		{"the project's admin", admin, ivan, true},
		{"the author", ivan, ivan, true},
		{"another member", olga, ivan, false},
		{"the author whose project lets no member start", member, member, false},
		{"a member of another project", zoe, ivan, false},
		{"the author removed from the project", gone, gone, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e, _, _, task := decisionEnv(t)
			ctx := t.Context()
			members, _ := newMemberEnv()
			e.svc.Access = members.svc.Access
			task = mustTask(t, e.svc, task.ID)
			task.CreatedBy = c.author.UserID
			if err := e.svc.Repo.SaveTask(ctx, &task); err != nil {
				t.Fatal(err)
			}
			ask(t, e, task.ID, askChoice)
			asked, err := e.svc.TaskDecisions(ctx, decider, task.ID)
			if err != nil || len(asked.Decisions) != 1 || asked.Decisions[0].State != domain.DecisionOpen {
				t.Fatalf("%+v %v", asked, err)
			}
			got, err := e.svc.MayAnswer(ctx, c.who, []domain.Task{mustTask(t, e.svc, task.ID)})
			if err != nil {
				t.Fatal(err)
			}
			_, answered, err := e.svc.AnswerDecisionAs(ctx, c.who, task.ID, asked.Decisions[0].ID, asked.Decisions[0].Request.Options[0].ID)
			if got[task.ID] != c.may || answered != c.may || (err == nil) != c.may {
				t.Errorf("may answer %t, answered %t (%v), want %t", got[task.ID], answered, err, c.may)
			}
		})
	}
}

// Finding who may answer reads the projects and the standing once, whatever the number of tasks.
func TestMayAnswerReadsOncePerProject(t *testing.T) {
	t.Parallel()
	e, _ := newMemberEnv()
	var tasks []domain.Task
	for _, creator := range []auth.Principal{ivan, ivan, olga, owner} {
		task, err := e.svc.CreateTaskAs(t.Context(), creator, ManualTask{ProjectID: "p1", Title: "T"})
		if err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, task)
	}
	var visible, starter int
	e.svc.Access = countingAccess{e.svc.Access, &visible, &starter}
	got, err := e.svc.MayAnswer(t.Context(), ivan, tasks)
	if err != nil || len(got) != 2 || !got[tasks[0].ID] || !got[tasks[1].ID] {
		t.Fatalf("%v %v", got, err)
	}
	if visible != 1 || starter != 1 {
		t.Errorf("read %d project lists and %d standings for %d tasks", visible, starter, len(tasks))
	}
}

func mustTask(t *testing.T, s *Service, id string) domain.Task {
	t.Helper()
	task, err := s.Task(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

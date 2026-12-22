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

// KIN-591: the people told that a question waits for them are exactly those AnswerDecision lets answer, and finding
// them reads the projects and the standing once, whatever the number of tasks.
func TestMayAnswerIsTheRuleOfAnswerDecision(t *testing.T) {
	t.Parallel()
	for _, who := range []auth.Principal{owner, admin, ivan, olga, member, zoe, gone} {
		t.Run(who.UserID, func(t *testing.T) {
			t.Parallel()
			e, _ := newMemberEnv()
			var tasks []domain.Task
			var ids []string
			for _, creator := range []auth.Principal{ivan, ivan, olga, owner} {
				task, err := e.svc.CreateTaskAs(t.Context(), creator, ManualTask{ProjectID: "p1", Title: "T"})
				if err != nil {
					t.Fatal(err)
				}
				tasks, ids = append(tasks, task), append(ids, task.ID)
			}
			var visible, starter int
			e.svc.Access = countingAccess{e.svc.Access, &visible, &starter}
			got, err := e.svc.MayAnswer(t.Context(), who, tasks)
			if err != nil {
				t.Fatal(err)
			}
			if visible > 1 || starter > 1 {
				t.Errorf("read %d project lists and %d standings for %d tasks", visible, starter, len(tasks))
			}
			for _, id := range ids {
				if want := e.svc.mayWork(t.Context(), who, mustTask(t, e, id)) == nil; got[id] != want {
					t.Errorf("%s: %t, want %t", id, got[id], want)
				}
			}
		})
	}
}

func mustTask(t *testing.T, e plannerEnv, id string) domain.Task {
	t.Helper()
	task, err := e.svc.Task(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

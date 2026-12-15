package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type catalog map[string][]domain.RepositoryInfo

func (c catalog) RepositoryInfo(_ context.Context, projectID string) ([]domain.RepositoryInfo, error) {
	if rs, ok := c[projectID]; ok {
		return rs, nil
	}
	return nil, domain.ErrNotFound
}

// AC: planning starts in the repository chosen for the task, else in the project's main one; a repeat that continues the
// CLI session stays where the session lives.
func TestPlannerStartsInTheChosenOrMainRepository(t *testing.T) {
	t.Parallel()
	e := newPlannerEnv()
	c := catalog{"p1": {{Name: "acme/api", Role: "backend", Description: "Orders"}, {Name: "acme/web", Role: "frontend", Main: true}}}
	e.svc.Catalog = c
	ctx := t.Context()

	main, err := e.svc.CreateTaskAs(ctx, admin, ManualTask{ProjectID: "p1", Title: "Show the order date"})
	if err != nil {
		t.Fatal(err)
	}
	a := e.plan(t, main.ID)
	if a.Repository != "acme/web" || !strings.Contains(a.Prompt, "a checkout of acme/web") || !strings.Contains(a.Prompt, "acme/api [backend]: Orders") {
		t.Fatalf("main repository: %s\n%s", a.Repository, a.Prompt)
	}
	if err := e.answer(t, a, "r1", "sess-1", "no plan"); err != nil {
		t.Fatal(err)
	}
	c["p1"] = []domain.RepositoryInfo{{Name: "acme/api", Main: true}, {Name: "acme/web"}} // the Owner chooses another meanwhile
	if again := e.assigned(t); again.Resume != "sess-1" || again.Repository != "acme/web" {
		t.Fatalf("the repeat left the session's checkout: %+v", again)
	}

	chosen, err := e.svc.CreateTaskAs(ctx, admin, ManualTask{ProjectID: "p1", Title: "Fix the footer", Repository: "ACME/web"})
	if err != nil || chosen.Repository != "acme/web" {
		t.Fatalf("chosen: %+v %v", chosen, err)
	}
	if _, err := e.svc.StartPlanning(ctx, admin, chosen.ID); err != nil {
		t.Fatal(err)
	}
	e.pool.set("p1", cliRunner("r1", "claude"), cliRunner("r2", "claude"))
	if a := e.assigned(t); a.TaskID != chosen.ID || a.Repository != "acme/web" {
		t.Fatalf("chosen repository: %+v", a)
	}

	var ve *domain.ValidationError
	if _, err := e.svc.CreateTaskAs(ctx, admin, ManualTask{ProjectID: "p1", Title: "Elsewhere", Repository: "other/repo"}); !errors.As(err, &ve) || ve.Field != "repository" {
		t.Fatalf("a repository of another project: %v", err)
	}
}

func TestProjectRepositoriesAreForThoseWhoSeeTheProject(t *testing.T) {
	t.Parallel()
	e := newPlannerEnv()
	if rs, err := e.svc.ProjectRepositories(t.Context(), member, "p1"); err != nil || len(rs) != 2 || rs[0].Name != "acme/api" {
		t.Fatalf("member, no catalog: %+v %v", rs, err)
	}
	if _, err := e.svc.ProjectRepositories(t.Context(), other, "p1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("outsider: %v", err)
	}
}

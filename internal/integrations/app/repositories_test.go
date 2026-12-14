package app_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

func TestAddRepositoriesRegistersAllOrNamesTheOneInTheWay(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	if _, err := e.svc.AddRepositories(ctx, bob, "p1", []app.RepositoryInput{{Owner: "acme", Name: "api"}}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-owner: %v", err)
	}
	rs, err := e.svc.AddRepositories(ctx, owner, "p1", []app.RepositoryInput{{Owner: "acme", Name: "api", Role: "backend"}, {Owner: "acme", Name: "web", IntegrationBranch: "develop"}})
	if err != nil || len(rs) != 2 || rs[0].Role != "backend" || rs[0].IntegrationBranch != "dev" || rs[1].IntegrationBranch != "develop" {
		t.Fatalf("batch: %+v %v", rs, err)
	}
	if k := e.audit.kinds(); len(k) != 2 || k[0] != app.KindRepositoryAdded {
		t.Fatalf("audit %v", k)
	}
	var be *domain.BatchError
	var ve *domain.ValidationError
	if _, err := e.svc.AddRepositories(ctx, owner, "p2", []app.RepositoryInput{{Owner: "ACME", Name: "Web"}}); !errors.As(err, &be) || be.Repository != "ACME/Web" || !errors.Is(err, domain.ErrRepositoryExists) {
		t.Fatalf("taken: %v", err)
	}
	if _, err := e.svc.AddRepositories(ctx, owner, "p2", []app.RepositoryInput{{Owner: "acme", Name: "ok"}, {Owner: "acme", Name: "x", IntegrationBranch: "main"}}); !errors.As(err, &be) || be.Repository != "acme/x" || !errors.As(err, &ve) || ve.Code != "branch_protected" {
		t.Fatalf("invalid: %v", err)
	}
	if rs, _ := e.svc.RepositoriesOf(ctx, "p2"); len(rs) != 0 {
		t.Fatalf("part of a refused batch was stored: %+v", rs)
	}
	many := make([]app.RepositoryInput, domain.MaxRepositoryBatch+1)
	for i := range many {
		many[i] = app.RepositoryInput{Owner: "acme", Name: fmt.Sprint("r", i)}
	}
	for _, bad := range [][]app.RepositoryInput{nil, many} {
		if _, err := e.svc.AddRepositories(ctx, owner, "p2", bad); !errors.As(err, &ve) || ve.Field != "repositories" {
			t.Fatalf("%d repositories: %v", len(bad), err)
		}
	}
}

func TestRepositoryRoleDescriptionAndMain(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := t.Context()
	rs, err := e.svc.AddRepositories(ctx, owner, "p1", []app.RepositoryInput{{Owner: "acme", Name: "api"}, {Owner: "acme", Name: "web"}})
	if err != nil {
		t.Fatal(err)
	}
	role, text, yes, no := "frontend", "The shop's pages", true, false
	set := func(id string, c app.RepositoryChange) domain.Repository {
		t.Helper()
		c.IntegrationBranch = "dev"
		r, err := e.svc.UpdateRepository(ctx, owner, "p1", id, c)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	mains := func() (names []string) {
		all, _ := e.svc.RepositoriesOf(ctx, "p1")
		for _, r := range all {
			if r.Main {
				names = append(names, r.Name)
			}
		}
		return names
	}
	set(rs[0].ID, app.RepositoryChange{Main: &yes})
	if r := set(rs[1].ID, app.RepositoryChange{Role: &role, Description: &text, Main: &yes}); r.Role != "frontend" || r.Description() != text || !r.Main {
		t.Fatalf("changed: %+v", r)
	}
	if m := mains(); len(m) != 1 || m[0] != "web" {
		t.Fatalf("main repositories: %v", m)
	}
	if d := e.audit.entries[len(e.audit.entries)-1].Details; d["role"] != "frontend" || d["main"] != "true" || d["description"] != text {
		t.Fatalf("audit: %v", d)
	}
	// What a request leaves out stays.
	if r := set(rs[1].ID, app.RepositoryChange{}); r.Role != "frontend" || r.Description() != text || !r.Main {
		t.Fatalf("lost: %+v", r)
	}
	set(rs[1].ID, app.RepositoryChange{Main: &no})
	if d := e.audit.entries[len(e.audit.entries)-1].Details; d["main"] != "false" {
		t.Fatalf("audit of giving the place up: %v", d)
	}
	if m := mains(); len(m) != 0 {
		t.Fatalf("main repositories: %v", m)
	}
	bad := "boss"
	var ve *domain.ValidationError
	if _, err := e.svc.UpdateRepository(ctx, owner, "p1", rs[0].ID, app.RepositoryChange{IntegrationBranch: "dev", Role: &bad}); !errors.As(err, &ve) || ve.Field != "role" {
		t.Fatalf("role: %v", err)
	}
}

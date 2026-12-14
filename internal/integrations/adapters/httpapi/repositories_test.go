package httpapi

import (
	"net/http"
	"testing"
)

func TestRepositoryBatchAndRolesAPI(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const path = "/api/projects/p1/repositories"
	batch := func(rs ...RepositoryRequest) RepositoryBatchRequest { return RepositoryBatchRequest{Repositories: rs} }
	if w := e.do(t, "bob", "POST", path+"/batch", batch(RepositoryRequest{Owner: "acme", Name: "api"})); w.Code != http.StatusForbidden {
		t.Fatalf("non-owner: %d", w.Code)
	}
	w := e.do(t, "owner", "POST", path+"/batch", batch(RepositoryRequest{Owner: "acme", Name: "api", Role: "backend"}, RepositoryRequest{Owner: "acme", Name: "web"}))
	rs := decode[RepositoryBatch](t, w).Repositories
	if w.Code != http.StatusCreated || len(rs) != 2 || rs[0].Role != "backend" || rs[1].IntegrationBranch != "dev" {
		t.Fatalf("batch: %d %s", w.Code, w.Body)
	}
	w = e.do(t, "owner", "POST", path+"/batch", batch(RepositoryRequest{Owner: "acme", Name: "new"}, RepositoryRequest{Owner: "acme", Name: "web"}))
	if b := decode[repositoryError](t, w); w.Code != http.StatusConflict || b.Error != "repository_exists" || b.Repository != "acme/web" {
		t.Fatalf("taken: %d %s", w.Code, w.Body)
	}
	w = e.do(t, "owner", "POST", path+"/batch", batch(RepositoryRequest{Owner: "acme", Name: "twice"}, RepositoryRequest{Owner: "acme", Name: "Twice"}))
	if b := decode[repositoryError](t, w); w.Code != http.StatusConflict || b.Repository != "acme/Twice" {
		t.Fatalf("named twice: %d %s", w.Code, w.Body)
	}
	w = e.do(t, "owner", "POST", path+"/batch", batch(RepositoryRequest{Owner: "acme", Name: "bad", IntegrationBranch: "main"}))
	if b := decode[repositoryError](t, w); w.Code != http.StatusUnprocessableEntity || b.Message != "branch_protected" || b.Repository != "acme/bad" {
		t.Fatalf("invalid: %d %s", w.Code, w.Body)
	}
	if w := e.do(t, "owner", "POST", path+"/batch", batch()); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty: %d", w.Code)
	}
	yes, text := true, "Orders and payments"
	for _, r := range rs { // the main repository moves in real SQLite, where a second one would break the index
		w = e.do(t, "owner", "PUT", path+"/"+r.ID, BranchRequest{IntegrationBranch: "dev", Main: &yes, Description: &text})
		if got := decode[Repository](t, w); w.Code != http.StatusOK || !got.Main || got.Description != text || got.DescriptionFromGH {
			t.Fatalf("change: %d %s", w.Code, w.Body)
		}
	}
	all := decode[ProjectIntegrations](t, e.do(t, "owner", "GET", "/api/projects/p1/integrations", nil)).Repositories
	if _, err := e.db.ExecContext(t.Context(), "UPDATE project_repositories SET is_main = 1 WHERE project_id = 'p1'"); err == nil {
		t.Fatal("the schema allows two main repositories")
	}
	if len(all) != 2 || all[0].Main || !all[1].Main || all[0].Role != "backend" {
		t.Fatalf("stored: %+v", all)
	}
}

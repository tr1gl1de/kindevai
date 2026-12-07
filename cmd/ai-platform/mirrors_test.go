package main

import (
	"slices"
	"testing"

	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
)

// KIN-168 wiring: the keep set of a prune is the repositories of the runner's projects (names only), never another
// project's.
func TestMirrorKeepNamesTheRunnersProjectRepositories(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	d := dbtest.Open(t)
	for _, q := range []string{
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x'), ('p2', 'beta', 'Beta', 'x'), ('p3', 'gamma', 'Gamma', 'x')",
		`INSERT INTO project_repositories(id, project_id, owner, name, integration_branch, created_at, updated_at) VALUES
			('g1', 'p1', 'acme', 'api', 'dev', '2026-12-07T00:00:00Z', '2026-12-07T00:00:00Z'), ('g2', 'p2', 'acme', 'web', 'dev', '2026-12-07T00:00:00Z', '2026-12-07T00:00:00Z'),
			('g3', 'p3', 'other', 'secret', 'dev', '2026-12-07T00:00:00Z', '2026-12-07T00:00:00Z')`,
	} {
		if _, err := d.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	k := mirrorKeep{repos: integrationsdb.New(d), work: workflowdb.New(d)}
	got, err := k.Repositories(ctx, runners.Runner{ID: "r1", ProjectIDs: []string{"p1", "p2"}})
	if err != nil || !slices.Equal(got, []string{"acme/api", "acme/web"}) {
		t.Fatalf("keep = %v, %v", got, err)
	}
}

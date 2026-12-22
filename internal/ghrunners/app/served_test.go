package app

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
)

// KIN-613: the repositories another GitHub App has to reach: each once, without those that are gone or lost their runner.
func TestServedRepositories(t *testing.T) {
	t.Parallel()
	m := newMemRepo()
	for id, r := range map[string]domain.Runner{
		"a": {Repo: domain.Repository{ID: 1, FullName: "acme/api"}},
		"b": {Repo: domain.Repository{ID: 1, FullName: "acme/api"}},
		"c": {Repo: domain.Repository{ID: 2, FullName: "acme/gone", Gone: true}},
		"d": {Repo: domain.Repository{ID: 3, FullName: "acme/web"}, Desired: domain.DesiredRemoved},
	} {
		r.ID = id
		m.runners[id] = r
	}
	got, err := (&Service{Repo: m}).ServedRepositories(t.Context())
	if err != nil || len(got) != 1 || got[0].FullName != "acme/api" {
		t.Fatalf("%+v %v", got, err)
	}
}

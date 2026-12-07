package domain_test

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// KIN-168: the per-mirror breakdown is validated (names only, bounded) and ordered by size.
func TestMirrorsAreValidatedAndOrderedBySize(t *testing.T) {
	t.Parallel()
	c, _ := domain.NewSpaceConsumers([]domain.SpaceConsumer{{Category: domain.ConsumerRepos, Bytes: 10}}, t0)
	got, err := c.WithMirrors([]domain.Mirror{{Repository: "acme/web", Bytes: 1}, {Repository: "acme/api", Bytes: 9, Partial: true},
		{Repository: "acme/lib", Bytes: 1}})
	if err != nil {
		t.Fatal(err)
	}
	if got.Mirrors[0].Repository != "acme/api" || got.Mirrors[1].Repository != "acme/lib" || got.Mirrors[2].Repository != "acme/web" {
		t.Fatalf("order %+v", got.Mirrors)
	}
	if none, _ := c.WithMirrors(nil); none.Mirrors == nil {
		t.Fatal("no mirrors must be an empty list")
	}
	many := make([]domain.Mirror, domain.MaxMirrors+1)
	for i := range many {
		many[i] = domain.Mirror{Repository: "o/r" + strconv.Itoa(i)}
	}
	for name, in := range map[string][]domain.Mirror{
		"path":      {{Repository: "/home/x/repos/acme/api.git"}},
		"traversal": {{Repository: "../etc"}},
		"negative":  {{Repository: "a/b", Bytes: -1}},
		"duplicate": {{Repository: "a/b"}, {Repository: "A/B"}},
		"too many":  many,
	} {
		var ve *domain.ValidationError
		if _, err := c.WithMirrors(in); !errors.As(err, &ve) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestMirrorPruneLifecycle(t *testing.T) {
	t.Parallel()
	p := domain.NewMirrorPrune("p1", "r1", "u1", t0)
	if p.StatusAt(t0.Add(time.Minute)) != domain.PrunePending {
		t.Fatalf("status %s", p.StatusAt(t0))
	}
	if p.StatusAt(t0.Add(domain.PruneTimeout)) != domain.PruneTimedOut {
		t.Fatal("a prune without result must time out")
	}
	done := t0.Add(2 * time.Minute)
	if err := p.Complete("", []domain.Mirror{{Repository: "acme/old", Bytes: 300}}, 1, 300, done); err != nil {
		t.Fatal(err)
	}
	if p.StatusAt(done.Add(time.Hour)) != domain.PruneDone || p.FreedBytes != 300 || p.Skipped != 1 || *p.CompletedAt != done {
		t.Fatalf("%+v", p)
	}
	if err := p.Complete("", nil, 0, 0, done); !errors.Is(err, domain.ErrPruneCompleted) {
		t.Fatalf("second result: %v", err)
	}
	f := domain.NewMirrorPrune("p2", "r1", "u1", t0)
	if err := f.Complete("busy", nil, 0, 0, done); err != nil || f.StatusAt(done) != domain.PruneFailed {
		t.Fatalf("%v %s", err, f.StatusAt(done))
	}
	for name, c := range map[string]func(p *domain.MirrorPrune) error{
		"unknown code": func(p *domain.MirrorPrune) error { return p.Complete("rm -rf", nil, 0, 0, done) },
		"bad name": func(p *domain.MirrorPrune) error {
			return p.Complete("", []domain.Mirror{{Repository: "/x"}}, 0, 0, done)
		},
		"negative": func(p *domain.MirrorPrune) error { return p.Complete("", nil, -1, 0, done) },
	} {
		p := domain.NewMirrorPrune("p", "r1", "u1", t0)
		var ve *domain.ValidationError
		if err := c(&p); !errors.As(err, &ve) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

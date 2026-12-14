package sqlite_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

var _ app.MirrorsRepo = (*sqlite.Repository)(nil)

// KIN-168: the per-mirror breakdown is stored and replaced with the measurement.
func TestMirrorsStoredWithTheMeasurement(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	c, _ := domain.NewSpaceConsumers([]domain.SpaceConsumer{{Category: domain.ConsumerRepos, Bytes: 10}}, t0)
	first, _ := c.WithMirrors([]domain.Mirror{{Repository: "acme/old", Bytes: 9}, {Repository: "acme/api", Bytes: 1, Partial: true}})
	if err := r.ReplaceSpaceConsumers(ctx, "r1", first); err != nil {
		t.Fatal(err)
	}
	got, err := r.SpaceConsumers(ctx, "r1")
	if err != nil || !slices.Equal(got.Mirrors, first.Mirrors) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if err := r.RemoveMirrors(ctx, "r1", []string{"acme/old"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.SpaceConsumers(ctx, "r1"); !slices.Equal(got.Mirrors, []domain.Mirror{{Repository: "acme/api", Bytes: 1, Partial: true}}) {
		t.Fatalf("after removal %+v", got.Mirrors)
	}
	second, _ := c.WithMirrors(nil)
	if err := r.ReplaceSpaceConsumers(ctx, "r1", second); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.SpaceConsumers(ctx, "r1"); len(got.Mirrors) != 0 {
		t.Fatalf("a new measurement replaces the mirrors: %+v", got.Mirrors)
	}
}

func TestMirrorPrunesRoundTrip(t *testing.T) {
	t.Parallel()
	r := sqlite.New(testDB(t))
	ctx := t.Context()
	runnerWith(t, r, "r1", true)
	if p, err := r.LatestMirrorPrune(ctx, "r1"); err != nil || p != nil {
		t.Fatalf("none: %v %v", p, err)
	}
	p1 := domain.NewMirrorPrune("p1", "r1", "owner1", t0)
	p2 := domain.NewMirrorPrune("p2", "r1", "owner1", t0.Add(time.Hour))
	for _, p := range []domain.MirrorPrune{p1, p2} {
		if err := r.CreateMirrorPrune(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := p2.Complete("", []domain.Mirror{{Repository: "acme/old", Bytes: 300}}, 2, 300, t0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := r.SaveMirrorPrune(ctx, p2); err != nil {
		t.Fatal(err)
	}
	got, err := r.MirrorPrune(ctx, "p2")
	if err != nil || got.Status != domain.PruneDone || got.Skipped != 2 || got.FreedBytes != 300 ||
		!slices.Equal(got.Removed, p2.Removed) || !got.CompletedAt.Equal(*p2.CompletedAt) || !got.RequestedAt.Equal(p2.RequestedAt) {
		t.Fatalf("got %+v, %v", got, err)
	}
	latest, err := r.LatestMirrorPrune(ctx, "r1")
	if err != nil || latest.ID != "p2" {
		t.Fatalf("latest %+v %v", latest, err)
	}
	if _, err := r.MirrorPrune(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
}

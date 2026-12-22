package app

import (
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// KIN-624: the agent reads 0 as its default, so the server never takes a wait it would not carry out.
func TestDrainTimeoutBelowTheMinimumIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	for _, sec := range []int64{0, domain.MinDrainTimeoutSec - 1} {
		var bad *domain.ValidationError
		_, err := f.svc.Update(t.Context(), owner, r.ID, UpdateInput{DrainTimeoutSec: &sec})
		if !errors.As(err, &bad) || bad.Field != "drainTimeoutSec" {
			t.Errorf("update %d: err = %v", sec, err)
		}
		bad = nil
		_, err = f.svc.Deploy(t.Context(), owner, DeployInput{NodeIDs: []string{"nodea"}, Count: 1, RepositoryID: 1,
			Spec: SpecInput{CPUMillis: 1000, MemoryBytes: 1 << 30, DrainTimeoutSec: &sec}})
		if !errors.As(err, &bad) || bad.Field != "drainTimeoutSec" {
			t.Errorf("deploy %d: err = %v", sec, err)
		}
	}
	least := int64(domain.MinDrainTimeoutSec)
	if _, err := f.svc.Update(t.Context(), owner, r.ID, UpdateInput{DrainTimeoutSec: &least}); err != nil {
		t.Fatal(err)
	}
}

func TestDeployWithoutADrainTimeoutStoresTheDefault(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	if r.Spec.DrainTimeoutSec != protocol.DefaultDrainTimeoutSec {
		t.Fatalf("stored %d", r.Spec.DrainTimeoutSec)
	}
}

// A runner stored with 0 (before KIN-624) stays editable, and its 0 goes to the agent as before.
func TestAStoredZeroDrainTimeoutIsKept(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	r := f.deploy(t, 1, 1, "nodea")[0]
	r.Spec.DrainTimeoutSec = 0
	if err := f.repo.SaveRunner(t.Context(), r); err != nil {
		t.Fatal(err)
	}
	prio := 70
	got, err := f.svc.Update(t.Context(), owner, r.ID, UpdateInput{Priority: &prio})
	if err != nil {
		t.Fatal(err)
	}
	if got.Spec.DrainTimeoutSec != 0 || Wire(got).DrainTimeoutSec != 0 {
		t.Fatalf("stored %d", got.Spec.DrainTimeoutSec)
	}
}

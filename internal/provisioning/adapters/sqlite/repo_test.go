package sqlite_test

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/provisioning/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/provisioning/domain"
)

func TestKnownHosts(t *testing.T) {
	t.Parallel()
	r := sqlite.New(dbtest.Open(t))
	ctx := t.Context()
	if _, err := r.KnownHost(ctx, "2001:db8::1", 22); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	key, _ := domain.NewHostKey("ssh-ed25519", "SHA256:nThbg6kXUpJWGl7E1IGOCspRomTxdCARLviKw6E5SY8")
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	kh, _ := domain.NewKnownHost("2001:db8::1", 22, key, "u1", now)
	if err := r.SaveKnownHost(ctx, kh); err != nil {
		t.Fatal(err)
	}
	if err := r.SaveKnownHost(ctx, kh); err == nil {
		t.Fatal("a confirmed key was overwritten")
	}
	got, err := r.KnownHost(ctx, "2001:db8::1", 22)
	if err != nil || got.Key != key || !got.ConfirmedAt.Equal(now) || got.ConfirmedBy != "u1" {
		t.Fatalf("got %+v, %v", got, err)
	}
	if err := r.DeleteKnownHost(ctx, "2001:db8::1", 22); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteKnownHost(ctx, "2001:db8::1", 22); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestJobsRoundTrip(t *testing.T) {
	t.Parallel()
	r := sqlite.New(dbtest.Open(t))
	ctx := t.Context()
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	tg, _ := domain.NewTarget("build-01.example.com", 2222, "deploy")
	j := domain.NewJob("j1", tg, domain.AuthKey, "u1", now)
	if err := r.CreateJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	if un, _ := r.Unfinished(ctx); len(un) != 1 {
		t.Fatalf("unfinished = %d", len(un))
	}
	pf := domain.Preflight{OSID: "debian", Arch: "aarch64", Systemd: true, PackageManager: true, GitHub: "yes",
		Networks: []domain.Net{{Name: "eth0", RxBps: 1}}}
	_ = j.Checked(pf, domain.PrivSudo, now)
	_ = j.Confirm(domain.Consent{Dangerous: true, DockerAccess: true}, now)
	j.TokenID = "tok1"
	j.AddLog("kindevai: installing the runner")
	_ = j.Succeed(now.Add(time.Minute))
	if err := r.SaveJob(ctx, j); err != nil {
		t.Fatal(err)
	}
	got, err := r.Job(ctx, "j1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Target != tg || got.Status != domain.StatusSucceeded || got.Privilege != domain.PrivSudo ||
		got.Preflight.Networks[0].Name != "eth0" || !got.Plan.Runs(domain.StepDocker) || got.TokenID != "tok1" ||
		len(got.Log) != 1 || got.FinishedAt == nil || !got.FinishedAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("round trip = %+v", got)
	}
	if un, _ := r.Unfinished(ctx); len(un) != 0 {
		t.Fatalf("unfinished after success = %d", len(un))
	}
	if all, _ := r.Jobs(ctx, 10); len(all) != 1 {
		t.Fatalf("jobs = %d", len(all))
	}
	if _, err := r.Job(ctx, "nope"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing job: %v", err)
	}
}

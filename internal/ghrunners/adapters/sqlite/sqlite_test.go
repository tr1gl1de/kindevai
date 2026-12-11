package sqlite_test

import (
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

var t0 = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

func node(t *testing.T, d *sql.DB, id string) {
	t.Helper()
	if _, err := d.ExecContext(t.Context(), `INSERT INTO runners(id, public_key, fingerprint, hostname, os, arch, status,
		enrollment_token_id, enrolled_at, approved_at) VALUES (?, ?, 'fp', 'host', 'linux', 'amd64', 'approved', 't', ?, ?)`,
		id, []byte(strings.Repeat(id[:1], 32)), t0.Format(time.RFC3339), t0.Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
}

// Regression (KIN-223): a loaded runner carries its repository's privacy from the latest listing (it was always
// false, so a private repository's host-socket runner could not be started and the public-repository guards
// misfired); a runner whose repository is unknown counts as public (fail closed).
func TestRunnerCarriesTheRepositoryPrivacy(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	node(t, d, "a1")
	r := sqlite.New(d)
	ctx := t.Context()
	repo := domain.Repository{ID: 42, InstallationID: 7, FullName: "acme/app", Private: true, SyncedAt: t0}
	if err := r.SaveRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"abc", "orphan"} {
		x, err := domain.NewRunner(id, "a1", repo, domain.Spec{Resources: domain.Resources{CPUMillis: 1000, MemoryBytes: 1 << 30}}, "u1", t0)
		if err != nil {
			t.Fatal(err)
		}
		if id == "orphan" {
			x.Repo.ID = 43
		}
		if err := r.CreateRunner(ctx, x); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := r.Runner(ctx, "abc"); err != nil || !got.Repo.Private {
		t.Fatalf("private repository: %+v %v", got.Repo, err)
	}
	if got, err := r.Runner(ctx, "orphan"); err != nil || got.Repo.Private {
		t.Fatalf("unknown repository: %+v %v", got.Repo, err)
	}
	repo.Private = false
	if err := r.SaveRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.Runner(ctx, "abc"); got.Repo.Private {
		t.Fatal("the repository turned public, the runner still says private")
	}
}

func TestRunnerRoundTrip(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	node(t, d, "a1")
	r := sqlite.New(d)
	ctx := t.Context()
	repo := domain.Repository{ID: 42, InstallationID: 7, FullName: "acme/app", Private: true, SyncedAt: t0}
	if err := r.SaveRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	x, err := domain.NewRunner("abc", "a1", repo, domain.Spec{Labels: []string{"self-hosted", "x"}, Image: "img",
		SidecarImage: "side", Resources: domain.Resources{CPUMillis: 1500, MemoryBytes: 1 << 30, SwapBytes: 5, CPUWeight: 3},
		Priority: 7, DrainTimeoutSec: 9}, "u1", t0)
	if err != nil {
		t.Fatal(err)
	}
	x.Repo.SyncedAt = time.Time{} // the listing's time lives in ghrunner_repos only
	if err := r.CreateRunner(ctx, x); err != nil {
		t.Fatal(err)
	}
	got, err := r.Runner(ctx, "abc")
	if err != nil || !reflect.DeepEqual(got, x) {
		t.Fatalf("got %+v %v\nwant %+v", got, err, x)
	}
	changed := t0.Add(time.Minute)
	x.Report("idle", "", "", &changed, `{"cpuMillis":1}`, 99, t0.Add(2*time.Minute))
	if _, err := x.Begin(domain.OpStop, "act1", t0); err != nil {
		t.Fatal(err)
	}
	x.RemovedGeneration = 4
	x.ScheduleJSON = `{"timezone":"UTC","windows":[]}` // KIN-216
	if err := r.SaveRunner(ctx, x); err != nil {
		t.Fatal(err)
	}
	got, _ = r.Runner(ctx, "abc")
	if !reflect.DeepEqual(got, x) {
		t.Fatalf("after save %+v\nwant %+v", got, x)
	}
	list, _ := r.Runners(ctx, "a1")
	all, _ := r.Runners(ctx, "")
	if len(all) != 1 || !all[0].Repo.Private {
		t.Fatalf("listed runner lost the repository's privacy: %+v", all)
	}
	other, _ := r.Runners(ctx, "zz")
	if len(list) != 1 || len(all) != 1 || len(other) != 0 {
		t.Fatalf("lists %d %d %d", len(list), len(all), len(other))
	}
	if err := r.DeleteRunner(ctx, "abc"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Runner(ctx, "abc"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleted: %v", err)
	}
	if err := r.SaveRunner(ctx, x); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("save of a deleted runner: %v", err)
	}
	gotRepo, err := r.Repository(ctx, 42)
	if err != nil || !reflect.DeepEqual(gotRepo, repo) {
		t.Fatalf("repo %+v %v", gotRepo, err)
	}
	if _, err := r.Repository(ctx, 1); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing repo: %v", err)
	}
}

func TestNodeAndDecisions(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	node(t, d, "a1")
	r := sqlite.New(d)
	ctx := t.Context()
	n, err := r.Node(ctx, "a1")
	if err != nil || n.Generation != 0 || n.ID != "a1" {
		t.Fatalf("new node %+v %v", n, err)
	}
	n.Next()
	n.ReportedGeneration, n.Refused, n.BudgetCPUMillis, n.PolicyJSON, n.PolicyUpdatedBy = 1, "not_enabled", 2000, "{}", "u1"
	n.PolicyUpdatedAt, n.StatusAt = &t0, &t0
	n.SetCriticalApps(true, "u1", t0) // KIN-217
	three := 3
	n.ReportForeign(&three, t0)
	n.ScheduleJSON, n.OnBoot = `{"timezone":"UTC","windows":[]}`, "stay_off" // KIN-216
	if err := r.SaveNode(ctx, n); err != nil {
		t.Fatal(err)
	}
	got, _ := r.Node(ctx, "a1")
	if !reflect.DeepEqual(got, n) {
		t.Fatalf("node %+v\nwant %+v", got, n)
	}
	if err := r.SaveNode(ctx, domainNode("missing")); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown node: %v", err)
	}
	dec := app.Decision{NodeID: "a1", ID: "d1", RunnerID: "abc", At: t0, Action: "suspend", Reason: "cpu_pressure", ReceivedAt: t0}
	if fresh, err := r.RecordDecision(ctx, dec); !fresh || err != nil {
		t.Fatalf("first %v %v", fresh, err)
	}
	if fresh, err := r.RecordDecision(ctx, dec); fresh || err != nil {
		t.Fatalf("duplicate %v %v", fresh, err)
	}
	ds, _ := r.Decisions(ctx, "a1", 10)
	if len(ds) != 1 || !reflect.DeepEqual(ds[0], dec) {
		t.Fatalf("decisions %+v", ds)
	}
	if err := r.PurgeDecisions(ctx, t0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if ds, _ := r.Decisions(ctx, "a1", 10); len(ds) != 0 {
		t.Fatal("old decision kept")
	}
}

func domainNode(id string) domain.Node { return domain.Node{ID: id} }

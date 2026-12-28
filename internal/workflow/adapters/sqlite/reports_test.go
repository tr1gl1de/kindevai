package sqlite_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-701: a report, its versions and its documents are stored; the project's removal takes them along.
func TestReportsAreStored(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	repo, ctx := sqlite.New(d), t.Context()
	at := time.Date(2026, 12, 28, 10, 0, 0, 0, time.UTC)
	r, err := domain.NewReport("R1", "p1", "u1", "Logic", "Describe it.", "key-1", at)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateReport(ctx, &r); err != nil {
		t.Fatal(err)
	}
	twin, _ := domain.NewReport("R2", "p1", "u1", "Logic", "Again.", "key-1", at)
	if err := repo.CreateReport(ctx, &twin); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("the same key: %v", err)
	}
	stale := r
	r.Plan([]domain.RepositoryInfo{{Name: "acme/app"}, {Name: "acme/web"}})
	if err := r.Start("r1", "claude", "opus", time.Hour, at.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	r.Spend(domain.AgentUsage{InputTokens: 5, CostUSD: 0.5})
	if err := repo.SaveReport(ctx, &r); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveReport(ctx, &stale); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("a stale version: %v", err)
	}
	if got, err := repo.Report(ctx, "R1"); err != nil || !reflect.DeepEqual(got, r) {
		t.Fatalf("got %+v %v\nwant %+v", got, err, r)
	}
	if got, err := repo.ReportByRequestKey(ctx, "p1", "key-1"); err != nil || got.ID != "R1" {
		t.Fatalf("by key %+v %v", got, err)
	}
	if n, err := repo.RunningReports(ctx); err != nil || n["r1"] != 1 || len(n) != 1 {
		t.Fatalf("running %v %v", n, err)
	}
	for _, c := range []string{"one", "two"} {
		if err := repo.PutReportDocument(ctx, "R1", domain.ReportDocument{Name: "a.md", Content: c}); err != nil {
			t.Fatal(err)
		}
	}
	if docs, err := repo.ReportDocuments(ctx, "R1"); err != nil || len(docs) != 1 || docs[0].Content != "two" {
		t.Fatalf("documents %v %v", docs, err)
	}
	// KIN-707: the same name in another part is another document.
	if err := repo.PutReportDocument(ctx, "R1", domain.ReportDocument{Repository: "acme/web", Name: "a.md", Content: "web"}); err != nil {
		t.Fatal(err)
	}
	if err := repo.DeletePartDocuments(ctx, "R1", ""); err != nil {
		t.Fatal(err)
	}
	if docs, err := repo.ReportDocuments(ctx, "R1"); err != nil || len(docs) != 1 || docs[0].Repository != "acme/web" || docs[0].Content != "web" {
		t.Fatalf("documents of the other part %v %v", docs, err)
	}
	if _, err := d.ExecContext(ctx, "DELETE FROM projects WHERE id = 'p1'"); err != nil {
		t.Fatal(err)
	}
	if as, err := repo.ActiveReports(ctx, 10); err != nil || len(as) != 0 {
		t.Fatalf("after the project %v %v", as, err)
	}
	if docs, err := repo.ReportDocuments(ctx, "R1"); err != nil || len(docs) != 0 {
		t.Fatalf("documents after the project %v %v", docs, err)
	}
}

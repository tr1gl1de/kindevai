package sqlite

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/agentsettings/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

func TestObservationsAndApprovalsRoundTrip(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	ctx := t.Context()
	if _, err := d.ExecContext(ctx, `INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'p1', 'P', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	r := New(d)
	h := strings.Repeat("a", 64)
	off := false
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	o := domain.Observation{ProjectID: "p1", Repository: "acme/app", RunnerID: "r1", SeenAt: at,
		Files: []domain.File{{Path: domain.ClaudeSettings, SHA256: h}}, Repo: domain.Layer{Deny: []string{"Bash(rm:*)"}, CodexNetwork: &off},
		Machine: domain.Layer{Allow: []string{"Read"}}, Dropped: []string{"Bash(make lint)"}, More: 2, Mode: "read-only"}
	if err := r.SaveObservation(ctx, o); err != nil {
		t.Fatal(err)
	}
	newer := o
	newer.RunnerID, newer.SeenAt = "r2", at.Add(time.Second)
	if err := r.SaveObservation(ctx, newer); err != nil {
		t.Fatal(err)
	}
	o.Dropped = []string{"Bash(x)"}
	if err := r.SaveObservation(ctx, o); err != nil { // replaces r1's
		t.Fatal(err)
	}
	if err := r.SaveObservation(ctx, domain.Observation{ProjectID: "gone", Repository: "a/b", RunnerID: "r1", SeenAt: at}); err != nil {
		t.Errorf("an observation of a deleted project: %v", err)
	}
	got, err := r.Observations(ctx, "p1", 10)
	if err != nil || len(got) != 2 || got[0].RunnerID != "r2" || !slices.Equal(got[1].Dropped, []string{"Bash(x)"}) ||
		got[1].Files[0].SHA256 != h || *got[1].Repo.CodexNetwork || got[1].More != 2 || got[1].Mode != "read-only" || !got[1].SeenAt.Equal(at) {
		t.Fatalf("observations %+v, %v", got, err)
	}

	a := domain.Approval{ProjectID: "p1", Repository: "acme/app", Path: domain.ClaudeSettings, SHA256: h,
		Allow: []string{"Bash(make lint)"}, By: "owner", At: at}
	if err := r.SaveApproval(ctx, a); err != nil {
		t.Fatal(err)
	}
	a.SHA256 = strings.Repeat("b", 64)
	if err := r.SaveApproval(ctx, a); err != nil {
		t.Fatal(err)
	}
	aps, err := r.Approvals(ctx, "p1")
	if err != nil || len(aps) != 1 || aps[0].SHA256 != a.SHA256 || !slices.Equal(aps[0].Allow, a.Allow) || aps[0].By != "owner" {
		t.Fatalf("approvals %+v, %v", aps, err)
	}
	a.ProjectID = "gone"
	if err := r.SaveApproval(ctx, a); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("approval for an unknown project: %v", err)
	}
	if ok, err := r.DeleteApproval(ctx, "p1", "acme/app", domain.ClaudeSettings); !ok || err != nil {
		t.Errorf("delete: %v %v", ok, err)
	}
	if ok, _ := r.DeleteApproval(ctx, "p1", "acme/app", domain.ClaudeSettings); ok {
		t.Error("deleted twice")
	}
}

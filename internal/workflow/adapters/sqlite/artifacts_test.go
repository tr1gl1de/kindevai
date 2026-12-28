package sqlite_test

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// AC (KIN-131): artifact rows round-trip, are unique per attempt and name, list newest first, sum for the quota and
// go with their task (cascade).
func TestArtifactsRoundTripAndCascade(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	r := sqlite.New(d)
	ctx := t.Context()
	for _, id := range []string{"t1", "t2"} {
		task, err := domain.NewTask(id, "p1", "Login", "", "u1", t0)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.CreateTask(ctx, &task); err != nil {
			t.Fatal(err)
		}
	}
	m := domain.DiscussionMessage{ID: "m1", TaskID: "t1", Role: domain.RoleUser, Author: "u1", PlanRevision: 1, Text: "x",
		Status: domain.MessagePending, SentAt: t0, CreatedAt: t0, UpdatedAt: t0}
	if err := r.CreateMessage(ctx, &m); err != nil {
		t.Fatal(err)
	}
	art := func(id, task, step, msg, name string, size int64, at time.Time) domain.Artifact {
		a := domain.Artifact{ID: id, ProjectID: "p1", TaskID: task, StepID: step, Fence: 1, RunnerID: "r1", MessageID: msg, Name: name,
			Size: size, SHA256: "ab", Kind: domain.ArtifactMarkdown, ContentType: "text/markdown; charset=utf-8", CreatedAt: at}
		if err := r.CreateArtifact(ctx, &a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	a1 := art("a1", "t1", "plan:R1", "m1", "report.md", 10, t0)
	a2 := art("a2", "t1", "S1", "", "report.md", 20, t0.Add(time.Minute))
	art("a3", "t2", "S2", "", "x.md", 5, t0)
	dup := a1
	dup.ID = "a4"
	if err := r.CreateArtifact(ctx, &dup); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("same name in one attempt: %v", err)
	}
	bad := a1
	bad.ID, bad.TaskID, bad.StepID = "a5", "nope", "S9"
	if err := r.CreateArtifact(ctx, &bad); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown task: %v", err)
	}
	if got, err := r.AgentArtifact(ctx, "a1"); err != nil || got != a1 {
		t.Fatalf("round trip %+v %v", got, err)
	}
	if _, err := r.AgentArtifact(ctx, "zz"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if got, err := r.TaskAgentArtifacts(ctx, "t1"); err != nil || len(got) != 2 || got[0].ID != "a2" || got[1].ID != "a1" {
		t.Fatalf("task list %v %v", got, err)
	}
	if got, err := r.AttemptArtifacts(ctx, "plan:R1", 1); err != nil || len(got) != 1 || got[0].ID != "a1" {
		t.Fatalf("attempt list %v %v", got, err)
	}
	if n, files, err := r.ArtifactUsage(ctx); err != nil || n != 35 || files != 3 {
		t.Fatalf("usage %d %d %v", n, files, err)
	}
	if got, err := r.ArtifactsBefore(ctx, t0.Add(time.Second), 10); err != nil || len(got) != 2 {
		t.Fatalf("before %v %v", got, err)
	}
	if known, err := r.ArtifactIDs(ctx, []string{"a1", "zz"}); err != nil || !known["a1"] || known["zz"] {
		t.Fatalf("ids %v %v", known, err)
	}
	if err := r.DeleteArtifact(ctx, a2.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AgentArtifact(ctx, a2.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleted: %v", err)
	}
	if _, err := d.ExecContext(ctx, `DELETE FROM tasks WHERE id = 't1'`); err != nil {
		t.Fatal(err)
	}
	if n, files, err := r.ArtifactUsage(ctx); err != nil || n != 5 || files != 1 {
		t.Fatalf("after cascade %d %d %v", n, files, err)
	}
}

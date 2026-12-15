package sqlite_test

import (
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-398: notes round-trip oldest first; the first assignment that carried a note stays recorded.
func TestAgentNotesRoundTrip(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	task, err := service(d, fixed).CreateTask(ctx, "p1", "Login", "", "u1")
	if err != nil {
		t.Fatal(err)
	}
	repo := sqlite.New(d)
	for i, text := range []string{"first", "second", "third"} {
		n := domain.AgentNote{ID: "n" + text, TaskID: task.ID, Author: "u1", Text: text, CreatedAt: t0.Add(time.Duration(i) * time.Minute)}
		if err := repo.CreateAgentNote(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.AgentNotes(ctx, task.ID, 2)
	if err != nil || len(got) != 2 || got[0].Text != "second" || got[1].Text != "third" || got[0].ReadAt != nil {
		t.Fatalf("notes = %+v, %v", got, err)
	}
	if err := repo.MarkAgentNotesRead(ctx, []string{"nsecond"}, "s1", 4, t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkAgentNotesRead(ctx, []string{"nsecond", "nthird"}, "s2", 9, t0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, _ = repo.AgentNotes(ctx, task.ID, 10)
	if got[1].ReadStepID != "s1" || got[1].ReadFence != 4 || !got[1].ReadAt.Equal(t0.Add(time.Hour)) || got[2].ReadStepID != "s2" || got[0].ReadAt != nil {
		t.Fatalf("read = %+v", got)
	}
	times, err := repo.AgentNoteTimes(ctx, "u1", t0.Add(time.Minute))
	if err != nil || len(times) != 2 {
		t.Fatalf("times = %v, %v", times, err)
	}
}

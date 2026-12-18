package sqlite_test

import (
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
)

// KIN-479: that a step's claim carries the AI CLI's permission bypass survives a save and load, so switching the bypass
// off can take it back later.
func TestTheStepsBypassIsStored(t *testing.T) {
	t.Parallel()
	d, _ := testDB(t)
	ctx := t.Context()
	svc := service(d, func() time.Time { return t0 })
	repo := sqlite.New(d)
	_, e := running(t, svc)
	st := e.StepByKey("backend")
	st.Bypass = true
	if err := repo.SaveExecution(ctx, &e); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Execution(ctx, e.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Step(st.ID).Bypass {
		t.Fatal("bypass not stored")
	}
}

package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

type slowStore struct {
	cancel context.CancelFunc
	calls  int
}

func (s *slowStore) Policy(context.Context) (RetentionPolicy, error) { return RetentionPolicy{}, nil }
func (s *slowStore) ProjectIDs(context.Context) ([]string, error)    { return []string{"p"}, nil }
func (s *slowStore) PruneActions(context.Context, string, time.Time, int) (int64, error) {
	return 0, nil
}
func (s *slowStore) StaleHeld(context.Context, time.Time, int) ([]domain.ActionRecord, error) {
	return nil, nil
}
func (s *slowStore) ExpireHeld(context.Context, string) (bool, error) { return false, nil }
func (s *slowStore) PruneMessages(context.Context, string, int, int) (int64, error) {
	s.calls++
	s.cancel() // the context ends mid-run, with full batches still coming back
	return RetentionBatch, nil
}

// KIN-553: a pass in the middle of a long run of full batches stops when the context ends, and Run returns.
func TestRunStopsOnCancelMidBatch(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	st := &slowStore{cancel: cancel}
	r := &Retention{Repo: st, Now: time.Now, Pause: time.Hour}
	done := make(chan struct{})
	go func() { r.Run(ctx); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not stop")
	}
	if st.calls != 1 {
		t.Fatalf("batches after cancel: %d", st.calls)
	}
}

// KIN-607: given-up messages older than the oldest one loaded are forgotten; the state a draft shares is not touched.
func TestDropGaveUpForgetsOldMessages(t *testing.T) {
	t.Parallel()
	st := projectState{gaveUp: map[string][]int64{"a": {1, 2, 5}, "b": {3}}}
	draft := st
	draft.dropGaveUp(5)
	if fmt.Sprint(draft.gaveUp) != "map[a:[5]]" || fmt.Sprint(st.gaveUp) != "map[a:[1 2 5] b:[3]]" {
		t.Fatalf("%v, before %v", draft.gaveUp, st.gaveUp)
	}
}

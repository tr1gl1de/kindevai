package app

import (
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

type fakeSessions struct {
	mu       sync.Mutex
	detached []string
	emptied  int
	err      error
}

func (f *fakeSessions) Detach(project, task string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return false, f.err
	}
	f.detached = append(f.detached, project+"/"+task)
	return true, nil
}

func (f *fakeSessions) EmptyTrash() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.emptied++
	return nil
}

func (f *fakeSessions) state() (detached, emptied int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.detached), f.emptied
}

func purge(t *testing.T, x *Executor, project, task string) {
	t.Helper()
	body, err := json.Marshal(protocol.SessionsPurge{Project: project, Task: task})
	if err != nil {
		t.Fatal(err)
	}
	if err := x.Command(t.Context(), protocol.Command{ID: "c", Kind: protocol.CommandSessionsPurge, Body: body}); err != nil {
		t.Fatal(err)
	}
}

// AC (KIN-239): the Control Plane's signal removes the finished task's session store.
func TestPurgeSessions(t *testing.T) {
	t.Parallel()
	x, _, _, _ := newExecutor(domain.Policy{Projects: []string{"P1"}})
	s := &fakeSessions{}
	x.Sessions = s
	purge(t, x, "P1", "T1")
	waitFor(t, "purged", func() bool { d, e := s.state(); return d == 1 && e == 1 })
	if s.detached[0] != "P1/T1" {
		t.Fatalf("detached %v", s.detached)
	}
	// A failing store or a malformed command never stops the command stream.
	s.err = errors.New("disk")
	purge(t, x, "P1", "T1")
	purge(t, x, "", "T1")
	if err := x.Command(t.Context(), protocol.Command{ID: "c", Kind: protocol.CommandSessionsPurge, Body: json.RawMessage(`[]`)}); err != nil {
		t.Fatal(err)
	}
	x.Sessions = nil
	purge(t, x, "P1", "T1")
}

// KIN-239: an attempt of the task that still runs (its cancel is on the way) keeps its store until it ends; an
// attempt of another task delays nothing.
func TestPurgeSessionsWaitsForTheRunningAttempt(t *testing.T) {
	t.Parallel()
	x, l, _, _ := newExecutor(domain.Policy{Projects: []string{"P1"}})
	s := &fakeSessions{}
	x.Sessions = s
	if err := x.Assign(t.Context(), assignment("P1")); err != nil {
		t.Fatal(err)
	}
	purge(t, x, "P1", "T1")
	purge(t, x, "P1", "T2")
	waitFor(t, "the other task purged", func() bool { _, e := s.state(); return e == 1 })
	if s.detached[0] != "P1/T2" || len(s.detached) != 1 {
		t.Fatalf("detached %v", s.detached)
	}
	l.proc(0).end(domain.Exit{Code: 0})
	waitFor(t, "purged after the attempt", func() bool { d, e := s.state(); return d == 2 && e == 2 })
}

// KIN-239: the task was retried while the purge waited for the old attempt: the new attempt's sessions stay.
func TestPurgeSessionsLeavesARetriedTask(t *testing.T) {
	t.Parallel()
	x, l, _, _ := newExecutor(domain.Policy{Projects: []string{"P1"}})
	s := &fakeSessions{}
	x.Sessions = s
	if err := x.Assign(t.Context(), assignment("P1")); err != nil {
		t.Fatal(err)
	}
	purge(t, x, "P1", "T1")
	again := assignment("P1")
	again.Step = "S2"
	if err := x.Assign(t.Context(), again); err != nil {
		t.Fatal(err)
	}
	l.proc(0).end(domain.Exit{Code: 0})
	waitFor(t, "the old attempt ended", func() bool { return len(x.Attempts()) == 1 })
	l.proc(1).end(domain.Exit{Code: 0})
	x.wg.Wait()
	if d, _ := s.state(); d != 0 {
		t.Fatalf("detached %v", s.detached)
	}
}

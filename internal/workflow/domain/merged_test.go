package domain

import "testing"

// KIN-611: ending a round returns the step to its published work: the round's attempts are cancelled, not failed, its token
// is dead, and what the step reports is what was published.
func TestEndRoundReturnsTheStepToItsPublishedWork(t *testing.T) {
	t.Parallel()
	e, id := published(t)
	before := e.Step(id).HumanReport()
	if e.EndRound(id, "merged", t0) != nil {
		t.Fatal("no round runs")
	}
	if err := e.ReopenForCI(id, "unit failed", t0); err != nil {
		t.Fatal(err)
	}
	s := e.Step(id)
	fence := s.Fence
	ended := e.EndRound(id, "merged", t0)
	if ended == nil || ended.Held || e.State != ExecutionSucceeded || e.FinishedAt == nil || s.State != StepSucceeded {
		t.Fatalf("ended %+v execution %s step %s", ended, e.State, s.State)
	}
	if s.PublishedHead() == "" || s.HumanReport() != before || s.Fence < fence {
		t.Fatalf("published %q report %q, want %q", s.PublishedHead(), s.HumanReport(), before)
	}
	if e.EndRound(id, "merged", t0) != nil {
		t.Fatal("ended twice")
	}
}

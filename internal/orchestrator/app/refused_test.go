package app_test

import (
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

// KIN-712: a runner that finds the assignment invalid finds the same the next time: no retry, one error. A message
// written after it gets a run of its own.
func TestInvalidAssignmentIsNotRetried(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.say(t, "x")
	r := f.pl.reqs[0]
	const reason = "assignment refused by the runner: invalid assignment: prompt"
	if err := f.runs.Fail(t.Context(), r.StepID, "r1", r.Fence, reason); err != nil {
		t.Fatal(err)
	}
	f.runs.Tick(t.Context())
	if len(f.pl.reqs) != 1 {
		t.Fatalf("retried: %d runs", len(f.pl.reqs))
	}
	said := 0
	for _, m := range f.repo.msgs {
		if m.Role == domain.RoleAssistant {
			said++
			if p := m.Notice.Params; strings.Contains(m.Text, "Trying again") || p.Retrying == nil || *p.Retrying {
				t.Fatalf("notice %q %+v", m.Text, p)
			}
		}
	}
	if said != 1 {
		t.Fatalf("%d errors in the chat", said)
	}
	f.say(t, "y")
	if len(f.pl.reqs) != 2 {
		t.Fatalf("a new message does not start a run: %d", len(f.pl.reqs))
	}
}

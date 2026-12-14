package app_test

import (
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// KIN-347: an answer over our own limit is not retried, so the first attempt settles what the last one would have: nothing
// stays queued or "awaiting publication" for ever.
func TestAPermanentFailureIsSettledAtOnce(t *testing.T) {
	t.Parallel()
	tooLarge := messaging.Permanent(errors.New("over our limit"))
	e := newIntakeEnv(t)
	e.src.err = tooLarge
	if _, err := e.intake.RunIssue(t.Context(), alicePrincipal, "p1", "KIN-1"); err != nil {
		t.Fatal(err)
	}
	e.deliver(t)
	if r := e.record(t, "p1", "KIN-1"); r.Outcome != domain.OutcomeRejected || r.Reason != domain.ReasonUnavailable {
		t.Fatalf("run by ID: %+v", r)
	}

	s, c, st, q := issueSync(ytConn{})
	if err := s.Comment(t.Context(), "task/t1/v3/final", "t1", "p1", "KIN-7", "Done"); err != nil {
		t.Fatal(err)
	}
	c.err = tooLarge
	if err := s.HandleWrite(t.Context(), deliveries(q, 1)[0]); !messaging.IsPermanent(err) {
		t.Fatalf("write = %v", err)
	}
	if status, _ := st.status("task/t1/v3/final"); status != domain.WriteFailed {
		t.Fatalf("write is %s", status)
	}
}

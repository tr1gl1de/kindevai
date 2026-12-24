package app

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// recordingSessions holds only the sessions the executor remembered, per project and task, as the runner's index does.
type recordingSessions struct{ fakeResumable }

func (r *recordingSessions) Resumable(q SessionQuery) bool {
	remembered, _ := r.state()
	for _, s := range remembered {
		if s.Project == q.Project && s.Task == q.Task && s.Agent == q.Agent && s.Session == q.Session {
			return true
		}
	}
	return false
}

// KIN-640: the second message of a project's chat continues the CLI session of the first one. The session belongs to
// that project's chat only: a task's chat and another project's chat answer afresh.
func TestProjectChatSessionIsResumedByTheNextMessage(t *testing.T) {
	t.Parallel()
	x, l, _, ev, ag := newCLIExecutor()
	s := &recordingSessions{}
	x.Resumable = s
	turn := func(i int, project, task, resume string) domain.AgentRequest {
		t.Helper()
		a := chatAssignment(domain.AgentClaude)
		a.Step, a.Project, a.Task, a.Resume = "orch-"+string(rune('a'+i)), project, task, resume
		if err := x.Assign(t.Context(), a); err != nil {
			t.Fatal(err)
		}
		l.proc(i).end(domain.Exit{})
		waitFor(t, "completed", func() bool { return len(ev.ofKind(protocol.EventCompleted)) == i+1 })
		ag.mu.Lock()
		defer ag.mu.Unlock()
		return ag.prepared[i]
	}
	chat := protocol.ProjectChatTask("P1")
	turn(0, "P1", chat, "")
	if got := turn(1, "P1", chat, "sess-1").Resume; got != "sess-1" {
		t.Fatalf("the second message did not resume: %q", got)
	}
	if got := turn(2, "P1", "T1", "sess-1").Resume; got != "" {
		t.Fatalf("a task's chat resumed the project's session: %q", got)
	}
	if got := turn(3, "P2", protocol.ProjectChatTask("P2"), "sess-1").Resume; got != "" {
		t.Fatalf("another project resumed the session: %q", got)
	}
}

package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// KIN-648: the assignment's panel tools reach the CLI run of a chat turn, which stays read-only, and the run's token
// is masked in everything the CLI writes.
func TestPanelToolsReachTheRunAndTheTokenIsMasked(t *testing.T) {
	t.Parallel()
	const token = "run-token-0123456789"
	x, l, _, ev, ag := newCLIExecutor()
	ag.stdout = "Authorization: " + token + "\n"
	cmd := chatCommand(t, protocol.Assign{Step: "TURN1", Fence: 1, Execution: "E1", Task: "T1", Project: "P1",
		Repository: "acme/app", Adapter: domain.AgentClaude, Role: protocol.RoleChat, Prompt: "What is running?",
		Tools: &protocol.PanelTools{URL: "https://panel.example/mcp", Token: token, Names: []string{"list_tasks"}}})
	if err := x.Command(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "launch", func() bool { return l.count() == 1 })
	got := ag.prepared[0].Tools
	if got == nil || got.Token.Reveal() != token || got.URL != "https://panel.example/mcp" ||
		!slices.Equal(got.Names, []string{"list_tasks"}) || ag.perms[0] != domain.PermissionsReadOnly {
		t.Fatalf("tools %+v perms %v", got, ag.perms[0])
	}
	l.proc(0).end(domain.Exit{})
	waitFor(t, "completed", func() bool { return len(ev.ofKind(protocol.EventCompleted)) == 1 })
	if len(ev.ofKind(protocol.EventOutput)) == 0 {
		t.Fatal("no output was streamed")
	}
	ev.mu.Lock()
	defer ev.mu.Unlock()
	for _, e := range ev.evs {
		if strings.Contains(e.body, token) {
			t.Fatalf("token in %s: %s", e.kind, e.body)
		}
	}
}

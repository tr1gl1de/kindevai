package cliagent

import (
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

func parseLines(p Parser, lines ...string) []domain.AgentEvent {
	var evs []domain.AgentEvent
	for _, l := range lines {
		evs = append(evs, p.Parse([]byte(l))...)
	}
	return evs
}

// KIN-497: Claude's tool calls carry their id, and the result that answers one (a user message's tool_result block)
// is an event of its own: its text, bounded, and whether the tool failed.
func TestClaudeToolCallsAndResults(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("y", domain.MaxEventText+100)
	evs := parseLines(Claude{}.Parser(),
		`{"type":"assistant","message":{"content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls"}}]},"session_id":"s"}`,
		`{"type":"user","message":{"role":"user","content":[{"tool_use_id":"toolu_1","type":"tool_result","content":"a\nb"}]},"session_id":"s"}`,
		`{"type":"user","message":{"role":"user","content":[{"tool_use_id":"toolu_2","type":"tool_result","is_error":true,"content":[{"type":"text","text":"no such file"},{"type":"image"},{"type":"text","text":"x"}]}]},"session_id":"s"}`,
		`{"type":"user","message":{"role":"user","content":[{"tool_use_id":"toolu_3","type":"tool_result","content":"`+long+`"}]},"session_id":"s"}`,
		`{"type":"user","message":{"role":"user","content":"a plain prompt"},"session_id":"s"}`,
	)
	if len(evs) != 4 {
		t.Fatalf("events = %+v", evs)
	}
	if e := evs[0]; e.Kind != domain.EventToolUse || e.ToolID != "toolu_1" || e.Tool != "Bash" || e.Input != `{"command":"ls"}` {
		t.Fatalf("tool use = %+v", e)
	}
	if e := evs[1]; e.Kind != domain.EventToolResult || e.ToolID != "toolu_1" || e.Text != "a\nb" || e.Failed || e.Session != "s" {
		t.Fatalf("tool result = %+v", e)
	}
	if e := evs[2]; e.Kind != domain.EventToolResult || e.ToolID != "toolu_2" || e.Text != "no such file\nx" || !e.Failed {
		t.Fatalf("failed tool result = %+v", e)
	}
	// Bounded by the raw bound only: the executor masks the whole of it before it cuts it to MaxToolOutput.
	if e := evs[3]; len(e.Text) > domain.MaxEventText+3 || len(e.Text) <= domain.MaxToolOutput+3 || !strings.HasSuffix(e.Text, "…") {
		t.Fatalf("tool output not bounded: %d bytes", len(e.Text))
	}
}

// KIN-497: Codex's command has an id from its start to its end; the end is the result (output, failed on a non-zero
// exit code). An item reported only when it is complete is a call and its result at once.
func TestCodexToolCallsAndResults(t *testing.T) {
	t.Parallel()
	evs := parseLines(Codex{}.Parser(),
		`{"type":"thread.started","thread_id":"th"}`,
		`{"type":"item.started","item":{"id":"item_1","type":"command_execution","command":"bash -lc ls","aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"item_1","type":"command_execution","command":"bash -lc ls","aggregated_output":"go.mod\n","exit_code":0,"status":"completed"}}`,
		`{"type":"item.started","item":{"id":"item_2","type":"command_execution","command":"false","aggregated_output":"","exit_code":null,"status":"in_progress"}}`,
		`{"type":"item.completed","item":{"id":"item_2","type":"command_execution","command":"false","aggregated_output":"boom","exit_code":1,"status":"failed"}}`,
		`{"type":"item.completed","item":{"id":"item_3","type":"file_change","changes":[{"path":"a.go","kind":"update"}],"status":"completed"}}`,
		`{"type":"item.completed","item":{"id":"item_4","type":"mcp_tool_call","server":"gh","tool":"pr","status":"failed"}}`,
	)
	want := []struct {
		kind   domain.EventKind
		id     string
		tool   string
		text   string
		failed bool
	}{
		{domain.EventSession, "", "", "", false},
		{domain.EventToolUse, "item_1", "command", "", false},
		{domain.EventToolResult, "item_1", "", "go.mod\n", false},
		{domain.EventToolUse, "item_2", "command", "", false},
		{domain.EventToolResult, "item_2", "", "boom", true},
		{domain.EventToolUse, "item_3", "file_change", "", false},
		{domain.EventToolResult, "item_3", "", "", false},
		{domain.EventToolUse, "item_4", "mcp:gh/pr", "", false},
		{domain.EventToolResult, "item_4", "", "", true},
	}
	if len(evs) != len(want) {
		t.Fatalf("events = %+v", evs)
	}
	for i, w := range want {
		e := evs[i]
		if e.Kind != w.kind || e.ToolID != w.id || e.Tool != w.tool || e.Text != w.text || e.Failed != w.failed {
			t.Fatalf("event %d = %+v, want %+v", i, e, w)
		}
		if i > 0 && e.Session != "th" {
			t.Fatalf("event %d session = %q", i, e.Session)
		}
	}
}

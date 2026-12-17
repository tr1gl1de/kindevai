package domain

import (
	"strings"
	"testing"
	"time"
)

var toolT0 = time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)

func useAt(id, tool, input string, s int) ToolEvent {
	return ToolEvent{ID: id, Tool: tool, Input: input, At: toolT0.Add(time.Duration(s) * time.Second)}
}

func resultAt(id, output string, failed bool, s int) ToolEvent {
	return ToolEvent{Result: true, ID: id, Output: output, Failed: failed, At: toolT0.Add(time.Duration(s) * time.Second)}
}

// KIN-497: a call and its result are one row: name, what it was given, what it gave back, how it ended, how long it took.
func TestToolCallsPairCallsWithTheirResults(t *testing.T) {
	t.Parallel()
	got := PairToolCalls([]ToolEvent{
		useAt("a", "Bash", `{"command":"go test ./...","description":"run tests"}`, 0),
		useAt("b", "Read", `{"file_path":"/work/a.go"}`, 1),
		resultAt("a", "ok\n", false, 4),
		resultAt("b", "no such file", true, 2),
		useAt("c", "command", "bash -lc ls", 5),
		resultAt("zz", "a result of a call before the window", false, 6),
	}, true)
	if got.Earlier || len(got.Calls) != 3 {
		t.Fatalf("calls %+v", got)
	}
	a, b, c := got.Calls[0], got.Calls[1], got.Calls[2]
	if a.Tool != "Bash" || a.Summary != "go test ./..." || a.Output != "ok\n" || a.Status != ToolDone || a.Duration != 4*time.Second ||
		!a.At.Equal(toolT0) || !a.Ended {
		t.Fatalf("a = %+v", a)
	}
	if b.Summary != "/work/a.go" || b.Status != ToolFailed || b.Duration != time.Second {
		t.Fatalf("b = %+v", b)
	}
	if c.Summary != "bash -lc ls" || c.Status != ToolRunning || c.Ended {
		t.Fatalf("c = %+v", c)
	}
	// Once the turn is over a call without a result says nothing of how it ended.
	if done := PairToolCalls([]ToolEvent{useAt("c", "command", "ls", 0)}, false); done.Calls[0].Status != ToolUnknown {
		t.Fatalf("ended turn: %+v", done.Calls[0])
	}
}

// KIN-497: at most MaxTurnToolCalls of the newest calls are kept; inputs, outputs and names are bounded and lose control
// characters (untrusted text).
func TestToolCallsAreBoundedAndClean(t *testing.T) {
	t.Parallel()
	var evs []ToolEvent
	for i := range MaxTurnToolCalls + 5 {
		evs = append(evs, useAt(string(rune('A'+i)), "Bash", `{"command":"x"}`, i))
	}
	evs = append(evs, useAt("long", strings.Repeat("n", 500), "\x1b[31m"+strings.Repeat("i", 3*MaxToolCallInput), 99),
		resultAt("long", "a\x00b\tc\n"+strings.Repeat("o", 3*MaxToolCallOutput), false, 100))
	got := PairToolCalls(evs, false)
	if !got.Earlier || len(got.Calls) != MaxTurnToolCalls {
		t.Fatalf("%d calls, earlier %v", len(got.Calls), got.Earlier)
	}
	last := got.Calls[len(got.Calls)-1]
	if len(last.Tool) > 128+3 || len(last.Input) > MaxToolCallInput+3 || len(last.Output) > MaxToolCallOutput+3 ||
		len(last.Summary) > MaxToolCallSummary+3 {
		t.Fatalf("unbounded: tool %d input %d output %d summary %d", len(last.Tool), len(last.Input), len(last.Output), len(last.Summary))
	}
	if strings.ContainsAny(last.Input+last.Output, "\x1b\x00") || !strings.HasPrefix(last.Output, "ab\tc\n") {
		t.Fatalf("control characters kept: %q", last.Output[:8])
	}
}

// KIN-497: the summary is the call's most telling argument, also from an input the runner cut off.
func TestToolCallSummary(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		`{"pattern":"TODO","path":"internal"}`:             "TODO",
		`{"file_path":"/w/a.go","content":"x"}`:            "/w/a.go",
		`{"command":"echo \"hi\"\nls","description":"d"}`:  `echo "hi" ls`,
		`{"content":"x","command":"go vet ./... && go te…`: "go vet ./... && go te…",
		`{"url":"https://example.com"}`:                    "https://example.com",
		`{"other":1}`:                                      "",
		"":                                                 "",
		"bash -lc 'rg -l login'\nsecond line":              "bash -lc 'rg -l login'",
		`[{"path":"/work/README.md","kind":"update"}]`:     "/work/README.md",
	} {
		if got := PairToolCalls([]ToolEvent{useAt("a", "t", in, 0)}, false).Calls[0].Summary; got != want {
			t.Errorf("summary(%q) = %q, want %q", in, got, want)
		}
	}
}

// KIN-497 review: format characters (bidi overrides and isolates, zero-width ones) never reach a tool's name, summary,
// input or output: they could make a command read as another one.
func TestToolCallsDropFormatCharacters(t *testing.T) {
	t.Parallel()
	const hidden = "\u202e\u2066\u200b\u200d\ufeff"
	got := PairToolCalls([]ToolEvent{
		useAt("a", "Ba"+hidden+"sh", `{"command":"rm -rf /tmp/x`+hidden+`"}`, 0),
		resultAt("a", "ok"+hidden, false, 1),
	}, false).Calls[0]
	for name, v := range map[string]string{"tool": got.Tool, "summary": got.Summary, "input": got.Input, "output": got.Output} {
		if strings.ContainsAny(v, hidden) {
			t.Errorf("%s keeps format characters: %q", name, v)
		}
	}
	if got.Tool != "Bash" || got.Summary != "rm -rf /tmp/x" {
		t.Fatalf("call %+v", got)
	}
}

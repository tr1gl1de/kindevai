package thoughts

import (
	"strings"
	"testing"
)

const marker = "MARK-7f3a"

func read(t *testing.T, lines ...string) (kept string, text string, hidden int) {
	t.Helper()
	var r Reader
	var k, x strings.Builder
	for _, l := range lines {
		b, ps := r.Read([]byte(l + "\n"))
		k.Write(b)
		for _, p := range ps {
			if p.Start {
				x.WriteString("|")
			}
			x.WriteString(p.Text)
			if p.Hidden {
				hidden++
			}
		}
	}
	return k.String(), x.String(), hidden
}

// The shapes below are Claude Code 2.1.347's own output, shortened.
func TestClaudeThinkingIsReadOnceAndCutOut(t *testing.T) {
	t.Parallel()
	const tail = `"parent_tool_use_id":null,"session_id":"s"}`
	kept, text, hidden := read(t,
		`{"type":"system","subtype":"init","session_id":"s","model":"claude-opus-5-5"}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}},`+tail,
		`{"type":"system","subtype":"thinking_tokens","estimated_tokens":2,"session_id":"s"}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Read `+marker+`"}},`+tail,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":" first"}},`+tail,
		`{"type":"assistant","message":{"id":"m","content":[{"type":"thinking","thinking":"Read `+marker+` first","signature":"x"}]},`+tail,
		`{"type":"stream_event","event":{"type":"content_block_stop","index":0},`+tail,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Done"}},`+tail,
		`{"type":"assistant","message":{"id":"m","content":[{"type":"text","text":"a <b> & c"}]},`+tail,
	)
	if text != "|Read "+marker+" first" || hidden != 0 {
		t.Fatalf("thinking %q, hidden %d", text, hidden)
	}
	want := `{"type":"system","subtype":"init","session_id":"s","model":"claude-opus-5-5"}` + "\n" +
		`{"type":"assistant","message":{"id":"m","content":[{"type":"text","text":"a <b> & c"}]},` + tail + "\n"
	if kept != want {
		t.Fatalf("kept\n%s\nwant\n%s", kept, want)
	}
}

func TestClaudeWithoutPartialMessages(t *testing.T) {
	t.Parallel()
	kept, text, hidden := read(t,
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"`+marker+`"},{"type":"text","text":"<go>"},{"type":"tool_use","name":"Edit","input":{"a":1}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"","signature":"x"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"redacted_thinking","data":"x"}]}}`)
	if text != "|"+marker || hidden != 2 {
		t.Fatalf("thinking %q, hidden %d", text, hidden)
	}
	if want := `{"message":{"content":[{"type":"text","text":"<go>"},{"type":"tool_use","name":"Edit","input":{"a":1}}]},"type":"assistant"}` + "\n"; kept != want {
		t.Fatalf("kept %s", kept)
	}
}

func TestSubagentThinkingIsNotTakenForTheStreamedBlock(t *testing.T) {
	t.Parallel()
	_, text, _ := read(t,
		`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"main"}},"parent_tool_use_id":null}`,
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"sub"}]},"parent_tool_use_id":"t1"}`,
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"main"}]},"parent_tool_use_id":null}`)
	if text != "|main|sub" {
		t.Fatalf("thinking %q", text)
	}
}

func TestCodexReasoning(t *testing.T) {
	t.Parallel()
	kept, text, _ := read(t,
		`{"type":"item.completed","item":{"id":"item_0","type":"reasoning","text":"**`+marker+`**"}}`,
		`{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"reasoning done"}}`,
		`{"type":"turn.completed","usage":{"output_tokens":1,"reasoning_output_tokens":0}}`)
	if text != "|**"+marker+"**" || strings.Contains(kept, marker) || strings.Count(kept, "\n") != 2 {
		t.Fatalf("thinking %q kept %s", text, kept)
	}
}

func TestUnsureLinesAreDroppedAndOthersKept(t *testing.T) {
	t.Parallel()
	for _, l := range []string{
		`{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"` + marker, // the CLI was killed
		`{"type":"future_kind","blocks":[{"type": "thinking", "thinking": "` + marker + `"}]}`,
	} {
		if got := Strip([]byte(l)); got != nil {
			t.Errorf("kept %s", got)
		}
	}
	for _, l := range []string{
		"plain text about thinking\n", "\n", "",
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"\"type\":\"thinking\" in a file"}]}}`,
		`{"type":"result","result":"I was thinking"}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"thinking"}]}}`,
		`{"type":"system","subtype":"init","tools":["thinking"]}`,
	} {
		if got := Strip([]byte(l)); string(got) != l {
			t.Errorf("changed %q to %q", l, got)
		}
	}
}

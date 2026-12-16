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
			if p.Answer {
				continue
			}
			if p.Start || p.Whole {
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
	if want := `{"message":{"content":[{"text":"<go>","type":"text"},{"input":{"a":1},"name":"Edit","type":"tool_use"}]},"type":"assistant"}` + "\n"; kept != want {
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
		`{"type":"stream_event","event":{"delta":{"thin` + marker,
		marker + `","signature":"c2ln"}]}}`,
	} {
		if got := Strip([]byte(l)); got != nil {
			t.Errorf("kept %s", got)
		}
		if got := StripOutput("a\n" + l); got != "a\n" {
			t.Errorf("kept in a chunk: %s", got)
		}
	}
	for _, l := range []string{
		"plain text about thinking\n", "\n", "",
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"\"type\":\"thinking\" in a file"}]}}`,
		`{"type":"result","result":"I was thinking","usage":{"output_tokens_details":{"thinking_tokens":12345678901234567890}}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"thinking"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"x","input":{"type":"reasoning","thinking":"work"}}]}}`,
		`{"type":"system","subtype":"init","tools":["thinking"]}`,
		`{"type":"turn.completed","usage":{"reasoning_output_tokens":3}}`,
	} {
		if got := Strip([]byte(l)); string(got) != l {
			t.Errorf("changed %q to %q", l, got)
		}
	}
	if l := `{"type":"user","message":{"content":"a long file about thinking`; StripOutput(l) != l {
		t.Error("the beginning of another long line was dropped")
	}
}

// Shapes no CLI is known to print today: a new version must not put the thinking into the log.
func TestOtherShapesOfThinkingAreCutOut(t *testing.T) {
	t.Parallel()
	for _, l := range []string{
		`{"type":"future_kind","blocks":[{"type": "thinking", "thinking": "MARK"}]}`,
		`{"id":"0","msg":{"type":"agent_reasoning","text":"MARK"}}`,
		`{"type":"event_msg","payload":{"type":"agent_reasoning","text":"MARK"}}`,
		`{"type":"item.reasoning.delta","delta":"MARK"}`,
		`{"type":"item.completed","item":{"type":"agent_reasoning","text":"MARK"}}`,
		`{"type":"item.completed","item":{"type":"note","reasoning":"MARK"}}`,
		`{"type":"system","subtype":"thinking_delta","thinking":"MARK"}`,
		`{"type":"user","message":{"content":[{"type":"thinking","thinking":"MARK"}]}}`,
		`{"type":"user","tool_use_result":{"content":[{"type":"thinking","thinking":"MARK"},{"type":"text","text":"x"}]}}`,
		"\ufeff" + `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"MARK"}]}}`,
		"\x1b[0m" + `{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"MARK"}]}}`,
		`[{"type":"thinking","thinking":"MARK"}]`,
		`{"type":"new","block":{"type":` + "\t" + `"thinking","thinking":"MARK"}}`,
		// the agent printed a session file of Claude Code or Codex
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"{\"type\":\"thinking\",\"thinking\":\"a \\\"MARK\\\" b\",\"signature\":\"x\"}"}]}}`,
		`{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"{\"type\":\"reasoning\",\"summary\":[{\"type\":\"summary_text\",\"text\":\"MARK\"}]}"}}`,
	} {
		if got := Strip([]byte(l)); strings.Contains(string(got), "MARK") {
			t.Errorf("%s\n  left %s", l, got)
		}
	}
	got := string(Strip([]byte(`{"type":"user","message":{"content":"before {\"thinking\":\"MARK\"} after"}}`)))
	if !strings.Contains(got, "before ") || !strings.Contains(got, NotStored) || !strings.Contains(got, " after") {
		t.Errorf("the rest of a tool's output: %s", got)
	}
}

// answer reads the answer pieces: "|" where a block starts, "$" where it ends.
func answer(t *testing.T, lines ...string) (kept, text string) {
	t.Helper()
	var r Reader
	var k, x strings.Builder
	for _, l := range lines {
		b, ps := r.Read([]byte(l + "\n"))
		k.Write(b)
		for _, p := range ps {
			if !p.Answer {
				continue
			}
			if p.Start || p.Whole {
				x.WriteString("|")
			}
			x.WriteString(p.Text)
			if p.End || p.Whole {
				x.WriteString("$")
			}
		}
	}
	return k.String(), x.String()
}

// KIN-420: a chat turn's answer is read while Claude writes it (text_delta), block by block, never a subagent's, and
// the stream events stay out of what is kept; thinking stays apart from it.
func TestClaudeAnswerIsReadWhileItIsWritten(t *testing.T) {
	t.Parallel()
	const tail = `"parent_tool_use_id":null,"session_id":"s"}`
	ev := func(e string) string { return `{"type":"stream_event","event":` + e + `,` + tail }
	kept, text := answer(t,
		ev(`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`),
		ev(`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"`+marker+`"}}`),
		ev(`{"type":"content_block_stop","index":0}`),
		ev(`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`),
		ev(`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"The plan "}}`),
		ev(`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"has <b>2</b> steps."}}`),
		ev(`{"type":"content_block_stop","index":1}`),
		`{"type":"assistant","message":{"content":[{"type":"text","text":"The plan has <b>2</b> steps."}]},`+tail,
		`{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"sub"}},"parent_tool_use_id":"t1"}`,
		ev(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`),
		ev(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Next."}}`),
		ev(`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use"}}`),
	)
	if text != "|The plan has <b>2</b> steps.$|Next.$" {
		t.Fatalf("answer %q", text)
	}
	if strings.Contains(kept, "stream_event") || strings.Contains(kept, marker) || !strings.Contains(kept, "The plan has") {
		t.Fatalf("kept %s", kept)
	}
}

// KIN-420: Codex prints a message whole; the reasoning is not part of the answer.
func TestCodexAnswerIsReadWhole(t *testing.T) {
	t.Parallel()
	kept, text := answer(t,
		`{"type":"item.completed","item":{"id":"item_0","type":"reasoning","text":"`+marker+`"}}`,
		`{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"Two steps."}}`,
		`{"type":"item.completed","item":{"id":"item_2","type":"agent_message","text":""}}`)
	if text != "|Two steps.$" || strings.Contains(kept, marker) || !strings.Contains(kept, "Two steps.") {
		t.Fatalf("answer %q kept %s", text, kept)
	}
}

// Package thoughts separates an AI CLI's thinking from the rest of its JSONL output (KIN-371). Thinking is shown live
// and kept nowhere, so it is cut out before the output reaches a file, the event spool or the database.
//
// What the CLIs print (checked 2026-12-15 against the documentation and Claude Code 2.1.347 talking to a local fake API;
// Codex against its documentation and source only):
//
//   - Claude Code, stream-json: an "assistant" message per finished content block, thinking blocks among them, and with
//     --include-partial-messages "stream_event" lines with thinking_delta pieces. The text is a summary (never the raw
//     reasoning), or empty when the summary is not asked for or the model gives none; redacted_thinking has none.
//   - Codex, exec --json: an item of type "reasoning" with the summary, printed once it is complete, and no item when
//     there is no summary.
//
// Cutting out is wider than reading: whatever calls itself thinking or reasoning goes, also in shapes no CLI prints today.
package thoughts

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
)

// Piece is a part of the thinking. Start: a new thought begins with it; End: the thought is complete. Whole: it is a
// thought by itself, not a piece of the one that is being written (More: its next part follows). Gap: something before
// it was lost. Hidden: the model thought, but the CLI gave no text for it.
//
// Answer (KIN-420): the piece is not thinking but the text the CLI answers with, read while it is written so that a chat
// turn's answer is shown live; Start, End and Whole mean the same for its blocks. It is never cut out of the output: the
// complete text stays there, only the stream events that repeat it in pieces go.
type Piece struct {
	Text   string `json:"x,omitempty"`
	Start  bool   `json:"s,omitempty"`
	End    bool   `json:"e,omitempty"`
	Whole  bool   `json:"w,omitempty"`
	More   bool   `json:"m,omitempty"`
	Gap    bool   `json:"g,omitempty"`
	Hidden bool   `json:"h,omitempty"`
	Answer bool   `json:"a,omitempty"`
}

type block struct {
	Type     string `json:"type"`
	Thinking string `json:"thinking"`
	Text     string `json:"text"`
}

// answers marks a line that may hold answer text Read takes beside the thinking: Codex's agent messages (Claude's text
// comes in stream events, which are marked anyway).
var answers = []byte(`"agent_message"`)

func (b block) isThinking() bool { return b.Type == "thinking" || b.Type == "redacted_thinking" }

type line struct {
	Type    string  `json:"type"`
	Parent  *string `json:"parent_tool_use_id"`
	Message *struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Event *struct {
		Type  string `json:"type"`
		Delta block  `json:"delta"`
	} `json:"event"`
	Item *block `json:"item"`
}

// NotStored stands for thinking that was quoted in something else (a tool that printed a CLI's session file).
const NotStored = "[not stored]"

var (
	marks = [][]byte{[]byte("thinking"), []byte("reasoning"), []byte("stream_event"), []byte("summary_text")}
	// prefix is what may stand before a line's JSON: a byte order mark, terminal sequences.
	prefix = regexp.MustCompile(`^(?:\x{FEFF}|\x1b\[[0-9;?]*[A-Za-z]|\s)+`)
	// quoted finds thinking in the text of a session file of Claude Code or Codex.
	quoted = regexp.MustCompile(`("thinking"\s*:\s*"|"type"\s*:\s*"summary_text"\s*,\s*"text"\s*:\s*")(?:[^"\\]|\\.)+`)
)

func marked(b []byte) bool {
	for _, m := range marks {
		if bytes.Contains(b, m) {
			return true
		}
	}
	return false
}

// names reports a type that is thinking by its name: thinking_delta, agent_reasoning, item.reasoning.delta, …
func names(typ any) bool {
	t, _ := typ.(string)
	return strings.Contains(t, "thinking") || strings.Contains(t, "reasoning")
}

// Strip returns the line of a CLI's output without its thinking: unchanged, rewritten, or nil when nothing else is in it.
// A line that looks like thinking but cannot be read (cut off when the CLI was killed) is dropped: never kept unsure.
func Strip(b []byte) []byte {
	if !marked(b) && !cutThinking(b) {
		return b
	}
	text := prefix.ReplaceAll(b, nil)
	if len(text) == 0 || text[0] != '{' && text[0] != '[' {
		if cutThinking(text) {
			return nil
		}
		return b // no JSON: not a CLI's event
	}
	dec := json.NewDecoder(bytes.NewReader(text))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil || !atEnd(dec) {
		if marked(text) {
			return nil
		}
		return b
	}
	if top, ok := v.(map[string]any); ok && (top["type"] == "stream_event" || names(top["type"]) || names(top["subtype"])) {
		return nil // partial messages repeat what comes complete; thinking_tokens is a running count
	}
	s := scrubber{}
	v = s.value(v)
	if !s.changed {
		return b
	}
	if top, _ := v.(map[string]any); s.hollow && top["error"] == nil { // an error's message stays
		return nil
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false) // as the CLI wrote it
	if enc.Encode(v) != nil {
		return nil
	}
	return out.Bytes()
}

func atEnd(dec *json.Decoder) bool {
	_, err := dec.Token()
	return err == io.EOF //nolint:errorlint // Token returns io.EOF itself
}

// scrubber takes the thinking out of a decoded line.
type scrubber struct {
	changed bool
	hollow  bool // the thinking was all there was to say: the rest is only its frame
}

func (s *scrubber) value(v any) any {
	switch v := v.(type) {
	case map[string]any:
		s.object(v)
	case []any:
		return s.list(v)
	case string:
		if quoted.MatchString(v) {
			s.changed = true
			return quoted.ReplaceAllString(v, "${1}"+NotStored)
		}
	}
	return v
}

func isThinking(v any) bool {
	m, ok := v.(map[string]any)
	return ok && names(m["type"])
}

func (s *scrubber) object(m map[string]any) {
	for k, v := range m {
		if k == "input" && m["type"] == "tool_use" {
			continue // what the agent passes to a tool is its work, whatever it calls it
		}
		_, text := v.(string)
		if isThinking(v) || text && v != "" && (k == "thinking" || strings.HasPrefix(k, "reasoning")) {
			delete(m, k)
			s.changed, s.hollow = true, s.hollow || !text
			continue
		}
		m[k] = s.value(v)
	}
}

func (s *scrubber) list(l []any) any {
	out := make([]any, 0, len(l))
	for _, v := range l {
		if !isThinking(v) {
			out = append(out, s.value(v))
		}
	}
	if len(out) < len(l) {
		s.changed = true
		s.hollow = s.hollow || len(out) == 0
	}
	return out
}

// StripOutput is Strip for a chunk of recorded output: lines, perhaps with the first and the last one cut. Best effort
// for output whose runner did not cut the thinking out itself: of a thinking message longer than a chunk only the
// beginning and the end are found.
func StripOutput(s string) string {
	var out strings.Builder
	for l := range strings.Lines(s) {
		b := []byte(l)
		if text := bytes.TrimSpace(b); len(text) > 0 && text[0] == '{' && !json.Valid(text) && !cutThinking(text) {
			out.Write(b) // the beginning of something else
			continue
		}
		out.Write(Strip(b))
	}
	return out.String()
}

// cutThinking recognises the beginning or the end of a thinking message that was cut in two.
func cutThinking(b []byte) bool {
	has := func(s string) bool { return bytes.Contains(b, []byte(s)) }
	if len(b) == 0 || b[0] != '{' {
		return has(`","signature":"`)
	}
	return bytes.HasPrefix(b, []byte(`{"type":"stream_event"`)) ||
		(bytes.HasPrefix(b, []byte(`{"type":"assistant"`)) || bytes.HasPrefix(b, []byte(`{"type":"item.`))) &&
			(has(`{"type":"thinking"`) || has(`"type":"reasoning"`))
}

// Reader reads one run's thinking. The zero value is ready.
type Reader struct {
	streamed  bool // the current block's text came in pieces: its complete form repeats it
	answering bool // a text block of the answer is being written
}

// Read returns the line without its thinking (see Strip) and the thinking in it.
func (r *Reader) Read(b []byte) (kept []byte, ps []Piece) {
	kept = Strip(b)
	var l line
	if !marked(b) && !bytes.Contains(b, answers) || json.Unmarshal(b, &l) != nil {
		return kept, nil
	}
	switch {
	case l.Type == "stream_event" && l.Event != nil:
		if l.Parent == nil {
			if ps := r.answer(l.Event.Type, l.Event.Delta); ps != nil {
				return kept, ps
			}
		}
		return kept, r.event(l.Event.Type, l.Event.Delta)
	case l.Type == "assistant" && l.Message != nil:
		return kept, r.message(l)
	case l.Type == "item.completed" && l.Item != nil && l.Item.Type == "reasoning":
		return kept, whole(l.Item.Text)
	case l.Type == "item.completed" && l.Item != nil && l.Item.Type == "agent_message" && strings.TrimSpace(l.Item.Text) != "":
		return kept, []Piece{{Text: l.Item.Text, Whole: true, Answer: true}}
	}
	return kept, nil
}

// answer reads the main agent's text as it is written (KIN-420): a block ends at its stop or when the next one starts.
func (r *Reader) answer(kind string, delta block) []Piece {
	switch {
	case kind == "content_block_delta" && delta.Type == "text_delta" && delta.Text != "":
		p := Piece{Text: delta.Text, Start: !r.answering, Answer: true}
		r.answering = true
		return []Piece{p}
	case (kind == "content_block_stop" || kind == "content_block_start" || kind == "message_stop") && r.answering:
		r.answering = false
		if kind == "content_block_start" {
			r.streamed = false
		}
		return []Piece{{End: true, Answer: true}}
	}
	return nil
}

func (r *Reader) event(kind string, delta block) []Piece {
	switch kind {
	case "content_block_start":
		r.streamed = false
	case "content_block_delta":
		if delta.Type == "thinking_delta" && delta.Thinking != "" {
			p := Piece{Text: delta.Thinking, Start: !r.streamed}
			r.streamed = true
			return []Piece{p}
		}
	}
	return nil
}

func (r *Reader) message(l line) []Piece {
	var blocks []block
	if json.Unmarshal(l.Message.Content, &blocks) != nil {
		return nil
	}
	var ps []Piece
	for _, b := range blocks {
		switch {
		case !b.isThinking():
		case l.Parent == nil && r.streamed: // a subagent's blocks never come in pieces
			r.streamed = false
			ps = append(ps, Piece{End: true})
		default:
			ps = append(ps, whole(b.Thinking)...)
		}
	}
	return ps
}

func whole(text string) []Piece {
	if strings.TrimSpace(text) == "" {
		return []Piece{{Hidden: true}}
	}
	return []Piece{{Text: text, Whole: true}}
}

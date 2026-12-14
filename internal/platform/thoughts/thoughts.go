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
package thoughts

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Piece is a part of the thinking. Start: a new thought begins with it. Hidden: the model thought, but the CLI gave no
// text for it.
type Piece struct {
	Text   string `json:"x,omitempty"`
	Start  bool   `json:"s,omitempty"`
	Hidden bool   `json:"h,omitempty"`
}

type block struct {
	Type     string `json:"type"`
	Thinking string `json:"thinking"`
	Text     string `json:"text"`
}

func (b block) isThinking() bool { return b.Type == "thinking" || b.Type == "redacted_thinking" }

type line struct {
	Type    string          `json:"type"`
	Subtype string          `json:"subtype"`
	Parent  *string         `json:"parent_tool_use_id"`
	Error   json.RawMessage `json:"error"`
	Message *struct {
		Content []json.RawMessage `json:"content"`
	} `json:"message"`
	Event *struct {
		Type  string `json:"type"`
		Delta block  `json:"delta"`
	} `json:"event"`
	Item *block `json:"item"`
}

var marks = [][]byte{[]byte("thinking"), []byte("reasoning"), []byte("stream_event")}

func marked(b []byte) bool {
	for _, m := range marks {
		if bytes.Contains(b, m) {
			return true
		}
	}
	return false
}

// Strip returns the line of a CLI's output without its thinking: unchanged, rewritten, or nil when nothing else is in it.
// A line that looks like thinking but cannot be read (cut off when the CLI was killed) is dropped: never kept unsure.
func Strip(b []byte) []byte {
	kept, _, _ := split(b)
	return kept
}

// StripOutput is Strip for a chunk of recorded output: lines, perhaps with the first and the last one cut. Best effort
// for output whose runner did not cut the thinking out itself: of a thinking message longer than a chunk only the
// beginning is found.
func StripOutput(s string) string {
	if !marked([]byte(s)) {
		return s
	}
	var out strings.Builder
	for l := range strings.Lines(s) {
		b := []byte(l)
		if !json.Valid(b) {
			if !strings.HasPrefix(l, `{"type":"assistant"`) && !strings.HasPrefix(l, `{"type":"item.`) ||
				!strings.Contains(l, `{"type":"thinking"`) && !strings.Contains(l, `"type":"reasoning"`) {
				out.WriteString(l)
			}
			continue
		}
		out.Write(Strip(b))
	}
	return out.String()
}

// split is Strip and the line as read (ok false: not a line that concerns thinking).
func split(b []byte) (kept []byte, l line, ok bool) {
	text := bytes.TrimSpace(b)
	if len(text) == 0 || text[0] != '{' || !marked(text) {
		return b, l, false
	}
	if json.Unmarshal(text, &l) != nil {
		return nil, line{}, false
	}
	switch l.Type {
	case "stream_event": // partial messages: the complete ones follow
		return nil, l, true
	case "system":
		if l.Subtype == "thinking_tokens" { // a running count, several a second
			return nil, l, true
		}
		return b, l, false
	case "assistant":
		kept, ok = stripMessage(b, l)
		return kept, l, ok
	case "item.started", "item.updated", "item.completed":
		if l.Item != nil && l.Item.Type == "reasoning" {
			return nil, l, true
		}
		return b, l, false
	case "user", "result":
		return b, l, false
	}
	// A type this package does not know: kept unless it carries a block of thinking.
	compact := bytes.ReplaceAll(text, []byte(" "), nil)
	for _, m := range []string{`"type":"thinking`, `"type":"redacted_thinking`, `"type":"reasoning`, `"thinking":"`} {
		if bytes.Contains(compact, []byte(m)) {
			return nil, line{}, false
		}
	}
	return b, l, false
}

// stripMessage rewrites an assistant message without its thinking blocks; ok reports that it had some.
func stripMessage(b []byte, l line) (kept []byte, ok bool) {
	if l.Message == nil {
		return b, false
	}
	rest := make([]json.RawMessage, 0, len(l.Message.Content))
	for _, c := range l.Message.Content {
		if bl, read := readBlock(c); read && !bl.isThinking() {
			rest = append(rest, c)
		}
	}
	if len(rest) == len(l.Message.Content) {
		return b, false
	}
	if len(rest) == 0 && len(l.Error) == 0 {
		return nil, true
	}
	var top, msg map[string]json.RawMessage
	if json.Unmarshal(b, &top) != nil || json.Unmarshal(top["message"], &msg) != nil {
		return nil, true
	}
	var err error
	if msg["content"], err = encode(rest); err != nil {
		return nil, true
	}
	if top["message"], err = encode(msg); err != nil {
		return nil, true
	}
	out, err := encode(top)
	if err != nil {
		return nil, true
	}
	return append(out, '\n'), true
}

func readBlock(b []byte) (block, bool) {
	var bl block
	err := json.Unmarshal(b, &bl)
	return bl, err == nil
}

// encode is json.Marshal that leaves <, > and & as the CLI wrote them.
func encode(v any) ([]byte, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

// Reader reads one run's thinking. The zero value is ready.
type Reader struct {
	streamed bool // the current block's text came in pieces: its complete form repeats it
}

// Read returns the line without its thinking (see Strip) and the thinking in it.
func (r *Reader) Read(b []byte) (kept []byte, ps []Piece) {
	kept, l, ok := split(b)
	if !ok {
		return kept, nil
	}
	switch {
	case l.Event != nil:
		return kept, r.event(l.Event.Type, l.Event.Delta)
	case l.Message != nil:
		return kept, r.message(l)
	case l.Item != nil && l.Type == "item.completed":
		return kept, whole(l.Item.Text)
	}
	return kept, nil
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
	var ps []Piece
	for _, c := range l.Message.Content {
		b, read := readBlock(c)
		if !read || !b.isThinking() {
			continue
		}
		if l.Parent == nil && r.streamed { // a subagent's blocks never come in pieces
			r.streamed = false
			continue
		}
		ps = append(ps, whole(b.Thinking)...)
	}
	return ps
}

func whole(text string) []Piece {
	if len(bytes.TrimSpace([]byte(text))) == 0 {
		return []Piece{{Hidden: true}}
	}
	return []Piece{{Text: text, Start: true}}
}

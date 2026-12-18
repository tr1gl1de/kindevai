package domain

import (
	"cmp"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Tool calls of a chat turn or an attempt (KIN-497): what the agent did on its way to an answer, as an IDE's agent panel
// shows it — the tool, what it was given, what it gave back, how it ended and how long it took. They are read from the
// attempt's durable execution.agent events (tool_use, tool_result), which the runner masked and bounded and the Control
// Plane masked again; everything in them is untrusted text, shown as text only.

// ToolStatus is how a call ended: running while its turn runs and no result came, unknown once the turn ended without one.
type ToolStatus string

const (
	ToolRunning ToolStatus = "running"
	ToolDone    ToolStatus = "done"
	ToolFailed  ToolStatus = "failed"
	ToolUnknown ToolStatus = ""
)

// Bounds of the tool calls one turn shows.
const (
	// MaxTurnToolCalls is how many of a turn's newest calls are shown; the older ones are left out (Earlier).
	MaxTurnToolCalls = 30
	// MaxToolEventsRead is how many of an attempt's newest tool events are read to find them (a call and its result).
	MaxToolEventsRead  = 2 * MaxTurnToolCalls
	MaxToolCallInput   = 1 << 10
	MaxToolCallOutput  = 2 << 10
	MaxToolCallSummary = 160
	maxToolName        = 128
)

// ToolEvent is a recorded tool_use (Result false) or tool_result of an attempt, at the runner's time.
type ToolEvent struct {
	// Seq is the event's place in the attempt's log (the runner's attempt sequence): strictly rising, whatever the clocks.
	Seq    int64
	Result bool
	ID     string
	Tool   string
	Input  string
	Output string
	Failed bool
	At     time.Time
}

// ToolCall is a call with what is known of its result. Summary is the most telling part of Input (a command, a path),
// one line. Ended: a result came, so Duration is known.
type ToolCall struct {
	ID       string
	Tool     string
	Summary  string
	Input    string
	Output   string
	Status   ToolStatus
	At       time.Time
	Ended    bool
	Duration time.Duration
	// Seq and EndSeq are the log places of the call and of its result (0: none yet); the live cursor runs over them.
	Seq, EndSeq int64
}

// changed is the log place of the call's newest event.
func (c ToolCall) changed() int64 { return max(c.Seq, c.EndSeq) }

// ToolCalls are a turn's calls, oldest first. Earlier: older calls were left out.
type ToolCalls struct {
	Calls   []ToolCall
	Earlier bool
}

// PairToolCalls makes calls of the events (in the order they were sent): a result belongs to the latest call with its
// id that has none yet; a result whose call is not among the events is left out. running: the turn still runs, so a
// call without a result is running (otherwise its end is unknown). Keeps the newest MaxTurnToolCalls.
func PairToolCalls(evs []ToolEvent, running bool) ToolCalls {
	var calls []ToolCall
	open := map[string]int{} // a call's id → its index while it has no result
	for _, e := range evs {
		if !e.Result {
			c := ToolCall{ID: e.ID, Tool: cleanToolText(e.Tool, maxToolName, false), Input: cleanToolText(e.Input, MaxToolCallInput, true),
				Summary: toolSummary(e.Input), At: e.At, Status: ToolUnknown, Seq: e.Seq}
			if running {
				c.Status = ToolRunning
			}
			if e.ID != "" {
				open[e.ID] = len(calls)
			}
			calls = append(calls, c)
			continue
		}
		i, ok := open[e.ID]
		if !ok || e.ID == "" {
			continue
		}
		delete(open, e.ID)
		c := &calls[i]
		c.EndSeq = e.Seq
		c.Output, c.Ended, c.Duration, c.Status = cleanToolText(e.Output, MaxToolCallOutput, true), true, max(0, e.At.Sub(c.At)), ToolDone
		if e.Failed {
			c.Status = ToolFailed
		}
	}
	out := ToolCalls{Calls: calls}
	if n := len(calls); n > MaxTurnToolCalls {
		out.Calls, out.Earlier = calls[n-MaxTurnToolCalls:], true
	}
	return out
}

// cleanToolText bounds untrusted text and leaves out control characters (lines: but for new lines and tabs) and format
// characters (bidi overrides and isolates, zero-width ones: a command must read as what it is).
func cleanToolText(s string, n int, lines bool) string {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || unicode.IsControl(r) && (!lines || r != '\n' && r != '\t') {
			return -1
		}
		return r
	}, s)
	if len(s) > n {
		s = cutUTF8(s, n) + "…"
	}
	return s
}

// summaryKeys are the arguments that tell most about a call, in that order.
var summaryKeys = []string{"command", "file_path", "notebook_path", "pattern", "path", "url", "query", "skill", "description", "prompt"}

// cutSummaryArg finds an argument in an input the runner cut off (no longer valid JSON).
var cutSummaryArg = regexp.MustCompile(`"(` + strings.Join(summaryKeys, "|") + `)"\s*:\s*"((?:[^"\\]|\\.)*)`)

// toolSummary is the most telling argument of a call's input, one line: a JSON object's (or its list's first object's)
// argument, the argument in an input cut off, or the first line of a plain input (a Codex command).
func toolSummary(input string) string {
	s := strings.TrimSpace(input)
	var v any
	switch {
	case s == "":
		return ""
	case json.Unmarshal([]byte(s), &v) == nil:
		if l, ok := v.([]any); ok && len(l) > 0 {
			v = l[0]
		}
		m, _ := v.(map[string]any)
		for _, k := range summaryKeys {
			if x, ok := m[k].(string); ok && strings.TrimSpace(x) != "" {
				return toolLine(x)
			}
		}
		return ""
	case s[0] == '{' || s[0] == '[':
		best := ""
		rank := len(summaryKeys)
		for _, m := range cutSummaryArg.FindAllStringSubmatch(s, -1) {
			for i, k := range summaryKeys {
				if k == m[1] && i < rank {
					var x string
					if json.Unmarshal([]byte(`"`+m[2]+`"`), &x) != nil {
						x = m[2]
					}
					best, rank = x, i
				}
			}
		}
		return toolLine(best)
	}
	first, _, _ := strings.Cut(s, "\n")
	return toolLine(first)
}

func toolLine(s string) string {
	return cleanToolText(strings.Join(strings.Fields(s), " "), MaxToolCallSummary, false)
}

// MaxLiveToolBytes caps the text of the tool calls one live read returns (KIN-540).
const MaxLiveToolBytes = 32 << 10

// ToolCursor is the result of a live read of tool calls.
type ToolCursor struct {
	// Next is what to ask on with: every event up to it has been returned.
	Next int64
	// Capped: more is waiting, cut by the byte cap; the next read has them (the calls come oldest first, none is skipped).
	Capped bool
}

// Since is the calls a live reader has not seen (KIN-540; the task chat now, the orchestrator run's chat the same way).
// after is the log place (Seq) of the last event the reader got (0: from the start). A call is returned when its call or
// its result came after it, so a call that never ends is sent once and again only when it ends. Calls are picked in the order
// of their newest event (and shown in the order they began), as many as fit maxBytes of text (at least one); the rest is left for the next read (Capped), so
// a reader that slept catches up over several reads without a gap. Earlier is set when the window of calls kept no
// longer reaches back to the cursor: older calls were lost for good. The cursor is a log place, not a clock reading, so
// equal, coarse or out-of-order timestamps lose nothing.
func (c ToolCalls) Since(after int64, maxBytes int) (ToolCalls, ToolCursor) {
	var fresh []ToolCall
	for _, x := range c.Calls {
		if x.changed() > after {
			fresh = append(fresh, x)
		}
	}
	slices.SortStableFunc(fresh, func(a, b ToolCall) int { return cmp.Compare(a.changed(), b.changed()) })
	cur := ToolCursor{Next: after}
	if len(fresh) == 0 {
		return ToolCalls{}, cur
	}
	size, n := 0, 0
	for n < len(fresh) {
		x := fresh[n]
		w := len(x.ID) + len(x.Tool) + len(x.Summary) + len(x.Input) + len(x.Output) + 64
		if size+w > maxBytes && n > 0 {
			break
		}
		size += w
		n++
	}
	cur.Capped = n < len(fresh)
	cur.Next = fresh[n-1].changed()
	out := ToolCalls{Calls: fresh[:n:n]}
	slices.SortStableFunc(out.Calls, func(a, b ToolCall) int { return cmp.Compare(a.Seq, b.Seq) }) // shown in the order they began
	out.Earlier = c.Earlier && len(c.Calls) > 0 && after+1 < c.Calls[0].Seq
	return out, cur
}

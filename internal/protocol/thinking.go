package protocol

import (
	"fmt"
	"unicode/utf8"
)

// Live thinking of a running attempt's AI CLI (KIN-371, KB KIN-A-18). It is shown to people who watch the attempt and
// kept nowhere: the runner sends runner.thinking outside the event spool, best effort (never re-sent, dropped when the
// link is slow or events are waiting), and only when runner.authorized granted GrantThinking; the Control Plane holds a
// small window of it in memory until the attempt ends.
const (
	TypeThinking  = "runner.thinking" // runner → server: Thinking
	GrantThinking = "thinking"

	// MaxThinkingText bounds Thinking.Text (bytes).
	MaxThinkingText = 4 << 10
	// ThinkingKeepaliveSeconds is how often a runner repeats a running attempt without new text, so that the Control
	// Plane keeps its window; one not heard of for ThinkingTTLSeconds is deleted.
	ThinkingKeepaliveSeconds = 30
	ThinkingTTLSeconds       = 100
)

// Thinking is the next part of an attempt's thinking: masked by the runner like its output, untrusted. An empty one says
// that the runner watches the attempt. Hidden: the model thought, but its CLI gave no text.
type Thinking struct {
	Step   string `json:"step"`
	Fence  int64  `json:"fence"`
	Text   string `json:"text,omitempty"`
	Hidden bool   `json:"hidden,omitempty"`
}

// Validate checks the fields and the size.
func (t Thinking) Validate() error {
	if err := checkID("step", t.Step); err != nil {
		return err
	}
	if t.Fence < 1 {
		return fmt.Errorf("%w: fence", ErrChannelField)
	}
	if len(t.Text) > MaxThinkingText || !utf8.ValidString(t.Text) {
		return fmt.Errorf("%w: thinking text", ErrChannelField)
	}
	return nil
}

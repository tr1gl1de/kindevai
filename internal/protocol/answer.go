package protocol

import (
	"fmt"
	"unicode/utf8"
)

// A chat turn's answer while it is written (KIN-420, KB KIN-A-18). It is shown to the people who may read the task and
// kept nowhere: the runner sends runner.answer outside the event spool, best effort like runner.thinking (never re-sent,
// dropped when the link is slow or events are waiting), and only when runner.authorized granted GrantAnswer; the Control
// Plane holds a small window of it in memory while the turn runs. The answer the task chat keeps is the one
// execution.completed reports under the turn's fence. An orchestrator run's
// answer (KIN-700) comes the same way. The grant is apart from GrantThinking: an installation may show
// answers without showing what the model thinks.
const (
	TypeAnswer  = "runner.answer" // runner → server: Answer
	GrantAnswer = "answer"

	// MaxAnswerText bounds Answer.Text (bytes).
	MaxAnswerText = 4 << 10
)

// Answer is the next part of a chat turn's answer: masked by the runner like its output, untrusted. An empty one says
// that the runner runs the turn (sent at its start and every ThinkingKeepaliveSeconds without new text).
type Answer struct {
	Step  string `json:"step"`
	Fence int64  `json:"fence"`
	Text  string `json:"text,omitempty"`
}

// Validate checks the fields and the size.
func (a Answer) Validate() error {
	if err := checkID("step", a.Step); err != nil {
		return err
	}
	if a.Fence < 1 {
		return fmt.Errorf("%w: fence", ErrChannelField)
	}
	if len(a.Text) > MaxAnswerText || !utf8.ValidString(a.Text) {
		return fmt.Errorf("%w: answer text", ErrChannelField)
	}
	return nil
}

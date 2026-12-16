package protocol

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// KIN-420: a runner.thinking message carries a chat turn's streamed answer beside its thinking; both are bounded and the
// largest one still fits a message even when every byte escapes.
func TestThinkingAnswerIsBoundedAndFitsAMessage(t *testing.T) {
	t.Parallel()
	ok := Thinking{Step: "chat-1", Fence: 1, Text: strings.Repeat("\x01", MaxThinkingText), Answer: strings.Repeat("\x01", MaxAnswerText)}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(Envelope{Type: TypeThinking, Payload: mustJSON(t, ok)})
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > MaxMessageBytes {
		t.Fatalf("a maximal message is %d bytes > %d", len(b), MaxMessageBytes)
	}
	for _, bad := range []Thinking{
		{Step: "chat-1", Fence: 1, Answer: strings.Repeat("a", MaxAnswerText+1)},
		{Step: "chat-1", Fence: 1, Answer: "\xff"},
	} {
		if err := bad.Validate(); !errors.Is(err, ErrChannelField) {
			t.Fatalf("%q: %v", bad.Answer[:min(8, len(bad.Answer))], err)
		}
	}
}

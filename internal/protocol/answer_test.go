package protocol

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// KIN-420: runner.answer is bounded and the largest one still fits a message even when every byte escapes.
func TestAnswerIsBoundedAndFitsAMessage(t *testing.T) {
	t.Parallel()
	ok := Answer{Step: "chat-1", Fence: 1, Text: strings.Repeat("\x01", MaxAnswerText)}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(Envelope{Type: TypeAnswer, Payload: mustJSON(t, ok)})
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > MaxMessageBytes {
		t.Fatalf("a maximal message is %d bytes > %d", len(b), MaxMessageBytes)
	}
	for _, bad := range []Answer{
		{Step: "chat-1", Fence: 1, Text: strings.Repeat("a", MaxAnswerText+1)},
		{Step: "chat-1", Fence: 1, Text: "\xff"},
		{Step: "chat-1", Fence: 0},
		{Step: "", Fence: 1},
	} {
		if err := bad.Validate(); !errors.Is(err, ErrChannelField) {
			t.Fatalf("%+v: %v", bad.Fence, err)
		}
	}
}

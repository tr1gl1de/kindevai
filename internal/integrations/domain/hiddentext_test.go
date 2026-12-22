package domain

import (
	"strings"
	"testing"
)

// KIN-620: a tracker action is cleaned by the one set before it is stored and before its key is hashed.
func TestTrackerActionTextsAreCleanedBeforeStoringAndHashing(t *testing.T) {
	t.Parallel()
	hidden := "\U000E0070\u3164\u2800\ufe0f\u200b"
	parse := func(text string) TrackerAction {
		t.Helper()
		as, err := ParseTrackerActions([]byte(`{"version":1,"actions":[{"kind":"comment","issue":"KIN-1","text":"`+text+`"}]}`), "KIN")
		if err != nil || len(as) != 1 || as[0].Rejected != "" {
			t.Fatal(as, err)
		}
		return as[0]
	}
	dirty, plain := parse("Done"+hidden+" now"), parse("Done now")
	if dirty.Text != "Done now" || dirty.Key("t") != plain.Key("t") {
		t.Errorf("text %+q", dirty.Text)
	}
	// An action stored before this is cleaned when its note is written.
	note := TrackerNote(TrackerAction{Kind: TrackerComment, Text: "Done" + hidden + " now"}, "t", "", "")
	if !strings.Contains(note, "\nDone now\n") {
		t.Errorf("note %+q", note)
	}
	if got := OneLine("In\u3164 progress\U000E0070"); got != "In progress" {
		t.Errorf("OneLine %+q", got)
	}
}

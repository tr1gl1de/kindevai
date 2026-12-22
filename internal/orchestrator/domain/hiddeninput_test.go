package domain

import (
	"testing"
	"time"
)

// KIN-620: what a person types or pastes into the project chat is cleaned where it enters.
func TestAUsersMessageIsCleaned(t *testing.T) {
	t.Parallel()
	m, err := NewUserMessage("m", Session{}, "u", " Fix\U000E0070\u3164 it\u200b ", time.Now())
	if err != nil || m.Text != "Fix it" {
		t.Errorf("%+q %v", m.Text, err)
	}
	if _, err := NewUserMessage("m", Session{}, "u", "\u200b\u3164", time.Now()); err == nil {
		t.Error("an empty message passes")
	}
}

package pty

import "testing"

func TestSessionIDParsesAfterTheCommandName(t *testing.T) {
	t.Parallel()
	sid, ok := sessionID([]byte("1234 (a ) b) S 1 1234 4321 34816 1234 4194560"))
	if !ok || sid != 4321 {
		t.Fatalf("%d %v", sid, ok)
	}
	if _, ok := sessionID([]byte("1 (init) S")); ok {
		t.Fatal("short stat parsed")
	}
}

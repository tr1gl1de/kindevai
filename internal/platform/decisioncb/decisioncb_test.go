package decisioncb_test

import (
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/decisioncb"
)

var key = []byte("0123456789abcdef0123456789abcdef")

const decisionID = "ABCDEFGHIJKLMNOPQRSTUVWXYZ" // rand.Text(): 26 base32 characters

func TestACallbackIsSignedBoundAndFitsTelegram(t *testing.T) {
	t.Parallel()
	data, err := decisioncb.Sign(key, decisionID, 5, "very-long-option-id-of-32-chars_", 123456789012, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if len(data) > decisioncb.MaxBytes || !decisioncb.Is(data) {
		t.Fatalf("data %q: %d bytes", data, len(data))
	}
	c, err := decisioncb.Parse(data)
	if err != nil || c.DecisionID != decisionID || c.Option != 5 {
		t.Fatalf("parse = %+v, %v", c, err)
	}
	if !c.Verify(key, "very-long-option-id-of-32-chars_", 123456789012, "u1") {
		t.Fatal("the recipient's own press must verify")
	}
}

func TestACallbackIsRefusedForAnyoneOrAnythingElse(t *testing.T) {
	t.Parallel()
	data, err := decisioncb.Sign(key, decisionID, 1, "b", 42, "u1")
	if err != nil {
		t.Fatal(err)
	}
	c, err := decisioncb.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if c.Verify(key, "b", 43, "u1") {
		t.Error("another Telegram user's press verified")
	}
	if c.Verify(key, "b", 42, "u2") {
		t.Error("verified for another platform user (the Telegram account was relinked)")
	}
	if c.Verify(key, "a", 42, "u1") {
		t.Error("another option verified (the request's options changed)")
	}
	if c.Verify([]byte("another key of thirty-two bytes!"), "b", 42, "u1") {
		t.Error("verified with another server key")
	}
	if c.Verify(nil, "b", 42, "u1") {
		t.Error("verified without a key")
	}
	// Tampering: another index or decision under the same MAC.
	forged := strings.Replace(data, ":1:", ":0:", 1)
	if f, err := decisioncb.Parse(forged); err == nil && f.Verify(key, "b", 42, "u1") {
		t.Error("a forged option index verified")
	}
	other := strings.Replace(data, decisionID, "ZBCDEFGHIJKLMNOPQRSTUVWXYZ", 1)
	if f, err := decisioncb.Parse(other); err == nil && f.Verify(key, "b", 42, "u1") {
		t.Error("a forged decision id verified")
	}
}

func TestMalformedCallbacksDoNotParse(t *testing.T) {
	t.Parallel()
	for _, d := range []string{"", "dq:", "su:abc:y", "dq:" + decisionID + ":9:AAAAAAAAAAAAAAAAAAAAAA",
		"dq:" + decisionID + ":1:short", "dq:bad id:1:AAAAAAAAAAAAAAAAAAAAAA", "dq:" + decisionID + ":1",
		"dq:" + decisionID + ":x:AAAAAAAAAAAAAAAAAAAAAA", "dq:" + decisionID + ":1:AAAAAAAAAAAAAAAAAAAAAA:extra"} {
		if _, err := decisioncb.Parse(d); err == nil {
			t.Errorf("Parse(%q) succeeded", d)
		}
	}
	if _, err := decisioncb.Sign(key, "bad id", 0, "a", 1, "u1"); err == nil {
		t.Error("signed a malformed decision id")
	}
	if _, err := decisioncb.Sign(key, decisionID, 6, "a", 1, "u1"); err == nil {
		t.Error("signed an option index beyond six options")
	}
	if _, err := decisioncb.Sign(key, decisionID, 0, "a", 1, ""); err == nil {
		t.Error("signed without a recipient user")
	}
	if _, err := decisioncb.Sign(nil, decisionID, 0, "a", 1, "u1"); err == nil {
		t.Error("signed without a key")
	}
}

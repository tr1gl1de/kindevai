package protocol

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"testing"
)

// TestTerminalGrantTranscriptVector pins the canonical payload the Control Plane signs for a terminal session
// (KIN-138; v2 binds the runner's connection, KIN-139). Changing it breaks every deployed runner: bump
// TerminalGrantContext's version instead.
func TestTerminalGrantTranscriptVector(t *testing.T) {
	t.Parallel()
	got, err := TerminalGrantTranscript(TerminalGrantFields{RunnerID: "runner-1", Connection: "conn-1", Session: "sess-1",
		User: "user-1", ExpiresAt: 1795000000})
	if err != nil {
		t.Fatal(err)
	}
	if want := "kindevai-terminal-grant/2\nrunner-1\nconn-1\nsess-1\nuser-1\n1795000000"; string(got) != want {
		t.Fatalf("transcript %q, want %q", got, want)
	}
}

func TestTerminalGrantTranscriptRejectsAmbiguousFields(t *testing.T) {
	t.Parallel()
	ok := TerminalGrantFields{RunnerID: "r", Connection: "c", Session: "s", User: "u", ExpiresAt: 1}
	for name, f := range map[string]func(*TerminalGrantFields){
		"empty runner":    func(g *TerminalGrantFields) { g.RunnerID = "" },
		"empty conn":      func(g *TerminalGrantFields) { g.Connection = "" },
		"newline session": func(g *TerminalGrantFields) { g.Session = "s\nx" },
		"empty user":      func(g *TerminalGrantFields) { g.User = "" },
		"no expiry":       func(g *TerminalGrantFields) { g.ExpiresAt = 0 },
		"long session":    func(g *TerminalGrantFields) { g.Session = string(make([]byte, MaxIDLen+1)) },
	} {
		g := ok
		f(&g)
		if _, err := TerminalGrantTranscript(g); !errors.Is(err, ErrAuthField) {
			t.Errorf("%s: err %v", name, err)
		}
	}
}

func TestTerminalGrantSignAndVerify(t *testing.T) {
	t.Parallel()
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	f := TerminalGrantFields{RunnerID: "runner-1", Connection: "conn-1", Session: "sess-1", User: "user-1", ExpiresAt: 1795000000}
	g, err := SignTerminalGrant(priv, f)
	if err != nil {
		t.Fatal(err)
	}
	if g.User != "user-1" || g.ExpiresAt != 1795000000 {
		t.Fatalf("grant %+v", g)
	}
	if err := VerifyTerminalGrant(pub, "runner-1", "conn-1", "sess-1", g); err != nil {
		t.Fatalf("valid grant refused: %v", err)
	}
	for name, check := range map[string]func() error{
		"other runner":  func() error { return VerifyTerminalGrant(pub, "runner-2", "conn-1", "sess-1", g) },
		"other session": func() error { return VerifyTerminalGrant(pub, "runner-1", "conn-1", "sess-2", g) },
		// KIN-139: a grant signed for an earlier connection (the runner restarted or reconnected) is refused.
		"other connection": func() error { return VerifyTerminalGrant(pub, "runner-1", "conn-2", "sess-1", g) },
		"other user": func() error {
			h := g
			h.User = "user-2"
			return VerifyTerminalGrant(pub, "runner-1", "conn-1", "sess-1", h)
		},
		"later expiry": func() error {
			h := g
			h.ExpiresAt++
			return VerifyTerminalGrant(pub, "runner-1", "conn-1", "sess-1", h)
		},
		"garbage signature": func() error {
			h := g
			h.Signature = "!!"
			return VerifyTerminalGrant(pub, "runner-1", "conn-1", "sess-1", h)
		},
		"no key": func() error { return VerifyTerminalGrant(nil, "runner-1", "conn-1", "sess-1", g) },
		"other key": func() error {
			other, _, _ := ed25519.GenerateKey(nil)
			return VerifyTerminalGrant(other, "runner-1", "conn-1", "sess-1", g)
		},
	} {
		if err := check(); !errors.Is(err, ErrTerminalGrant) {
			t.Errorf("%s: err %v", name, err)
		}
	}
}

// The terminal key travels in runner.authorized as standard base64; ParseTerminalKey refuses anything else.
func TestParseTerminalKey(t *testing.T) {
	t.Parallel()
	pub, _, _ := ed25519.GenerateKey(nil)
	k, err := ParseTerminalKey(base64.StdEncoding.EncodeToString(pub))
	if err != nil || !k.Equal(pub) {
		t.Fatalf("key %v err %v", k, err)
	}
	for _, bad := range []string{"", "AAAA", "%%%"} {
		if _, err := ParseTerminalKey(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// Output bytes are not UTF-8 text: they travel base64-encoded and arrive unchanged.
func TestTerminalOutputCarriesRawBytes(t *testing.T) {
	t.Parallel()
	in := TerminalOutput{Session: "s", Offset: 3, Data: []byte{0xff, 0x00, 'a', 0x1b}}
	b, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var out TerminalOutput
	if err := json.Unmarshal(b, &out); err != nil || string(out.Data) != string(in.Data) || out.Offset != 3 {
		t.Fatalf("round trip %+v err %v (%s)", out, err, b)
	}
	if n := len(b); n > MaxMessageBytes {
		t.Fatalf("frame %d bytes", n)
	}
}

// A full output chunk still fits in one channel message after base64 and the envelope.
func TestTerminalChunkFitsAMessage(t *testing.T) {
	t.Parallel()
	b, err := json.Marshal(Envelope{Type: TypeTerminalOutput, Payload: mustJSON(t, TerminalOutput{Session: string(make([]byte, MaxIDLen)),
		Offset: 1 << 40, Data: make([]byte, TerminalChunk)})})
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > MaxMessageBytes/2 {
		t.Fatalf("a chunk takes %d bytes", len(b))
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

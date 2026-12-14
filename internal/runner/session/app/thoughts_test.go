package app

import (
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/thoughts"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

func TestThoughtsAreMaskedBoundedAndForgotten(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	th := &Thoughts{Now: func() time.Time { return now }}
	k := key{"s1", 2}
	add := th.begin(k, []string{"hunter2secret"})
	if m := th.Take(); len(m) != 1 || m[0] != (protocol.Thinking{Step: "s1", Fence: 2}) {
		t.Fatalf("a new attempt is announced: %+v", m)
	}
	if m := th.Take(); len(m) != 0 {
		t.Fatalf("nothing new: %+v", m)
	}
	add(thoughts.Piece{Text: "the token is hunter2", Start: true})
	add(thoughts.Piece{Text: "secret here\n"})
	add(thoughts.Piece{Text: "next\n", Start: true})
	m := th.Take()
	if len(m) != 1 || strings.Contains(m[0].Text, "hunter2") || !strings.Contains(m[0].Text, "here\n\n\nnext\n") {
		t.Fatalf("masked text: %+v", m)
	}
	now = now.Add(protocol.ThinkingKeepaliveSeconds * time.Second)
	if m := th.Take(); len(m) != 1 || m[0].Text != "" {
		t.Fatalf("keepalive: %+v", m)
	}
	for range 10_000 {
		add(thoughts.Piece{Text: strings.Repeat("мысль ", 50) + "\n"})
	}
	if n := len(th.runs[k].buf); n > maxPendingThoughts+64 {
		t.Fatalf("%d bytes wait for the link", n)
	}
	first := th.Take()
	if !strings.HasPrefix(first[0].Text, thoughtsGap) {
		t.Fatalf("the gap is not shown: %.40q", first[0].Text)
	}
	if err := first[0].Validate(); err != nil {
		t.Fatal(err)
	}
	th.end(k)
	add(thoughts.Piece{Text: "late\n"})
	if m := th.Take(); len(m) != 0 {
		t.Fatalf("after the end: %+v", m)
	}
}

func TestThoughtsTakeTurns(t *testing.T) {
	t.Parallel()
	th := &Thoughts{}
	for i := range int64(6) {
		th.begin(key{"s", i + 1}, nil)
	}
	a, b := th.Take(), th.Take()
	if len(a) != maxThoughtsTake || len(b) != 2 || b[0].Fence != 5 {
		t.Fatalf("%+v then %+v", a, b)
	}
	th.Announce()
	if len(th.Take()) == 0 {
		t.Fatal("a new link hears of the attempts again")
	}
	var none *Thoughts
	none.end(key{"s", 1})
	if none.Wanted() {
		t.Fatal("nil wants thinking")
	}
}

// A secret is masked however its thought arrives: in pieces with a pause, with another thought in between, in the parts
// of a frame, or with a part lost (then neither half is joined to what follows).
func TestThoughtsMaskSecretsThatArriveInPieces(t *testing.T) {
	t.Parallel()
	token := "ghp_" + strings.Repeat("a1B", 12)
	const known = "correct horse battery"
	all := func(ps ...thoughts.Piece) string {
		th := &Thoughts{}
		add := th.begin(key{"s", 1}, []string{known})
		for _, p := range ps {
			add(p)
		}
		var text string
		for _, m := range th.Take() {
			text += m.Text
		}
		return text
	}
	cut := len(token) / 2
	for name, text := range map[string]string{
		"interleaved": all(thoughts.Piece{Text: "main " + token[:cut], Start: true}, thoughts.Piece{Text: "sub", Whole: true},
			thoughts.Piece{Text: token[cut:] + " end"}, thoughts.Piece{End: true}),
		"parts": all(thoughts.Piece{Text: "x " + token[:cut], Whole: true, More: true}, thoughts.Piece{Text: token[cut:] + " end", Whole: true}),
		"key": all(thoughts.Piece{Text: "-----BEGIN PRIVATE KEY-----\nAAAABBBBCCCC\n", Start: true},
			thoughts.Piece{Text: "sub", Whole: true}, thoughts.Piece{Text: "DDDDEEEEFFFF\n-----END PRIVATE KEY-----\nend"}, thoughts.Piece{End: true}),
		"known": all(thoughts.Piece{Text: "x correct horse battery end", Start: true}, thoughts.Piece{End: true}),
	} {
		for _, secret := range []string{token[cut:], token[:cut], "DDDDEEEE", "AAAABBBB", "horse"} {
			if strings.Contains(text, secret) {
				t.Errorf("%s: %q shows %q", name, text, secret)
			}
		}
		if !strings.Contains(text, "end") {
			t.Errorf("%s: the rest is missing: %q", name, text)
		}
	}
	if text := all(thoughts.Piece{Text: "x correct horse ", Start: true}); text != "" {
		t.Errorf("an unfinished line was passed on: %q", text)
	}
	if text := all(thoughts.Piece{Text: "a", Start: true}, thoughts.Piece{Text: "b", Gap: true}, thoughts.Piece{End: true}); text != "a"+thoughtsGap+"b" {
		t.Errorf("a gap is not shown: %q", text)
	}
	long := all(thoughts.Piece{Text: strings.Repeat("x", maxWholeThought), Whole: true, More: true}, thoughts.Piece{Text: "y", Whole: true})
	if strings.Contains(long, "xx") || strings.Contains(long, "y") {
		t.Errorf("%d bytes of a thought that is too long", len(long))
	}
}

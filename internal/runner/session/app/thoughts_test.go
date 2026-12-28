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

// KIN-420: a chat turn's answer goes out apart from its thinking, masked like the output (also a secret cut in two by
// the stream), block by block, bounded; another attempt's answer text, and anything after the end, is not sent.
func TestChatAnswerIsMaskedBoundedAndOnlyAChatTurns(t *testing.T) {
	t.Parallel()
	token := "ghp_" + strings.Repeat("a1B", 12)
	th := &Thoughts{}
	chat, step := key{"chat-1", 3}, key{"s1", 1}
	add, other := th.beginChat(chat, []string{"hunter2secret"}), th.begin(step, nil)
	if as := th.TakeAnswers(); len(as) != 1 || as[0] != (protocol.Answer{Step: "chat-1", Fence: 3}) {
		t.Fatalf("a chat turn is announced, a step is not: %+v", as)
	}
	th.Take()
	add(thoughts.Piece{Text: "Thinking " + thoughtMarkerRunner + "\n", Start: true})
	add(thoughts.Piece{Answer: true, Start: true, Text: "The token " + token[:10]})
	add(thoughts.Piece{Answer: true, Text: token[10:] + " and hunter2secret.\nSecond"})
	add(thoughts.Piece{Answer: true, End: true})
	add(thoughts.Piece{Answer: true, Whole: true, Text: "Whole message"})
	other(thoughts.Piece{Answer: true, Start: true, Text: "not a chat turn\n"})
	var answer, text string
	for _, m := range th.TakeAnswers() {
		if m.Step != chat.step {
			t.Fatalf("a step's answer text was sent: %+v", m)
		}
		if err := m.Validate(); err != nil {
			t.Fatal(err)
		}
		answer += m.Text
	}
	for _, m := range th.Take() {
		text += m.Text
	}
	if strings.Contains(answer, token[10:]) || strings.Contains(answer, "hunter2") || strings.Contains(answer, thoughtMarkerRunner) {
		t.Fatalf("answer %q", answer)
	}
	if !strings.Contains(answer, "The token ") || !strings.HasSuffix(answer, "Second\n\nWhole message") {
		t.Fatalf("answer %q", answer)
	}
	if !strings.Contains(text, thoughtMarkerRunner) || strings.Contains(text, "token") {
		t.Fatalf("thinking %q", text)
	}
	for range 10_000 {
		add(thoughts.Piece{Answer: true, Text: strings.Repeat("ответ ", 50) + "\n"})
	}
	var n int
	for range 20 {
		for _, m := range th.TakeAnswers() {
			if err := m.Validate(); err != nil {
				t.Fatal(err)
			}
			n += len(m.Text)
		}
	}
	if n > maxPendingThoughts+64 {
		t.Fatalf("%d bytes of answer waited for the link", n)
	}
	th.end(chat)
	add(thoughts.Piece{Answer: true, Start: true, Text: "late\n"})
	if as := th.TakeAnswers(); len(as) != 0 {
		t.Fatalf("after the end: %+v", as)
	}
}

const thoughtMarkerRunner = "MARK-a11c"

// KIN-420: no message carries a secret or a piece of one: a 5 KiB answer that ends in a known secret, written in pieces
// with a pause long enough for the idle flush, and a line of more than 4 KiB without a blank.
func TestChatAnswerNeverCarriesAPieceOfASecret(t *testing.T) {
	t.Parallel()
	const known = "Zq8vK2mW9xR4tL7pN3sB"
	for name, answer := range map[string]string{
		"ends in a secret": strings.Repeat("word ", 1024) + "the password is " + known,
		"long line":        strings.Repeat("x", 4200) + known + strings.Repeat("y", 300),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			th := &Thoughts{}
			add := th.beginChat(key{"chat-1", 1}, []string{known})
			var sent []string
			takeAll := func() {
				for range 10 {
					for _, m := range th.TakeAnswers() {
						if err := m.Validate(); err != nil {
							t.Fatal(err)
						}
						if m.Text != "" {
							sent = append(sent, m.Text)
						}
					}
				}
			}
			cut := len(answer) - len(known)/2 // the secret's first half, then a pause, then the rest
			for i := 0; i < cut; i += 700 {
				add(thoughts.Piece{Answer: true, Start: i == 0, Text: answer[i:min(i+700, cut)]})
			}
			time.Sleep(answerIdle + 500*time.Millisecond)
			takeAll()
			add(thoughts.Piece{Answer: true, Text: answer[cut:]})
			add(thoughts.Piece{Answer: true, End: true})
			takeAll()
			all := strings.Join(sent, "")
			if !strings.Contains(all, "[") || len(all) < 4000 {
				t.Fatalf("the answer was not sent masked: %d bytes", len(all))
			}
			for _, m := range sent {
				for i := 0; i+6 <= len(known); i++ {
					if strings.Contains(m, known[i:i+6]) {
						t.Fatalf("a message carries %q of the secret: …%q", known[i:i+6], m[max(0, len(m)-80):])
					}
				}
			}
		})
	}
}

// KIN-700: an answer in one long line (the orchestrator's is JSON) goes out while it is written, not only at its end.
func TestAnswerInOneLineIsSentAsItGrows(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	th := &Thoughts{Now: func() time.Time { return now }}
	k := key{"orch-1", 1}
	add := th.beginChat(k, nil)
	defer th.end(k)
	taken := func() (s string) {
		for _, m := range th.TakeAnswers() {
			s += m.Text
		}
		return s
	}
	add(thoughts.Piece{Answer: true, Start: true, Text: `{"reply":"The first words of `})
	if got := taken(); got != "" {
		t.Fatalf("at once: %q", got)
	}
	now = now.Add(answerIdle)
	add(thoughts.Piece{Answer: true, Text: "a long answer"})
	if got := taken(); got != `{"reply":"The first words of ` {
		t.Fatalf("after a second: %q", got)
	}
	add(thoughts.Piece{Answer: true, End: true, Text: ` ends"}`})
	if got := taken(); got != `a long answer ends"}` {
		t.Fatalf("at the end: %q", got)
	}
}

package domain_test

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

// readReply feeds the parts and returns the text of the latest reply and whether it ended.
func readReply(parts ...string) (text string, ended bool) {
	var r domain.ReplyReader
	for _, s := range parts {
		for _, p := range r.Write(s) {
			if p.Start {
				text, ended = "", false
			}
			text += p.Text
			ended = ended || p.End
		}
	}
	return text, ended
}

// KIN-700: only the text of "reply" is read from the output while it is written.
func TestReplyReader(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, in, want string
		ended          bool
	}{
		{"complete", `{"reply":"Done.","actions":[{"type":"pause_task","taskId":"t1"}]}`, "Done.", true},
		{"cut in the text", `{"reply":"Half an ans`, "Half an ans", false},
		{"cut in an escape", `{"reply":"a\`, "a", false},
		{"cut in a unicode escape", `{"reply":"a\u04`, "a", false},
		{"cut between surrogates", `{"reply":"a\ud83d`, "a", false},
		{"escapes", `{"reply":"a\n\"b\"\t\\ \/ \u0416 \ud83d\ude00"}`, "a\n\"b\"\t\\ / Ж 😀", true},
		{"lone surrogates", `{"reply":"\ud83dx\ude00\ud83d\ud83d\ude00"}`, "\ufffdx\ufffd\ufffd😀", true},
		{"code fence", "```json\n{\n  \"reply\" : \"# Hi\\n```go\\nx\\n```\",\n  \"actions\": []\n}\n```", "# Hi\n```go\nx\n```", true},
		{"actions first", `{"actions":[{"type":"answer","text":"SECRET }],{ \" "}],"reply":"ok"}`, "ok", true},
		{"only actions", `{"actions":[{"type":"answer","reply":"no"}]}`, "", false},
		{"prose before", "I look at {x} first.\n\n{\"reply\":\"ok\"}", "ok", true},
		{"prose only", "Just words, \"reply\": \"no\"", "", false},
		{"object inside a line", `see {"reply":"no"}`, "", false},
		{"other keys", `{"note":"x","reply":"no"}`, "", false},
		{"nested reply", "{\"other\":\n{\"reply\":\"no\"}}", "", false},
		{"reply is no string", `{"reply":{"reply":"no"},"actions":[]}`, "", false},
		{"second reply key", `{"reply":"one","reply":"two"}`, "one", true},
		{"the later object counts", "{\"reply\":\"one\"}\n\n{\"reply\":\"two", "two", false},
		{"a lost part", "{\"reply\":\"one\n[…]\ntitle\",\"text\":\"no\"}]}", "one", true},
		{"a bad escape", `{"reply":"one\x two"}`, "one", true},
		{"a lost part in the actions", "{\"reply\":\"one\",\"actions\":[{\"title\":\"a\n[…]\n\",\"reply\":\"no\"}]}", "one", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got, ended := readReply(c.in); got != c.want || ended != c.ended {
				t.Fatalf("whole: %q %v", got, ended)
			}
			if got, ended := readReply(strings.Split(c.in, "")...); got != c.want || ended != c.ended {
				t.Fatalf("by character: %q %v", got, ended)
			}
		})
	}
}

// Whatever the reply and the actions say and wherever the output is cut, what is read is a beginning of the reply.
func FuzzReplyReaderReadsOnlyTheReply(f *testing.F) {
	f.Add("Hi \"there\"\n{\"reply\":\"x\"}", `x","reply":"ACTION`, 7, false)
	f.Add("Ж😀\\", "\n{\"reply\":\"no\"}", 30, true)
	f.Fuzz(func(t *testing.T, reply, title string, cut int, fenced bool) {
		raw, err := json.Marshal(map[string]any{"reply": reply, "actions": []any{map[string]string{"type": "create_task", "title": title}}})
		if err != nil {
			t.Skip()
		}
		// Marshal sorts the keys: the actions first. The contract's order is the other way round.
		body, _ := json.Marshal(reply)
		act, _ := json.Marshal(title)
		var want string
		if json.Unmarshal(body, &want) != nil {
			t.Skip()
		}
		for _, out := range []string{string(raw), `{"reply":` + string(body) + `,"actions":[{"title":` + string(act) + `}]}`} {
			if fenced {
				out = "```json\n" + out + "\n```"
			}
			n := min(max(cut, 0), len(out))
			for !utf8.ValidString(out[:n]) {
				n--
			}
			if got, _ := readReply(out[:n]); !strings.HasPrefix(want, strings.TrimSuffix(got, "\ufffd")) {
				t.Fatalf("cut at %d: %q is no beginning of %q", n, got, want)
			}
			if got, ended := readReply(out[:n], out[n:]); got != want || !ended {
				t.Fatalf("%q, want %q", got, want)
			}
		}
	})
}

// On any output the reader agrees with ParseReply wherever that finds the contract's object, and does not depend on how
// the output is cut.
func FuzzReplyReaderAgreesWithParseReply(f *testing.F) {
	for _, s := range []string{`{"reply":"a","actions":[]}`, "```json\n{\"reply\":\"a\"}\n```", `{"\u0072eply":"a"}`, "x\n{\"reply\":\"a", `{"reply":null}`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !utf8.ValidString(s) || len(s) > domain.MaxReplyLen {
			t.Skip()
		}
		whole, _ := readReply(s)
		if by, _ := readReply(strings.Split(s, "")...); by != whole {
			t.Fatalf("by character %q, whole %q", by, whole)
		}
		// ParseReply falls back to the output itself: then there is nothing to compare.
		if p := domain.ParseReply(s); p.Text != strings.TrimSpace(s) && p.Text != strings.TrimSpace(whole) {
			t.Fatalf("read %q, parsed %q", whole, p.Text)
		}
	})
}

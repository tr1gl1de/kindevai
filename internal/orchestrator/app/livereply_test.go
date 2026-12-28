package app_test

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
)

func (f *fixture) reply(t *testing.T, after int64) *app.ReplyText {
	t.Helper()
	l, err := f.runs.Live(t.Context(), owner, "p1", app.LiveCursors{Reply: after})
	if err != nil {
		t.Fatal(err)
	}
	return l.Reply
}

// send gives the running run's next output, as its runner.
func (f *fixture) send(t *testing.T, conn, text string) {
	t.Helper()
	r := f.pl.reqs[len(f.pl.reqs)-1]
	if err := f.runs.AddAnswer(conn, "r1", r.StepID, r.Fence, text); err != nil {
		t.Fatal(err)
	}
}

// KIN-700: while the run works, live gives the growing text of the reply from the reader's position; the JSON around it
// and the actions are not in it, and only the complete answer is stored.
func TestLiveReplyGrows(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.say(t, "hi")
	if r := f.reply(t, 0); r != nil {
		t.Fatalf("before the first word: %+v", r)
	}
	f.send(t, "c1", "")
	if r := f.reply(t, 0); r != nil {
		t.Fatalf("a runner that sends no text: %+v", r)
	}
	f.send(t, "c1", "```json\n{\"reply\":\"\\n**Hello** my dear old ")
	a := f.reply(t, 0)
	if a == nil || a.Text != "**Hello** " || a.From != 0 {
		t.Fatalf("first part %+v", a)
	}
	f.send(t, "c1", "friend\\nЖ\",\"actions\":[{\"type\":\"create_task\",\"title\":\"ACTION one two three four\"}]}\n```")
	b := f.reply(t, a.Next)
	if b == nil || a.Text+b.Text != "**Hello** my dear old friend\nЖ" || b.From != a.Next {
		t.Fatalf("the rest %+v", b)
	}
	if r := f.reply(t, b.Next); r == nil || r.Text != "" || r.Next != b.Next {
		t.Fatalf("nothing new %+v", r)
	}
	for _, pos := range []int64{999, b.Next - 1} { // no position of this text, within a character
		if r := f.reply(t, pos); r.From != 0 || r.Text != a.Text+b.Text {
			t.Fatalf("from %d: %+v", pos, r)
		}
	}
	if got := lastRole(f, domain.RoleAssistant); got != "" {
		t.Fatalf("stored while it is written: %q", got)
	}
}

// A reply that begins anew replaces the one read before, whatever position the reader has.
func TestLiveReplyBeginsAnew(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.say(t, "hi")
	f.send(t, "c1", `{"reply":"One"}`)
	a := f.reply(t, 0)
	f.send(t, "c1", "\n\n{\"reply\":\"Two\"}")
	if b := f.reply(t, a.Next); b.Text != "Two" || b.From == a.Next || f.reply(t, b.From).Text != "Two" || f.reply(t, 0).Text != "Two" {
		t.Fatalf("%+v then %+v", a, b)
	}
}

// Another runner's, another fence's, a waiting or a finished run's text is neither taken nor shown.
func TestLiveReplyOnlyOfTheRunningRun(t *testing.T) {
	t.Parallel()
	const out = `{"reply":"Text"}`
	for name, end := range map[string]func(*testing.T, *fixture, string, int64) error{
		"answered": func(t *testing.T, f *fixture, step string, fence int64) error {
			return f.runs.Complete(t.Context(), step, "r1", fence, `{"reply":"Final"}`, "")
		},
		"failed": func(t *testing.T, f *fixture, step string, fence int64) error {
			f.pl.ready = false
			return f.runs.Fail(t.Context(), step, "r1", fence, "boom")
		},
		"timed out": func(t *testing.T, f *fixture, _ string, _ int64) error {
			f.pl.ready = false
			f.now = f.now.Add(time.Hour)
			f.runs.Tick(t.Context())
			return nil
		},
		"stopped": func(t *testing.T, f *fixture, step string, _ int64) error {
			_, err := f.runs.Stop(t.Context(), owner, "p1", strings.TrimPrefix(step, domain.StepPrefix))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newRuns(t)
			f.say(t, "hi")
			r := f.pl.reqs[0]
			for _, c := range []struct {
				runner, step string
				fence        int64
			}{{"r2", r.StepID, r.Fence}, {"r1", r.StepID, r.Fence - 1}, {"r1", "orch-nope", r.Fence}, {"r1", "chat-1", r.Fence}} {
				if err := f.runs.AddAnswer("c1", c.runner, c.step, c.fence, out); !errors.Is(err, domain.ErrStaleRun) {
					t.Fatalf("%+v: %v", c, err)
				}
			}
			if got := f.reply(t, 0); got != nil {
				t.Fatalf("a stranger's text %+v", got)
			}
			f.send(t, "c1", out)
			if got := f.reply(t, 0); got == nil || got.Text != "Text" {
				t.Fatalf("live %+v", got)
			}
			if err := end(t, f, r.StepID, r.Fence); err != nil {
				t.Fatal(err)
			}
			if got := f.reply(t, 0); got != nil {
				t.Fatalf("after the end %+v", got)
			}
			if err := f.runs.AddAnswer("c1", "r1", r.StepID, r.Fence, out); !errors.Is(err, domain.ErrStaleRun) {
				t.Fatalf("late text: %v", err)
			}
		})
	}
}

func TestLiveReplyWaitingRunTakesNothing(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.pl.ready = false
	f.say(t, "hi")
	l, err := f.runs.Live(t.Context(), owner, "p1", app.LiveCursors{})
	if err != nil || l.Reply != nil {
		t.Fatalf("%+v %v", l, err)
	}
	if err := f.runs.AddAnswer("c1", "", domain.StepPrefix+l.RunID, 101, `{"reply":"x"}`); !errors.Is(err, domain.ErrStaleRun) {
		t.Fatal(err)
	}
}

// The text is masked again once decoded, is bounded, and stops where a mask or a lost connection may have taken the
// reply's end with it: the actions never show.
func TestLiveReplyMaskedBoundedAndClosed(t *testing.T) {
	t.Parallel()
	token := "ghp_" + strings.Repeat("a1B", 12)
	for name, c := range map[string]struct {
		parts [][2]string // connection, output
		want  string
	}{
		"a secret written with escapes": {[][2]string{{"c1", `{"reply":"key \u0067hp_` + token[4:20]}, {"c1", token[20:] + ` and more"}`}}, "key " + redact.Placeholder},
		"a mask that took the quote":    {[][2]string{{"c1", `{"reply":"password: ` + redact.Placeholder + ` ACTION title","text":"ACTION"}]}`}}, "password: " + redact.Placeholder},
		"a part lost with a connection": {[][2]string{{"c1", `{"reply":"Hello my dear old friend `}, {"c2", ""}, {"c2", `ACTION one two three four"}]}`}}, "Hello my "},
		"control characters":            {[][2]string{{"c1", `{"reply":"a\u001b[31m\u0000b"}`}}, "a[31mb"},
		"too long":                      {[][2]string{{"c1", `{"reply":"` + strings.Repeat("Ж ", domain.MaxReplyLen) + `"}`}}, strings.Repeat("Ж ", domain.MaxReplyLen)[:domain.MaxReplyLen]},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newRuns(t)
			f.say(t, "hi")
			for _, p := range c.parts {
				f.send(t, p[0], p[1])
			}
			got := f.reply(t, 0)
			if got == nil || strings.TrimSpace(got.Text) != strings.TrimSpace(c.want) || len(got.Text) > domain.MaxReplyLen {
				t.Fatalf("got %.200v", got)
			}
		})
	}
}

// Under -race: the runner writes while people read and the run ends.
func TestLiveReplyConcurrently(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.say(t, "hi")
	r := f.pl.reqs[0]
	var wg sync.WaitGroup
	wg.Go(func() {
		_ = f.runs.AddAnswer("c1", "r1", r.StepID, r.Fence, `{"reply":"`)
		for range 200 {
			_ = f.runs.AddAnswer("c1", "r1", r.StepID, r.Fence, "word and word ")
		}
	})
	wg.Go(func() {
		var pos int64
		for range 200 {
			if l, err := f.runs.Live(t.Context(), owner, "p1", app.LiveCursors{Reply: pos}); err == nil && l.Reply != nil {
				pos = l.Reply.Next
			}
		}
	})
	if _, err := f.runs.Stop(t.Context(), owner, "p1", strings.TrimPrefix(r.StepID, domain.StepPrefix)); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	if got := f.reply(t, 0); got != nil {
		t.Fatalf("after the stop %+v", got)
	}
}

package app_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// KIN-607: two people in one project chat, and nobody can answer one of them.

var second = auth.Principal{UserID: "u-second", Login: "second"}

func newTwoAuthors(t *testing.T) (*fixture, *commitTx) {
	t.Helper()
	f, tx := newCommitRuns(t)
	f.runs.Svc.Access = access{"p1/u-owner": true, "p1/u-second": true}
	return f, tx
}

// fail ends the newest placed run as failed, n times.
func (f *fixture) fail(t *testing.T, n int) {
	t.Helper()
	for range n {
		r := f.pl.reqs[len(f.pl.reqs)-1]
		if err := f.runs.Fail(t.Context(), r.StepID, "r1", r.Fence, "boom"); err != nil {
			t.Fatal(err)
		}
	}
}

// asked are the messages each placed run answers, after some ticks: "[one+two three]".
func (f *fixture) asked(t *testing.T) string {
	t.Helper()
	for range 3 {
		f.runs.Tick(t.Context())
	}
	var out []string
	for _, r := range f.pl.reqs {
		_, block, _ := strings.Cut(r.Prompt, "## The owner's new messages")
		block, _, _ = strings.Cut(block, "</owner>")
		var lines []string
		for _, l := range strings.Split(block, "\n") {
			if text, ok := strings.CutPrefix(l, "[user] "); ok {
				lines = append(lines, text)
			}
		}
		out = append(out, strings.Join(lines, "+"))
	}
	return fmt.Sprint(out)
}

func (f *fixture) wantAsked(t *testing.T, want string) {
	t.Helper()
	if got := f.asked(t); got != want {
		t.Fatalf("runs %s, want %s", got, want)
	}
}

// AC1: once every try for A failed, B's message is answered, with B's rights; A's failure stays in the chat.
func TestAnotherAuthorIsAnsweredAfterAllTriesFailed(t *testing.T) {
	t.Parallel()
	f, _ := newTwoAuthors(t)
	f.say(t, "a1")
	f.sayAs(t, second, "resume t1")
	f.fail(t, app.MaxAttempts)
	f.wantAsked(t, "[a1 a1 a1 resume t1]")
	f.answer(t, `{"reply":"b","actions":[`+act("resume_task", "t1")+`]}`)
	if fmt.Sprint(f.ex.actors) != "[u-second]" {
		t.Fatalf("actors %v", f.ex.actors)
	}
	if n := f.notices(domain.NoticeRunFailed); n != app.MaxAttempts {
		t.Fatalf("%d failure notices", n)
	}
	f.wantAsked(t, "[a1 a1 a1 resume t1]") // AC2: A's message is not tried again by itself
}

// B writes only after the tries for A are used up.
func TestAnotherAuthorWritingLaterIsAnswered(t *testing.T) {
	t.Parallel()
	f, _ := newTwoAuthors(t)
	f.say(t, "a1")
	f.fail(t, app.MaxAttempts)
	f.wantAsked(t, "[a1 a1 a1]")
	f.sayAs(t, second, "b1")
	f.wantAsked(t, "[a1 a1 a1 b1]")
}

// AC2: a new message of A takes A's unanswered ones up again, also when B was answered in between; answered ones are over.
func TestNewMessageTakesUpItsAuthorsFailedOnes(t *testing.T) {
	t.Parallel()
	f, _ := newTwoAuthors(t)
	f.say(t, "a1")
	f.sayAs(t, second, "b1")
	f.fail(t, app.MaxAttempts)
	f.answer(t, `{"reply":"b"}`)
	f.say(t, "a2")
	f.wantAsked(t, "[a1 a1 a1 b1 a1+a2]")
	f.answer(t, `{"reply":"a"}`)
	f.say(t, "a3")
	f.wantAsked(t, "[a1 a1 a1 b1 a1+a2 a3]")
	f.answer(t, `{"reply":"a"}`)
	f.sayAs(t, second, "b2")
	f.wantAsked(t, "[a1 a1 a1 b1 a1+a2 a3 b2]")
}

// Stopping the run that took the failed messages up again counts them as answered, like any stopped run.
func TestStoppedRunSettlesFailedMessages(t *testing.T) {
	t.Parallel()
	f, _ := newTwoAuthors(t)
	f.say(t, "a1")
	f.fail(t, app.MaxAttempts)
	f.say(t, "a2")
	if _, err := f.runs.Stop(t.Context(), owner, "p1", f.runID(t)); err != nil {
		t.Fatal(err)
	}
	f.say(t, "a3")
	f.wantAsked(t, "[a1 a1 a1 a1+a2 a3]")
}

// AC3: when nothing works, every author's messages get their tries and then it is quiet.
func TestFailuresOfSeveralAuthorsEnd(t *testing.T) {
	t.Parallel()
	f, _ := newTwoAuthors(t)
	f.say(t, "a1")
	f.sayAs(t, second, "b1")
	f.say(t, "a2")
	f.fail(t, 3*app.MaxAttempts)
	want := "[a1 a1 a1 b1 b1 b1 a1+a2 a1+a2 a1+a2]"
	f.wantAsked(t, want)
	if l := f.live(t); l.Running {
		t.Fatalf("live %+v", l)
	}
	// A new message of B does not wake A's.
	f.sayAs(t, second, "b2")
	f.fail(t, app.MaxAttempts)
	f.wantAsked(t, strings.TrimSuffix(want, "]")+" b1+b2 b1+b2 b1+b2]")
}

// A last failure whose commit was lost changed nothing: reported again, it hands over to B once.
func TestLostLastFailureHandsOverOnce(t *testing.T) {
	t.Parallel()
	f, tx := newTwoAuthors(t)
	f.say(t, "a1")
	f.sayAs(t, second, "b1")
	f.fail(t, app.MaxAttempts-1)
	r := f.pl.reqs[len(f.pl.reqs)-1]
	tx.fail = true
	if err := f.runs.Fail(t.Context(), r.StepID, "r1", r.Fence, "boom"); err == nil {
		t.Fatal("the failure is not reported")
	}
	tx.fail = false
	f.wantAsked(t, "[a1 a1 a1]")
	f.fail(t, 1)
	f.wantAsked(t, "[a1 a1 a1 b1]")
}

// A line of someone who lost the right to use the chat between two tries does not hold the others up.
func TestAuthorWithoutRightsDoesNotBlockTheOthers(t *testing.T) {
	t.Parallel()
	f, _ := newTwoAuthors(t)
	f.say(t, "a1")
	f.sayAs(t, second, "b1")
	f.runs.Svc.Access = access{"p1/u-second": true}
	f.fail(t, 1)
	f.wantAsked(t, "[a1 b1]")
	f.fail(t, app.MaxAttempts) // B has all the tries
	f.wantAsked(t, "[a1 b1 b1 b1]")
}

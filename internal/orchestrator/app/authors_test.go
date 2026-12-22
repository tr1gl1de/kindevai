package app_test

import (
	"context"
	"errors"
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

// lastPrompt splits the newest run's prompt into the earlier chat and the messages it answers.
func (f *fixture) lastPrompt(t *testing.T) (history, asked string) {
	t.Helper()
	history, asked, ok := strings.Cut(f.pl.reqs[len(f.pl.reqs)-1].Prompt, "## The owner's new messages")
	if !ok {
		t.Fatal("no messages in the prompt")
	}
	_, history, _ = strings.Cut(history, "## Earlier chat")
	asked, _, _ = strings.Cut(asked, "</owner>")
	return history, asked
}

// wantOnlyAsked fails when an open line of someone else is anywhere in the newest prompt.
func (f *fixture) wantOnlyAsked(t *testing.T, want, open string) {
	t.Helper()
	history, asked := f.lastPrompt(t)
	if !strings.Contains(asked, want) || strings.Contains(history+asked, open) {
		t.Fatalf("want %q asked and %q nowhere:\nhistory %s\nasked %s", want, open, history, asked)
	}
}

// Another person's failed line is not in the prompt of a run that acts with other rights; once settled, it is marked.
func TestFailedLineOfAnotherAuthorIsNotInThePrompt(t *testing.T) {
	t.Parallel()
	f, _ := newTwoAuthors(t)
	f.say(t, "pause t1")
	f.sayAs(t, second, "how are you")
	f.fail(t, app.MaxAttempts)
	f.wantOnlyAsked(t, "how are you", "pause t1")
	f.answer(t, `{"reply":"b"}`)
	f.sayAs(t, second, "and now") // the answered position has passed the failed line: it is still open
	f.wantOnlyAsked(t, "and now", "pause t1")
	f.answer(t, `{"reply":"b"}`)
	f.say(t, "again")
	history, asked := f.lastPrompt(t)
	if !strings.Contains(asked, "pause t1") || strings.Contains(history, "pause t1") || strings.Contains(history, "[user] how are you") ||
		!strings.Contains(history, "[another person] how are you") {
		t.Fatalf("history %s\nasked %s", history, asked)
	}
	f.answer(t, `{"reply":"a"}`)
	f.sayAs(t, second, "last")
	if history, _ = f.lastPrompt(t); !strings.Contains(history, "[another person] pause t1") || !strings.Contains(history, "[user] how are you") {
		t.Fatalf("history %s", history)
	}
}

// A line that waits for its own run is not in the prompt of the run before it, whoever wrote it.
func TestWaitingLineIsNotInThePrompt(t *testing.T) {
	t.Parallel()
	f, _ := newTwoAuthors(t)
	f.say(t, "a1")
	f.sayAs(t, second, "pause t1")
	f.say(t, "resume t2")
	f.fail(t, 1) // the retry is built with both waiting
	f.wantOnlyAsked(t, "a1", "pause t1")
	f.wantOnlyAsked(t, "a1", "resume t2")
}

// Nor is a line of someone without the right to use the chat, now or after others were answered; with the right back, a new
// message takes it up.
func TestLineOfAnAuthorWithoutRightsIsNotInThePrompt(t *testing.T) {
	t.Parallel()
	f, _ := newTwoAuthors(t)
	f.say(t, "pause t1")
	f.sayAs(t, second, "b1")
	f.runs.Svc.Access = access{"p1/u-second": true}
	f.fail(t, 1)
	f.wantOnlyAsked(t, "b1", "pause t1")
	f.answer(t, `{"reply":"b"}`)
	f.sayAs(t, second, "b2")
	f.wantOnlyAsked(t, "b2", "pause t1")
	f.answer(t, `{"reply":"b"}`)
	f.runs.Svc.Access = access{"p1/u-owner": true, "p1/u-second": true}
	f.say(t, "a2")
	f.wantAsked(t, "[pause t1 b1 b2 pause t1+a2]")
}

// brokenAccounts answers with err for u-owner until it is nil.
type brokenAccounts struct {
	resolver
	err   error
	calls int
}

func (a *brokenAccounts) Principal(ctx context.Context, id string) (auth.Principal, error) {
	if id == owner.UserID && a.err != nil {
		a.calls++
		return auth.Principal{}, a.err
	}
	return a.resolver.Principal(ctx, id)
}

// An account that is gone holds up nobody; one that cannot be read now is tried again, once per tick, in its turn.
func TestAuthorWhoseAccountIsNotKnown(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T, err error) (*fixture, *brokenAccounts) {
		t.Helper()
		f, _ := newTwoAuthors(t)
		acc := &brokenAccounts{resolver: resolver{owner.UserID: owner, second.UserID: second}, err: err}
		f.runs.Actors = acc
		f.post(t, "a1")
		if _, err := f.runs.Svc.PostMessage(t.Context(), second, "p1", "b1"); err != nil {
			t.Fatal(err)
		}
		return f, acc
	}
	t.Run("gone", func(t *testing.T) {
		t.Parallel()
		f, _ := setup(t, domain.ErrNotFound)
		if err := f.runs.Recover(t.Context()); err != nil {
			t.Fatal(err)
		}
		f.wantAsked(t, "[b1]")
		f.wantOnlyAsked(t, "b1", "a1")
	})
	t.Run("not readable now", func(t *testing.T) {
		t.Parallel()
		f, acc := setup(t, errors.New("storage down"))
		if err := f.runs.Recover(t.Context()); err == nil {
			t.Fatal("the failure is not reported")
		}
		f.wantAsked(t, "[]") // three ticks
		if acc.calls != 4 {
			t.Fatalf("%d reads", acc.calls)
		}
		acc.err = nil
		f.wantAsked(t, "[a1]")
	})
}

// A message queued during its author's last try has all the tries of its own.
func TestMessageQueuedDuringTheLastTryHasAllTries(t *testing.T) {
	t.Parallel()
	f, _ := newTwoAuthors(t)
	f.say(t, "a1")
	f.fail(t, app.MaxAttempts-1)
	f.say(t, "a2")
	f.fail(t, 1+app.MaxAttempts)
	f.wantAsked(t, "[a1 a1 a1 a1+a2 a1+a2 a1+a2]")
}

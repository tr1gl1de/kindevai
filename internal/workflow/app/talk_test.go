package app

import (
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// newTalkEnv is newChatEnv with a working task, notes on and a wide hourly budget.
func newTalkEnv(t *testing.T) (chatEnv, *memNotes, domain.Task) {
	t.Helper()
	e := newChatEnv()
	notes := &memNotes{}
	e.svc.AgentNotes = notes
	ct := e.svc.Discussion.(chatTurns)
	ct.lim.MaxMessagesPerHour = 10
	e.svc.Discussion = ct
	task := e.task(t, onlyStep())
	if _, err := e.svc.StartExecution(t.Context(), task.ID); err != nil {
		t.Fatal(err)
	}
	return e, notes, task
}

// KIN-435: the server says what a message does; a message of someone who may not steer the task is a question whatever
// they claim, and a reader without a role may not write.
func TestSayInTalkKeepsTheRightsOfEachKind(t *testing.T) {
	t.Parallel()
	e, notes, task := newTalkEnv(t)
	ctx := t.Context()
	if k, err := e.svc.TaskTalk(ctx, chatOwner, task.ID); err != nil || k.Kind != domain.TalkNote || k.Messages.Max != MaxAgentNotes ||
		k.MaxMessageChars != 100 || k.Hour != (TalkBudget{Used: 1, Max: 10}) || k.RetryAfter != 0 {
		t.Fatalf("a manager while the agent works: %+v %v", k, err)
	}
	if k, err := e.svc.TaskTalk(ctx, chatMember, task.ID); err != nil || k.Kind != domain.TalkQuestion {
		t.Fatalf("a member: %+v %v", k, err)
	}
	if k, err := e.svc.TaskTalk(ctx, auth.Principal{UserID: "guest"}, task.ID); err != nil || k.Kind != domain.TalkNone {
		t.Fatalf("a guest: %+v %v", k, err)
	}
	if _, err := e.svc.TaskTalk(ctx, auth.Principal{UserID: "zoe"}, task.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("invisible: %v", err)
	}
	var moved *domain.TalkMoved
	for _, as := range []domain.TalkKind{domain.TalkNote, domain.TalkPlan} {
		if _, err := e.svc.SayInTalk(ctx, chatMember, task.ID, as, "use MySQL", ""); !errors.As(err, &moved) || moved.Now != domain.TalkQuestion {
			t.Fatalf("a member as %s: %v", as, err)
		}
	}
	if _, err := e.svc.SayInTalk(ctx, auth.Principal{UserID: "guest"}, task.ID, domain.TalkQuestion, "hi", ""); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a guest writes: %v", err)
	}
	if _, err := e.svc.SayInTalk(ctx, auth.Principal{UserID: "zoe"}, task.ID, domain.TalkQuestion, "hi", ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("invisible writes: %v", err)
	}
	if len(notes.notes) != 0 || len(e.chat.msgs) != 0 {
		t.Fatalf("a refused message was stored: %v %v", notes.notes, e.chat.msgs)
	}
	got, err := e.svc.SayInTalk(ctx, chatMember, task.ID, domain.TalkQuestion, "Why?", "")
	if err != nil || got.Kind != domain.TalkQuestion || got.Question.Turn.State != domain.ChatQueued {
		t.Fatalf("a member asks: %+v %v", got, err)
	}
}

// KIN-435: a message is never stored as another kind than the person was shown, and never twice: a try whose answer was
// lost is given back although a message would be another kind by now.
func TestSayInTalkAfterTheTaskMovedOn(t *testing.T) {
	t.Parallel()
	e, notes, task := newTalkEnv(t)
	ctx := t.Context()
	first, err := e.svc.SayInTalk(ctx, chatOwner, task.ID, domain.TalkNote, "  use MySQL ", "draft-0001")
	if err != nil || first.Kind != domain.TalkNote || first.Note.Text != "use MySQL" || first.Replayed {
		t.Fatalf("said %+v %v", first, err)
	}
	if _, err := e.svc.CancelTask(ctx, task.ID, "done"); err != nil {
		t.Fatal(err)
	}
	var moved *domain.TalkMoved
	if _, err := e.svc.SayInTalk(ctx, chatOwner, task.ID, domain.TalkNote, "and Redis", "draft-0002"); !errors.As(err, &moved) || moved.Now != domain.TalkQuestion {
		t.Fatalf("a note to a task that ended: %v", err)
	}
	for _, as := range []domain.TalkKind{domain.TalkNote, domain.TalkQuestion} {
		again, err := e.svc.SayInTalk(ctx, chatOwner, task.ID, as, "use MySQL", "draft-0001")
		if err != nil || !again.Replayed || again.Kind != domain.TalkNote || again.Note.ID != first.Note.ID {
			t.Fatalf("the lost answer, sent again as %s: %+v %v", as, again, err)
		}
	}
	if len(notes.notes) != 1 || len(e.chat.msgs) != 0 {
		t.Fatalf("stored %d notes, %d questions", len(notes.notes), len(e.chat.msgs))
	}
}

// KIN-435: the limits are the ones of each kind, said before they are hit; a full list of notes makes a message a question.
func TestTaskTalkLimits(t *testing.T) {
	t.Parallel()
	e, notes, task := newTalkEnv(t)
	ctx := t.Context()
	if _, err := e.svc.SayInTalk(ctx, chatOwner, task.ID, domain.TalkNote, "with a file", "", "att1"); !errors.Is(err, ErrTalkFiles) {
		t.Fatalf("files with a note: %v", err)
	}
	for range MaxAgentNotes {
		notes.notes = append(notes.notes, domain.AgentNote{ID: "x", TaskID: task.ID, Author: "admin", CreatedAt: t0})
	}
	k, err := e.svc.TaskTalk(ctx, chatOwner, task.ID)
	if err != nil || k.Kind != domain.TalkQuestion || k.Because != domain.TalkNoteLimit {
		t.Fatalf("full notes: %+v %v", k, err)
	}
	ct := e.svc.Discussion.(chatTurns)
	ct.lim.MaxMessagesPerHour = 1
	e.svc.Discussion = ct
	if k, err = e.svc.TaskTalk(ctx, chatOwner, task.ID); err != nil || k.Hour != (TalkBudget{Used: 1, Max: 1}) || k.RetryAfter <= 0 {
		t.Fatalf("the hour is used up: %+v %v", k, err)
	}
	var le *domain.LimitError
	if _, err := e.svc.SayInTalk(ctx, chatOwner, task.ID, domain.TalkQuestion, "Why?", ""); !errors.As(err, &le) || le.Code != domain.LimitPerHour {
		t.Fatalf("hourly: %v", err)
	}
	if a := e.audit.last(KindTaskChatLimitHit); a.Details["limit"] != domain.LimitPerHour {
		t.Fatalf("the refusal is kept in the audit: %+v", a)
	}
}

// KIN-435: while the merge waits for a decision no attempt follows, so a message is a question; it decides nothing.
func TestTaskTalkWhileTheMergeWaits(t *testing.T) {
	t.Parallel()
	e := newCardEnv()
	task, _ := e.opened(t)
	k, err := e.svc.TaskTalk(t.Context(), chatOwner, task.ID)
	if err != nil || k.Kind != domain.TalkQuestion || k.Because != domain.TalkMergeWaits {
		t.Fatalf("talk %+v %v", k, err)
	}
	if _, err := e.svc.SayInTalk(t.Context(), chatOwner, task.ID, domain.TalkQuestion, "merge it", ""); err != nil {
		t.Fatal(err)
	}
	th, err := e.svc.TaskChat(t.Context(), chatOwner, task.ID)
	if err != nil || th.Review == nil {
		t.Fatalf("the merge still waits: %+v %v", th.Review, err)
	}
}

func TestNewestSaysWhetherThereAreEarlierMessages(t *testing.T) {
	t.Parallel()
	if got, earlier := newest([]int{1, 2, 3}, 2); !earlier || len(got) != 2 || got[0] != 2 {
		t.Fatalf("%v %v", got, earlier)
	}
	if got, earlier := newest([]int{1, 2}, 2); earlier || len(got) != 2 {
		t.Fatalf("%v %v", got, earlier)
	}
	if earlierLimit(0, 200) != 200 || earlierLimit(400, 200) != 400 || earlierLimit(9999, 200) != MaxTalkEarlier {
		t.Fatal("bounds")
	}
}

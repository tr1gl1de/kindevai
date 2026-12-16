package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

type memNotes struct {
	mu    sync.Mutex
	notes []domain.AgentNote
}

func (m *memNotes) CreateAgentNote(_ context.Context, n domain.AgentNote) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.notes = append(m.notes, n)
	return nil
}

func (m *memNotes) AgentNoteByRequestKey(_ context.Context, taskID, author, key string) (domain.AgentNote, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range m.notes {
		if n.TaskID == taskID && n.Author == author && n.RequestKey == key {
			return n, nil
		}
	}
	return domain.AgentNote{}, domain.ErrNotFound
}

func (m *memNotes) ForgetAgentNoteRequestKey(_ context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.notes {
		if m.notes[i].ID == id {
			m.notes[i].RequestKey = ""
		}
	}
	return nil
}

func (m *memNotes) AgentNotes(_ context.Context, taskID string, limit int) ([]domain.AgentNote, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.AgentNote
	for _, n := range m.notes {
		if n.TaskID == taskID {
			out = append(out, n)
		}
	}
	return out[max(0, len(out)-limit):], nil
}

func (m *memNotes) MarkAgentNotesRead(_ context.Context, ids []string, stepID string, fence int64, at time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.notes {
		if slices.Contains(ids, m.notes[i].ID) {
			m.notes[i].ReadStepID, m.notes[i].ReadFence, m.notes[i].ReadAt = stepID, fence, &at
		}
	}
	return nil
}

func (m *memNotes) AgentNoteTimes(_ context.Context, author string, since time.Time) ([]time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []time.Time
	for _, n := range m.notes {
		if n.Author == author && !n.CreatedAt.Before(since) {
			out = append(out, n.CreatedAt)
		}
	}
	return out, nil
}

// notesEnv is a scheduling environment with notes on and p1's people: owner, admin, member.
func notesEnv() (schedEnv, *memNotes) {
	e, _ := newRoutedEnv()
	notes := &memNotes{}
	e.svc.AgentNotes = notes
	e.svc.Discussion = chatTurns{limitsOnly: limitsOnly{lim: domain.DiscussionLimits{MaxMessageChars: 100, MaxMessagesPerPlan: 20,
		MaxMessagesPerHour: 3, AnswerTimeout: time.Minute}}, turns: []time.Time{t0}}
	e.svc.Access = fakeAccess{"owner": {"p1": RoleOwner}, "member": {"p1": "member"}, "zoe": {"p2": "member"}}
	return e, notes
}

// chatTurns: the plan chat's limits and one turn the owner had this hour (the hourly budget is shared).
type chatTurns struct {
	limitsOnly
	turns []time.Time
}

func (c chatTurns) UserTurnTimes(context.Context, string, time.Time) ([]time.Time, error) {
	return c.turns, nil
}

var noteOwner = auth.Principal{UserID: "owner", Login: "owner"}

// KIN-398 AC: while the task works, a note waits for the next work attempt, which gets it in its prompt; then it is read.
func TestAgentNoteReachesTheNextAttempt(t *testing.T) {
	t.Parallel()
	e, _ := notesEnv()
	task := e.task(t, onlyStep())
	ctx := t.Context()
	if _, err := e.svc.PostAgentNote(ctx, noteOwner, task.ID, "Too early"); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("a READY task takes no note: %v", err)
	}
	if _, err := e.svc.StartExecution(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PostAgentNote(ctx, noteOwner, task.ID, "Name the table bills."); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.TaskAgentNotes(ctx, noteOwner, task.ID)
	if err != nil || len(got.Notes) != 1 || got.Notes[0].Read != nil || !got.CanWrite {
		t.Fatalf("before the attempt: %+v %v", got, err)
	}
	e.clock.now = e.clock.now.Add(time.Minute)
	e.pool.set("p1", cliRunner("r1", "claude", "codex"))
	e.schedule(t)
	a := e.disp.takeAssigned()
	if len(a) != 1 || !strings.Contains(a[0].Prompt, "Name the table bills.") {
		t.Fatalf("assignment %+v", a)
	}
	got, _ = e.svc.TaskAgentNotes(ctx, noteOwner, task.ID)
	if r := got.Notes[0].Read; r == nil || r.StepTitle == "" || r.Attempt != 0 { // assigned: the runner has not started it
		t.Fatalf("after the attempt: %+v", got.Notes[0])
	}
}

// KIN-398 AC: only who may work on the task writes; the chat's hourly limit applies; who does not see the task gets 404.
func TestAgentNoteWhoAndHowOften(t *testing.T) {
	t.Parallel()
	e, notes := notesEnv()
	task := e.task(t, onlyStep())
	ctx := t.Context()
	if _, err := e.svc.StartExecution(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PostAgentNote(ctx, auth.Principal{UserID: "zoe"}, task.ID, "hi"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("outsider: %v", err)
	}
	if _, err := e.svc.TaskAgentNotes(ctx, auth.Principal{UserID: "zoe"}, task.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("outsider reads: %v", err)
	}
	for range 2 {
		if _, err := e.svc.PostAgentNote(ctx, noteOwner, task.ID, "again"); err != nil {
			t.Fatal(err)
		}
	}
	var le *domain.LimitError
	if _, err := e.svc.PostAgentNote(ctx, noteOwner, task.ID, "third"); !errors.As(err, &le) || le.Code != domain.LimitPerHour {
		t.Fatalf("hourly limit: %v", err)
	}
	if _, err := e.svc.PostAgentNote(ctx, noteOwner, task.ID, strings.Repeat("x", 101)); !errors.As(err, &le) || le.Code != domain.LimitMessageTooLong {
		t.Fatalf("length: %v", err)
	}
	if slices.ContainsFunc(notes.notes, func(n domain.AgentNote) bool { return n.Text == "third" }) {
		t.Fatal("a refused note was stored")
	}
}

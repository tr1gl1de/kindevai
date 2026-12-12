package main

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	workflownotify "github.com/tr1gl1de/kindevai/internal/workflow/adapters/notify"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// KIN-249 AC: a new blocker of a card is one Telegram message to the person who must act, with a link that opens the
// card in the Mini App; moving cards around and a blocker lifted within the minute send nothing; a card's finished
// agent task keeps its own message (KIN-144).
func TestCardBlockerReachesThePersonInTelegram(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	e := newTelegramEnv(t)
	logger := slog.New(slog.DiscardHandler)
	audit := newAudit(e.inst, logger)
	trk := newTracker(e.inst, &identityModule{Users: identitydb.NewUserRepository(e.inst.DB)}, audit, logger).Service
	wireCardNotices(trk, e.msg, e.mod)
	owner := projects.Actor{UserID: "u1", Login: "owner", Owner: true}
	member := projects.Actor{UserID: "u3", Login: "author"}

	create := func(title string, to tracker.Assignee) trackerapp.IssueDetails {
		d, err := trk.CreateIssue(ctx, owner, trackerapp.CreateIssue{ProjectID: "p1",
			Input: tracker.IssueInput{Title: title, Assignee: to}})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	refunds, ledger := create("Refunds", ""), create("Ledger", tracker.UserAssignee("u3"))
	move := func(key string, cat tracker.Category) {
		cols, err := trk.Repo.Columns(ctx, "p1")
		if err != nil {
			t.Fatal(err)
		}
		c, _ := tracker.FirstColumnOf(cols, cat)
		d, err := trk.Issue(ctx, member, key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := trk.MoveIssue(ctx, member, key, trackerapp.Move{ColumnID: c.ID, Version: d.Issue.Version}); err != nil {
			t.Fatal(err)
		}
	}
	move(refunds.Key, tracker.CategoryInProgress)
	move(refunds.Key, tracker.CategoryBlocked)
	move(refunds.Key, tracker.CategoryTodo) // dragged back within the minute
	if n := e.flush(t); n != 0 {
		t.Fatalf("messages about moves = %d: %v", n, e.sent())
	}

	if err := trk.AddLink(ctx, owner, refunds.Key, "blocked_by", ledger.Key); err != nil {
		t.Fatal(err)
	}
	if n := e.flush(t); n != 1 {
		t.Fatalf("messages = %d: %v", n, e.sent())
	}
	if n := e.flush(t); n != 0 {
		t.Fatalf("sent again: %v", e.sent())
	}
	sent := e.sent()
	if len(sent) != 1 {
		t.Fatalf("telegram calls = %v", sent)
	}
	for _, want := range []string{`"chat_id":102`, "startapp=issue_" + ledger.Key, refunds.Key + " Refunds", "Alpha",
		"https://ai.example.com/issues/" + ledger.Key} {
		if !strings.Contains(sent[0], want) {
			t.Errorf("missing %q in %s", want, sent[0])
		}
	}

	// The agent finished the card's task: the workflow's notification, to the task's audience.
	task := workflowTask("T1", "p1", "Ledger", "u3", "COMPLETED")
	if err := (db.Transactor{DB: e.inst.DB}).InTx(ctx, func(ctx context.Context) error {
		return workflownotify.Notifier{Outbox: e.msg.Outbox}.TaskEvent(ctx, task, workflowapp.TaskEvent{Kind: workflowapp.EventCompleted, Seq: "v1"})
	}); err != nil {
		t.Fatal(err)
	}
	if n := e.flush(t); n != 3 || !strings.Contains(strings.Join(e.sent()[1:], "\n"), "startapp=task_T1") {
		t.Fatalf("finished task: %d messages, %v", n, e.sent())
	}
}

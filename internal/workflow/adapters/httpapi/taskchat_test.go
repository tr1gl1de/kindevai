package httpapi

import (
	"net/http"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-417 AC: a member asks about a task in any state (202, QUEUED, the wait reason); the same request key answers 200
// with the first question; a reader lists the history; a non-member is forbidden, an outsider gets 404; one answer at a
// time (429); a FAILED turn is sent again; the asker cancels.
func TestTaskChatAPI(t *testing.T) {
	t.Parallel()
	srv, svc := newServer(t)
	repo := svc.Repo.(*sqlite.Repository)
	svc.Discussion, svc.Chats = repo, repo
	svc.Access = access{"owner": {"p1": app.RoleOwner}, "member": {"p1": "member"}, "guest": {"p1": ""}, "outsider": {"p2": app.RoleOwner}}
	ctx := t.Context()
	task, err := svc.CreateTask(ctx, "p1", "Chat", "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/tasks/" + task.ID + "/chat"
	var posted TaskChatPostedView
	if code := call(t, srv, "member", http.MethodPost, path+"/messages", `{"text":"Why?","requestKey":"draft-0001"}`, &posted); code != http.StatusAccepted ||
		posted.Message.Turn == nil || posted.Message.Turn.State != "QUEUED" || posted.Wait == nil || posted.Wait.Code != "no_runner" {
		t.Fatalf("member asks: %d %+v", code, posted)
	}
	var again TaskChatPostedView
	if code := call(t, srv, "member", http.MethodPost, path+"/messages", `{"text":"Why?","requestKey":"draft-0001"}`, &again); code != http.StatusOK ||
		again.Message.ID != posted.Message.ID {
		t.Fatalf("same key: %d %+v", code, again)
	}
	if code := call(t, srv, "owner", http.MethodPost, path+"/messages", `{"text":"And?"}`, nil); code != http.StatusTooManyRequests {
		t.Fatalf("one answer at a time: %d", code)
	}
	if code := call(t, srv, "guest", http.MethodPost, path+"/messages", `{"text":"hi"}`, nil); code != http.StatusForbidden {
		t.Fatalf("non-member asks: %d", code)
	}
	if code := call(t, srv, "outsider", http.MethodPost, path+"/messages", `{"text":"hi"}`, nil); code != http.StatusNotFound {
		t.Fatalf("outsider asks: %d", code)
	}
	if code := call(t, srv, "outsider", http.MethodGet, path, "", nil); code != http.StatusNotFound {
		t.Fatalf("outsider reads: %d", code)
	}
	if code := call(t, srv, "member", http.MethodPost, path+"/messages", `{"text":"x","requestKey":"bad key"}`, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("malformed key: %d", code)
	}
	var th TaskChatView
	if code := call(t, srv, "guest", http.MethodGet, path, "", &th); code != http.StatusOK || len(th.Messages) != 1 || th.CanAsk ||
		th.Active == nil || th.Wait == nil || th.Wait.Code != "no_runner" || th.MaxMessageChars != domain.DefaultDiscussionLimits().MaxMessageChars {
		t.Fatalf("guest reads: %d %+v", code, th)
	}
	msg := path + "/messages/" + posted.Message.ID
	if code := call(t, srv, "member", http.MethodPost, msg+"/retry", "", nil); code != http.StatusConflict {
		t.Fatalf("a queued turn is not sent again: %d", code)
	}
	// The dispatcher (KIN-419) fails the turn; the member sends it again.
	turn, err := repo.ChatTurn(ctx, posted.Message.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := turn.Fail("timeout", turn.CreatedAt); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveChatTurn(ctx, &turn); err != nil {
		t.Fatal(err)
	}
	var retried TaskChatPostedView
	if code := call(t, srv, "member", http.MethodPost, msg+"/retry", "", &retried); code != http.StatusAccepted ||
		retried.Message.Turn == nil || retried.Message.Turn.Number != 2 {
		t.Fatalf("retry: %d %+v", code, retried)
	}
	var cancelled ChatTurnView
	if code := call(t, srv, "member", http.MethodPost, msg+"/cancel", "", &cancelled); code != http.StatusOK || cancelled.State != "CANCELLED" {
		t.Fatalf("cancel: %d %+v", code, cancelled)
	}
	if code := call(t, srv, "member", http.MethodPost, path+"/messages/nope/cancel", "", nil); code != http.StatusNotFound {
		t.Fatalf("unknown question: %d", code)
	}
}

// KIN-417: the per-answer cap goes with the discussion limits; a PUT without it keeps the stored value.
func TestChatAnswerCapAPI(t *testing.T) {
	t.Parallel()
	srv, svc := newServer(t)
	repo := svc.Repo.(*sqlite.Repository)
	svc.Planning, svc.Discussion = repo, repo
	var l LimitsView
	if code := call(t, srv, "owner", http.MethodGet, "/api/plan-discussion/limits", "", &l); code != http.StatusOK ||
		l.ChatAnswerTimeoutSec != 300 || l.ChatAnswerTokens != 200_000 || l.ChatQueueTimeoutSec != 3600 {
		t.Fatalf("defaults: %d %+v", code, l)
	}
	if code := call(t, srv, "owner", http.MethodPut, "/api/plan-discussion/limits", `{"maxMessageChars":10,"maxMessagesPerPlan":1,
		"maxMessagesPerHour":5,"answerTimeoutSec":600,"chatAnswerTimeoutSec":120,"chatAnswerTokens":50000,"chatQueueTimeoutSec":1800}`, &l); code != http.StatusOK ||
		l.ChatAnswerTimeoutSec != 120 || l.ChatAnswerTokens != 50_000 || l.ChatQueueTimeoutSec != 1800 {
		t.Fatalf("set: %d %+v", code, l)
	}
	if code := call(t, srv, "owner", http.MethodPut, "/api/plan-discussion/limits", `{"maxMessageChars":10,"maxMessagesPerPlan":1,
		"maxMessagesPerHour":6,"answerTimeoutSec":600}`, &l); code != http.StatusOK || l.ChatAnswerTimeoutSec != 120 || l.ChatAnswerTokens != 50_000 ||
		l.ChatQueueTimeoutSec != 1800 {
		t.Fatalf("kept: %d %+v", code, l)
	}
	if code := call(t, srv, "owner", http.MethodPut, "/api/plan-discussion/limits", `{"maxMessageChars":10,"maxMessagesPerPlan":1,
		"maxMessagesPerHour":6,"answerTimeoutSec":600,"chatAnswerTokens":-5}`, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("out of range: %d", code)
	}
	if code := call(t, srv, "owner", http.MethodPut, "/api/plan-discussion/limits", `{"maxMessageChars":10,"maxMessagesPerPlan":1,
		"maxMessagesPerHour":6,"answerTimeoutSec":600,"chatQueueTimeoutSec":60}`, nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("queue timeout out of range: %d", code)
	}
}

// KIN-701: so does the cap of a project report's run.
func TestReportCapAPI(t *testing.T) {
	t.Parallel()
	srv, svc := newServer(t)
	repo := svc.Repo.(*sqlite.Repository)
	svc.Planning, svc.Discussion = repo, repo
	const base = `{"maxMessageChars":10,"maxMessagesPerPlan":1,"maxMessagesPerHour":5,"answerTimeoutSec":600`
	for _, c := range []struct {
		body         string
		code         int
		secs, tokens int
	}{
		{base + `}`, http.StatusOK, 1800, 1_000_000},
		{base + `,"reportTimeoutSec":3600,"reportTokens":2000000}`, http.StatusOK, 3600, 2_000_000},
		{base + `}`, http.StatusOK, 3600, 2_000_000},
		{base + `,"reportTimeoutSec":60}`, http.StatusUnprocessableEntity, 3600, 2_000_000},
		{base + `,"reportTimeoutSec":99999999999}`, http.StatusUnprocessableEntity, 3600, 2_000_000},
		{base + `,"reportTokens":-1}`, http.StatusUnprocessableEntity, 3600, 2_000_000},
	} {
		if code := call(t, srv, "owner", http.MethodPut, "/api/plan-discussion/limits", c.body, nil); code != c.code {
			t.Fatalf("%s: %d", c.body, code)
		}
		var l LimitsView
		if call(t, srv, "owner", http.MethodGet, "/api/plan-discussion/limits", "", &l); l.ReportTimeoutSec != int64(c.secs) || l.ReportTokens != c.tokens {
			t.Fatalf("%s: %+v", c.body, l)
		}
	}
}

// KIN-421: an answer from a fresh session says so (freshSession), so the chat can tell the reader.
func TestChatMessageViewFreshSession(t *testing.T) {
	t.Parallel()
	v := chatMessageView(domain.ChatMessage{ID: "a1", Role: domain.RoleAssistant, Text: "x", FreshSession: true}, nil)
	if !v.FreshSession {
		t.Fatalf("view %+v", v)
	}
	if v := chatMessageView(domain.ChatMessage{ID: "a2", Role: domain.RoleAssistant, Text: "x"}, nil); v.FreshSession {
		t.Fatalf("view %+v", v)
	}
}

// KIN-540: toolsAfter is a non-negative number, like the other cursors of the live read.
func TestChatLiveRejectsABadToolsCursor(t *testing.T) {
	t.Parallel()
	srv, svc := newServer(t)
	repo := svc.Repo.(*sqlite.Repository)
	svc.Discussion, svc.Chats = repo, repo
	svc.Access = access{"owner": {"p1": app.RoleOwner}}
	task, err := svc.CreateTask(t.Context(), "p1", "Chat", "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/tasks/" + task.ID + "/chat/turns/t1/live?toolsAfter="
	if code := call(t, srv, "owner", http.MethodGet, path+"-1", "", nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("negative cursor: %d", code)
	}
	if code := call(t, srv, "owner", http.MethodGet, path+"abc", "", nil); code != http.StatusUnprocessableEntity {
		t.Fatalf("not a number: %d", code)
	}
}

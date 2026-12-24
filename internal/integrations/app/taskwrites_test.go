package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// KIN-649: agents add tasks and comments and move tasks, through the outbox.

type editors map[string]bool // "project/user"

func (e editors) CanEditIssues(_ context.Context, projectID, userID string) (bool, error) {
	return userID == owner.UserID || e[projectID+"/"+userID], nil
}

type writesEnv struct {
	*readsEnv
	writes  *app.TaskWrites
	sync    *app.IssueSync
	editors editors
	offline bool // nothing is delivered
	sent    []messaging.Message
}

func newWritesEnv(t *testing.T) *writesEnv {
	t.Helper()
	e := &writesEnv{readsEnv: newReadsEnv(t), editors: editors{"p1/bob1": true}}
	client := e.board.Source.(interface {
		app.SyncClient
		app.IssueClient
		app.BoardIssueSource
	})
	e.sync = &app.IssueSync{Connection: e.svc, Client: client, Outbox: e.out, Store: e.repo, Issues: client,
		Tx: db.Transactor{DB: e.db}, Now: func() time.Time { return e.now }}
	moves := &app.IssueMoves{Boards: e.boards, Store: e.repo, Movers: e.editors, Writer: e.sync, Source: client}
	e.sync.Moves = moves
	issues := &app.IssueWriter{Connection: e.svc, Client: client, Outbox: e.out, Topic: app.TopicAgentCreateIssue}
	e.writes = &app.TaskWrites{Boards: e.boards, Movers: e.editors, Store: e.repo, Articles: e.articles, Sync: e.sync,
		Moves: moves, Issues: issues, Wait: time.Second}
	issues.OnCreated, issues.OnFailed = e.writes.OnCreated, e.writes.OnFailed
	e.sync.OnAgentRefused = e.writes.OnRefusedComment
	e.writes.Pause = func(ctx context.Context) error { e.pump(t); return nil }
	e.reads.Writes = e.writes
	e.yt.Add(
		youtracktest.Issue{ID: "SHOP-1", Summary: "Pay by card", State: "Open", Updated: 2},
		youtracktest.Issue{ID: "SHOP-2", Summary: "Gateway", State: "Open", Updated: 1,
			Comments: []youtracktest.Comment{{Text: "The acquirer contract ends in March and will not be renewed.", Limited: true}}},
	)
	e.cycle(t)
	return e
}

// pump delivers what waits in the outbox; the sent messages stay at hand to be delivered again.
func (e *writesEnv) pump(t *testing.T) {
	t.Helper()
	if e.offline {
		return
	}
	for _, m := range e.out.take(app.TopicYouTrackWrite) {
		e.sent = append(e.sent, m)
		_ = e.sync.HandleWrite(t.Context(), messaging.Delivery{Topic: m.Topic, Key: m.Key, Payload: m.Payload, Attempt: 1})
	}
	for _, m := range e.out.take(app.TopicAgentCreateIssue) {
		e.sent = append(e.sent, m)
		_ = e.writes.HandleCreate(t.Context(), messaging.Delivery{Topic: m.Topic, Key: m.Key, Payload: m.Payload, Attempt: 1})
	}
}

func (e *writesEnv) comments(id string) []youtracktest.Comment { return e.yt.Issue(id).Comments }

func TestAgentCreateIsDeliveredOnceHoweverOftenAsked(t *testing.T) {
	t.Parallel()
	e := newWritesEnv(t)
	first, err := e.writes.Create(t.Context(), owner, "p1", "Add refunds", "Full and partial.\n"+secretText(), "")
	if err != nil || first.Status != domain.AgentApplied || first.Key != "SHOP-3" || first.Repeated {
		t.Fatalf("%+v %v", first, err)
	}
	made := e.yt.Issue("SHOP-3")
	if made.Summary != "Add refunds" || !strings.Contains(made.Description, "on behalf of owner") || strings.Contains(made.Description, "ghp_") {
		t.Fatalf("%+v", made)
	}
	again, err := e.writes.Create(t.Context(), owner, "p1", "Add refunds", "Full and partial.\n"+secretText(), "")
	if err != nil || again.Status != domain.AgentApplied || again.Key != "SHOP-3" || !again.Repeated {
		t.Fatalf("%+v %v", again, err)
	}
	// The outbox delivers the message once more: a lost answer.
	for _, m := range e.sent {
		if err := e.writes.HandleCreate(t.Context(), messaging.Delivery{Topic: m.Topic, Key: m.Key, Payload: m.Payload, Attempt: 2}); err != nil {
			t.Fatal(err)
		}
	}
	if e.yt.Seen("POST /api/issues ") != 1 {
		t.Fatalf("created %d times", e.yt.Seen("POST /api/issues "))
	}
	other, err := e.writes.Create(t.Context(), owner, "p1", "Add refunds", "Full and partial.\n"+secretText(), "once-more-1")
	if err != nil || other.Key != "SHOP-4" {
		t.Fatalf("a new request key: %+v %v", other, err)
	}
	if a := e.audit.dump(); !strings.Contains(a, app.KindAgentTaskCreate) || strings.Contains(a, "partial") {
		t.Fatalf("audit %s", a)
	}
}

func TestAgentCommentIsQueuedUntilDeliveredAndNeverDoubled(t *testing.T) {
	t.Parallel()
	e := newWritesEnv(t)
	e.offline, e.writes.Wait = true, 20*time.Millisecond
	r, err := e.writes.Comment(t.Context(), bob, "p1", "shop-1", "Checked the totals.", "")
	if err != nil || r.Status != domain.AgentQueued || r.Key != "SHOP-1" {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err = e.writes.Comment(t.Context(), bob, "p1", "SHOP-1", "Checked the totals.", ""); err != nil || !r.Repeated || r.Status != domain.AgentQueued {
		t.Fatalf("%+v %v", r, err)
	}
	e.offline, e.writes.Wait = false, time.Second
	if r, err = e.writes.Comment(t.Context(), bob, "p1", "SHOP-1", "Checked the totals.", ""); err != nil || r.Status != domain.AgentApplied {
		t.Fatalf("%+v %v", r, err)
	}
	for _, m := range e.sent {
		if err := e.sync.HandleWrite(t.Context(), messaging.Delivery{Topic: m.Topic, Key: m.Key, Payload: m.Payload, Attempt: 2}); err != nil {
			t.Fatal(err)
		}
	}
	if c := e.comments("SHOP-1"); len(c) != 1 || !strings.Contains(c[0].Text, "on behalf of bob") {
		t.Fatalf("%+v", c)
	}
}

func TestAgentWriteRefusalOfYouTrackIsToldWithItsReason(t *testing.T) {
	t.Parallel()
	e := newWritesEnv(t)
	e.yt.Do(func(s *youtracktest.Server) {
		s.Status["POST /api/issues"] = http.StatusForbidden
	})
	for name, write := range map[string]func() (app.TaskWriteResult, error){
		"comment": func() (app.TaskWriteResult, error) {
			return e.writes.Comment(t.Context(), owner, "p1", "SHOP-1", "No.", "")
		},
		"create": func() (app.TaskWriteResult, error) { return e.writes.Create(t.Context(), owner, "p1", "No", "", "") },
	} {
		r, err := write()
		if err != nil || r.Status != domain.AgentRefused || r.Reason != "unauthorized" {
			t.Errorf("%s: %+v %v", name, r, err)
		}
	}
	if !strings.Contains(e.audit.dump(), app.KindAgentRefused) {
		t.Error("refusals are not audited")
	}
	// Allowed again: the same request is made anew.
	e.yt.Do(func(s *youtracktest.Server) { clear(s.Status) })
	if r, err := e.writes.Comment(t.Context(), owner, "p1", "SHOP-1", "No.", ""); err != nil || r.Status != domain.AgentApplied || r.Repeated {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestAgentStageComesFromTheFieldAndNeverCloses(t *testing.T) {
	t.Parallel()
	e := newWritesEnv(t)
	r, err := e.writes.SetStage(t.Context(), bob, "p1", "SHOP-1", "in progress")
	if err != nil || r.Status != domain.AgentApplied || r.Stage != "In Progress" || e.yt.Issue("SHOP-1").State != "In Progress" {
		t.Fatalf("%+v %v %s", r, err, e.yt.Issue("SHOP-1").State)
	}
	if r, err = e.writes.SetStage(t.Context(), bob, "p1", "SHOP-1", "In Progress"); err != nil || !r.Repeated || r.Status != domain.AgentApplied {
		t.Fatalf("%+v %v", r, err)
	}
	for stage, code := range map[string]string{"Done": "closes_task", "No such": "state_unknown", "{Open}": "state_unknown"} {
		var v *domain.ValidationError
		if _, err := e.writes.SetStage(t.Context(), bob, "p1", "SHOP-1", stage); !errors.As(err, &v) || v.Code != code {
			t.Errorf("%s: %v, want %s", stage, err, code)
		}
	}
	e.yt.Do(func(s *youtracktest.Server) {
		s.Refuse = func(*youtracktest.Issue, string) string { return "Assign the task first" }
	})
	r, err = e.writes.SetStage(t.Context(), bob, "p1", "SHOP-1", "Open")
	if err != nil || r.Status != domain.AgentRefused || r.Reason == "" || r.Detail != "Assign the task first" || r.Notice == "" {
		t.Fatalf("%+v %v", r, err)
	}
	if !strings.Contains(e.audit.dump(), app.KindAgentTaskStage) {
		t.Error("the move is not audited as the agent's")
	}
}

func TestAgentWritesKeepTheScreensRights(t *testing.T) {
	t.Parallel()
	e := newWritesEnv(t)
	ops := map[string]app.Operation{}
	for _, o := range e.reads.Operations() {
		ops[o.Name] = o
	}
	comment := ops["tracker_comment"]
	if !comment.Action || !ops["tracker_create"].Action || !ops["tracker_set_stage"].Action || ops["tracker_task"].Action {
		t.Fatalf("%+v", ops)
	}
	only := func(id string) app.Scope { return func(p string) bool { return p == id } }
	args := func(projectID, key string) json.RawMessage {
		b, _ := json.Marshal(map[string]string{"projectId": projectID, "key": key, "text": "hi there"})
		return b
	}
	for name, c := range map[string]struct {
		who   auth.Principal
		scope app.Scope
		args  json.RawMessage
		want  error
	}{
		"outside the token's scope": {owner, only("p2"), args("p1", "SHOP-1"), domain.ErrNotFound},
		"no scope":                  {owner, nil, args("p1", "SHOP-1"), domain.ErrNotFound},
		"outsider":                  {auth.Principal{UserID: "eve"}, only("p1"), args("p1", "SHOP-1"), domain.ErrNotFound},
		"another project's key":     {owner, only("p1"), args("p1", "OTHER-1"), domain.ErrOtherProject},
		"unknown key":               {owner, only("p1"), args("p1", "SHOP-99"), domain.ErrIssueNotFound},
	} {
		if _, err := comment.Call(t.Context(), c.who, c.scope, c.args); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	delete(e.editors, "p1/bob1")
	if _, err := comment.Call(t.Context(), bob, only("p1"), args("p1", "SHOP-1")); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("no right to edit: %v", err)
	}
	e.editors["p1/bob1"] = true
	if _, err := e.boards.SetAccess(t.Context(), owner, "p1", "owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := comment.Call(t.Context(), bob, only("p1"), args("p1", "SHOP-1")); !errors.Is(err, app.ErrBoardClosed) {
		t.Errorf("closed board: %v", err)
	}
	e.writes.Allow = func(string) bool { return false }
	if _, err := e.writes.Create(t.Context(), owner, "p1", "x", "", ""); !errors.Is(err, app.ErrWritesLimited) {
		t.Errorf("limit: %v", err)
	}
	if len(e.comments("SHOP-1")) != 0 || e.yt.Seen("POST /api/issues") != 0 {
		t.Error("something was written")
	}
}

func TestAgentCommentIsNotPostedOnceTheIssueIsGone(t *testing.T) {
	t.Parallel()
	e := newWritesEnv(t)
	e.offline, e.writes.Wait = true, 20*time.Millisecond
	if _, err := e.writes.Comment(t.Context(), owner, "p1", "SHOP-1", "Later.", ""); err != nil {
		t.Fatal(err)
	}
	e.yt.Do(func(s *youtracktest.Server) { delete(s.Issues, "SHOP-1") })
	e.offline = false
	e.pump(t)
	r, err := e.writes.Comment(t.Context(), owner, "p1", "SHOP-1", "Later.", "")
	if err != nil || r.Status != domain.AgentRefused {
		t.Fatalf("%+v", r)
	}
}

func TestAgentWritesDoNotRepeatWhatOnlySomePeopleSee(t *testing.T) {
	t.Parallel()
	e := newWritesEnv(t)
	v, err := e.reads.Task(t.Context(), owner, "p1", "SHOP-2")
	if err != nil || len(v.Comments) != 1 || !v.Comments[0].Restricted {
		t.Fatalf("%+v %v", v, err)
	}
	quote := "FYI: the acquirer contract ends in March and will not be renewed"
	var bad *domain.ValidationError
	for name, write := range map[string]func(context.Context) (app.TaskWriteResult, error){
		"another task": func(ctx context.Context) (app.TaskWriteResult, error) {
			return e.writes.Comment(ctx, owner, "p1", "SHOP-1", quote, "")
		},
		"its own task": func(ctx context.Context) (app.TaskWriteResult, error) {
			return e.writes.Comment(ctx, owner, "p1", "SHOP-2", quote, "")
		},
		"a new task": func(ctx context.Context) (app.TaskWriteResult, error) {
			return e.writes.Create(ctx, owner, "p1", "Contract", quote, "")
		},
	} {
		if _, err := write(t.Context()); !errors.As(err, &bad) || bad.Code != "restricted_quote" {
			t.Errorf("%s: %v", name, err)
		}
	}
	// The user said so in their own words.
	r, err := e.writes.Comment(app.ConfirmRestrictedCopy(t.Context()), owner, "p1", "SHOP-1", quote, "")
	if err != nil || r.Status != domain.AgentApplied {
		t.Fatalf("%+v %v", r, err)
	}
}

package main

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	orchdb "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"

	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// KIN-652: the main chat works over every project of the person, through the real operations of the tracker.

// ask writes in the person's main chat, answers as the model would and returns the prompt and the message's actions.
func (c chatEnv) ask(t *testing.T, p auth.Principal, words, answer string) (orchapp.PlaceRequest, []orchdomain.ActionRecord) {
	t.Helper()
	ctx := t.Context()
	chat := orchdomain.MainChat(p.UserID)
	m, err := c.svc.PostMessage(ctx, p, chat, words)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.runs.Kick(ctx, p, chat); err != nil {
		t.Fatal(err)
	}
	c.runs.Wait()
	req := c.pl.last
	if err := c.runs.Complete(ctx, req.StepID, "r1", req.Fence, answer, "sess"); err != nil {
		t.Fatal(err)
	}
	c.runs.Wait()
	return req, c.actionsOf(t, p, m.ID)
}

func (c chatEnv) actionsOf(t *testing.T, p auth.Principal, messageID string) []orchdomain.ActionRecord {
	t.Helper()
	all, _, err := c.svc.Actions(t.Context(), p, orchdomain.MainChat(p.UserID), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []orchdomain.ActionRecord
	for _, a := range slices.Backward(all) {
		if a.MessageID == messageID {
			out = append(out, a)
		}
	}
	return out
}

func TestMainChatWorksOverEveryProject(t *testing.T) {
	t.Parallel()
	c := newChatEnv(t, newAcceptanceEnv(t, 0))
	ctx := t.Context()
	write := c.e.trk.TaskReads.Writes
	alpha, err := write.Create(ctx, ownerP, "p1", "Fix the shopping cart", "Totals are wrong.", "")
	if err != nil {
		t.Fatal(err)
	}
	beta, err := write.Create(ctx, ownerP, "p2", "Repair the login form", "The button does nothing.", "")
	if err != nil {
		t.Fatal(err)
	}

	// A key names its project; the prompt tells of both projects.
	req, _ := c.ask(t, ownerP, "what is in "+beta.Key, `{"reply":"The button.","actions":[]}`)
	if req.ProjectID != "" || req.OwnerID != ownerP.UserID || !slices.Equal(req.Projects, []string{"p1", "p2"}) {
		t.Fatalf("%+v", req)
	}
	for _, want := range []string{"project=p1 name=Alpha", "project=p2 name=Beta", "The button does nothing.", "Fix the shopping cart"} {
		if !strings.Contains(req.Prompt, want) {
			t.Fatal(want, req.Prompt)
		}
	}

	// A comment goes to the project of the key.
	_, acts := c.ask(t, ownerP, "comment "+beta.Key+": checked it on the phone",
		`{"reply":"ok","actions":[{"type":"comment_issue","key":"`+beta.Key+`","text":"checked it on the phone"}]}`)
	if len(acts) != 1 || acts[0].Status != orchdomain.StatusApplied || acts[0].ProjectID != "p2" || acts[0].Issue == nil ||
		acts[0].Issue.Title != "Repair the login form" {
		t.Fatalf("%+v", acts)
	}
	v, err := c.e.trk.TaskReads.Task(ctx, ownerP, "p2", beta.Key)
	if err != nil || len(v.Comments) != 1 {
		t.Fatalf("%+v %v", v, err)
	}

	// A project named in words.
	_, acts = c.ask(t, ownerP, "create a task in Beta to add refunds",
		`{"reply":"ok","actions":[{"type":"create_issue","title":"Add refunds","project":"p1"}]}`)
	if len(acts) != 1 || acts[0].Status != orchdomain.StatusApplied || acts[0].ProjectID != "p2" {
		t.Fatalf("%+v", acts)
	}

	// No project named: a card per project, and one tap files it in that one alone.
	_, acts = c.ask(t, ownerP, "create a task add export",
		`{"reply":"which project?","actions":[{"type":"create_issue","title":"Add export"}]}`)
	if len(acts) != 2 || acts[0].Status != orchdomain.StatusPending || acts[1].Status != orchdomain.StatusPending ||
		acts[0].ProjectID != "p1" || acts[1].ProjectID != "p2" {
		t.Fatalf("%+v", acts)
	}
	chat := orchdomain.MainChat(ownerP.UserID)
	done, err := c.svc.Confirm(ctx, ownerP, chat, acts[1].ID, orchapp.Seen{PayloadHash: acts[1].PayloadHash})
	if err != nil || done.Status != orchdomain.StatusApplied || done.Issue == nil || done.Issue.Title != "Add export" {
		t.Fatalf("%+v %v", done, err)
	}
	if left := c.actionsOf(t, ownerP, acts[0].MessageID); left[0].Status != orchdomain.StatusDismissed {
		t.Fatalf("%+v", left)
	}

	// A title is looked for in every project.
	_, acts = c.ask(t, ownerP, "move the login form task to In Progress",
		`{"reply":"ok","actions":[{"type":"set_stage","key":"`+beta.Key+`","stage":"In Progress"}]}`)
	if len(acts) != 1 || acts[0].ProjectID != "p2" {
		t.Fatalf("%+v", acts)
	}

	// A project the person cannot reach is refused and audited; nothing of the model's text is kept.
	_, acts = c.ask(t, ownerP, "create a task add secrets", `{"reply":"ok","actions":[{"type":"create_task","title":"Add secrets","project":"p9"}]}`)
	if len(acts) != 1 || acts[0].Status != orchdomain.StatusRejected || acts[0].Reason != orchdomain.ReasonOtherProject ||
		acts[0].ProjectID != "" || acts[0].Payload != "" {
		t.Fatalf("%+v", acts)
	}
	var audited int
	if err := c.e.cp.inst.DB.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM audit_events WHERE kind = 'orchestrator.action_rejected' AND project_id = 'p9'`).Scan(&audited); err != nil || audited != 1 {
		t.Fatal(audited, err)
	}

	// The project chats know nothing of it.
	for _, p := range []string{"p1", "p2"} {
		msgs, _, err := c.svc.Messages(ctx, ownerP, p, 0, 0)
		recs, _, err2 := c.svc.Actions(ctx, ownerP, p, 0, 0)
		if err != nil || err2 != nil || len(msgs) != 0 || len(recs) != 0 {
			t.Fatal(p, msgs, recs, err, err2)
		}
	}
	if alpha.Key == beta.Key {
		t.Fatal("keys meet")
	}
}

// Losing the right to a project takes it out of the chat: its cards, its answers and what the model is told.
func TestMainChatForgetsAProjectThePersonLost(t *testing.T) {
	t.Parallel()
	c := newChatEnv(t, newAcceptanceEnv(t, 0))
	ctx := t.Context()
	admin := auth.Principal{UserID: "u-admin", Login: "admin"}
	chat := orchdomain.MainChat(admin.UserID)
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('u-admin', 'admin', 'h', 'user', '2026-11-25T00:00:00Z')",
		"INSERT INTO project_memberships(project_id, user_id, role, created_at) VALUES ('p1', 'u-admin', 'project_admin', '2026-11-25T00:00:00Z')",
		"INSERT INTO project_memberships(project_id, user_id, role, created_at) VALUES ('p2', 'u-admin', 'project_admin', '2026-11-25T00:00:00Z')",
	} {
		if _, err := c.e.cp.inst.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	// The owner's conversation is not the admin's.
	c.ask(t, ownerP, "owner secret words", `{"reply":"owner secret answer"}`)
	_, acts := c.ask(t, admin, "create a task add export", `{"reply":"In Beta or Alpha?","actions":[{"type":"create_task","title":"Add export"}]}`)
	msgs, _, err := c.svc.Messages(ctx, admin, chat, 0, 0)
	if err != nil || len(msgs) != 2 || len(acts) != 2 {
		t.Fatal(msgs, acts, err)
	}
	if _, _, err := c.svc.Messages(ctx, admin, orchdomain.MainChat(ownerP.UserID), 0, 0); err != orchdomain.ErrNotFound { //nolint:errorlint // exact
		t.Fatal(err)
	}

	if _, err := c.e.cp.inst.DB.ExecContext(ctx, "DELETE FROM project_memberships WHERE project_id = 'p2' AND user_id = 'u-admin'"); err != nil {
		t.Fatal(err)
	}
	msgs, _, err = c.svc.Messages(ctx, admin, chat, 0, 0)
	if err != nil || len(msgs) != 2 || msgs[0].Notice.Code != orchdomain.NoticeWithheld || strings.Contains(msgs[0].Text, "Beta") ||
		msgs[1].Text != "create a task add export" {
		t.Fatalf("%+v %v", msgs, err)
	}
	left := c.actionsOf(t, admin, acts[0].MessageID)
	if len(left) != 1 || left[0].ProjectID != "p1" {
		t.Fatalf("%+v", left)
	}
	if _, err := c.svc.Confirm(ctx, admin, chat, acts[1].ID, orchapp.Seen{PayloadHash: acts[1].PayloadHash}); err != orchdomain.ErrNotFound { //nolint:errorlint // exact
		t.Fatal(err)
	}
	req, _ := c.ask(t, admin, "what now", `{"reply":"nothing"}`)
	if !slices.Equal(req.Projects, []string{"p1"}) || strings.Contains(req.Prompt, "Beta") || req.Session.ID != "" {
		t.Fatalf("%+v", req)
	}

	// Without any project there is no chat; the history stays for when the right is back. It goes with the account.
	if _, err := c.e.cp.inst.DB.ExecContext(ctx, "DELETE FROM project_memberships WHERE user_id = 'u-admin'"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.svc.Messages(ctx, admin, chat, 0, 0); err != orchdomain.ErrNotFound { //nolint:errorlint // exact
		t.Fatal(err)
	}
	if _, err := c.e.cp.inst.DB.ExecContext(ctx, "DELETE FROM users WHERE id = 'u-admin'"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := c.e.cp.inst.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM orchestrator_messages WHERE owner_id = 'u-admin'`).Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

// What could carry one project's text into another, or act on a task the words do not name, waits for a tap. A name that
// fits tasks of several projects is a choice between them.
func TestMainChatHoldsWhatTheOwnerDidNotName(t *testing.T) {
	t.Parallel()
	c := newChatEnv(t, newAcceptanceEnv(t, 0))
	ctx := t.Context()
	write := c.e.trk.TaskReads.Writes
	var keys []string
	for _, p := range []string{"p1", "p2"} {
		v, err := write.Create(ctx, ownerP, p, "Update the payment page", "", "")
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, v.Key)
	}
	task, err := c.e.cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p2", Title: "Background job"})
	if err != nil {
		t.Fatal(err)
	}

	_, acts := c.ask(t, ownerP, "comment the payment page task: checked today",
		`{"reply":"which one?","actions":[{"type":"comment_issue","key":"`+keys[0]+`","text":"checked today"}]}`)
	if len(acts) != 2 || acts[0].Status != orchdomain.StatusPending || acts[1].Status != orchdomain.StatusPending ||
		acts[0].ProjectID == acts[1].ProjectID {
		t.Fatalf("%+v", acts)
	}

	_, acts = c.ask(t, ownerP, "pause what runs",
		`{"reply":"?","actions":[{"type":"pause_task","taskId":"`+task.ID+`"},{"type":"note_task","taskId":"`+task.ID+`","text":"Secret plan of Alpha"}]}`)
	if len(acts) != 2 || acts[0].Status != orchdomain.StatusPending || acts[1].Status != orchdomain.StatusPending || acts[0].ProjectID != "p2" {
		t.Fatalf("%+v", acts)
	}
	_, acts = c.ask(t, ownerP, "note "+task.ID+": use the sandbox",
		`{"reply":"ok","actions":[{"type":"note_task","taskId":"`+task.ID+`","text":"Secret plan of Alpha"}]}`)
	if len(acts) != 1 || acts[0].Status != orchdomain.StatusPending {
		t.Fatalf("%+v", acts)
	}
}

// Unanswered messages of a main chat are answered after a restart, and its history is pruned as a project's is.
func TestMainChatSurvivesARestartAndIsPruned(t *testing.T) {
	t.Parallel()
	c := newChatEnv(t, newAcceptanceEnv(t, 0))
	ctx := t.Context()
	chat := orchdomain.MainChat(ownerP.UserID)
	for i := range orchapp.MinKeepMessages + 5 {
		if _, err := c.svc.PostMessage(ctx, ownerP, chat, fmt.Sprint("message ", i)); err != nil {
			t.Fatal(err)
		}
	}
	restarted := &orchapp.Runs{Svc: c.svc, Placer: c.pl, Brief: orchestratorBrief{c.e.cp.inst.DB, c.e.cp.wf},
		Actors: orchestratorActors{shareAccounts{identitydb.NewUserRepository(c.e.cp.inst.DB)}}}
	if err := restarted.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	if c.pl.last.OwnerID != ownerP.UserID {
		t.Fatalf("%+v", c.pl.last)
	}
	if err := restarted.Complete(ctx, c.pl.last.StepID, "r1", c.pl.last.Fence, `{"reply":"all read"}`, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := c.e.cp.inst.DB.ExecContext(ctx, "INSERT INTO settings(key, value, updated_at) VALUES (?, ?, '2026-12-25T00:00:00Z')",
		orchdb.SettingKeepMessages, []byte(fmt.Sprint(orchapp.MinKeepMessages))); err != nil {
		t.Fatal(err)
	}
	r := &orchapp.Retention{Repo: orchdb.New(c.e.cp.inst.DB), Audit: c.svc.Audit, Tx: c.svc.Tx, Now: time.Now}
	if n, err := r.Purge(ctx); err != nil || n != 6 {
		t.Fatal(n, err)
	}
}

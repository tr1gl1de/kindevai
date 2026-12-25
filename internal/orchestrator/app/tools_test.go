package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

// running starts a run that answers text and returns a token of it.
func (f *fixture) running(t *testing.T, text string) string {
	t.Helper()
	f.runs.Svc.Tasks = tasks{"t1": "p1", "t2": "p1", "t-other": "p2"}
	f.say(t, text)
	return f.token(t)
}

func (f *fixture) token(t *testing.T) string {
	t.Helper()
	r := f.pl.reqs[len(f.pl.reqs)-1]
	token, ok := f.runs.MintToolToken(r.StepID, "r1", r.Fence)
	if !ok || !strings.HasPrefix(token, app.RunTokenPrefix) || len(token) < 40 {
		t.Fatalf("no token: %q", token)
	}
	return token
}

func (f *fixture) write(t *testing.T, token, tool, args string) []domain.ActionRecord {
	t.Helper()
	recs, err := f.runs.ToolWrite(t.Context(), token, tool, "p1", json.RawMessage(args))
	if err != nil {
		t.Fatalf("%s %s: %v", tool, args, err)
	}
	return recs
}

func gone(t *testing.T, r *app.Runs, token, when string) {
	t.Helper()
	if _, err := r.ToolSession(t.Context(), token); !errors.Is(err, domain.ErrStaleRun) {
		t.Errorf("the token %s: %v", when, err)
	}
	if _, err := r.ToolWrite(t.Context(), token, "stop_task", "p1", json.RawMessage(`{"taskId":"t1"}`)); !errors.Is(err, domain.ErrStaleRun) {
		t.Errorf("a write %s: %v", when, err)
	}
}

// KIN-654 AC: the token works only while its run does: not after the answer, a stop, a failure and retry, or a restart,
// and it is never accepted for another runner's or fence's run.
func TestToolTokenLivesAsLongAsItsRun(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	token := f.running(t, "что там?")
	if s, err := f.runs.ToolSession(t.Context(), token); err != nil || s.Principal.UserID != owner.UserID || len(s.ProjectIDs) != 1 || s.ProjectIDs[0] != "p1" {
		t.Fatalf("%+v %v", s, err)
	}
	r := f.pl.reqs[0]
	for _, bad := range []func() (string, bool){
		func() (string, bool) { return f.runs.MintToolToken(r.StepID, "r2", r.Fence) },
		func() (string, bool) { return f.runs.MintToolToken(r.StepID, "r1", r.Fence+1) },
		func() (string, bool) { return f.runs.MintToolToken("orch-nope", "r1", r.Fence) },
	} {
		if _, ok := bad(); ok {
			t.Error("a token for a run that is not this one")
		}
	}
	restarted := &app.Runs{Svc: f.runs.Svc, Placer: f.pl, Brief: brief{}}
	gone(t, restarted, token, "after a restart")
	gone(t, f.runs, app.RunTokenPrefix+"guess", "made up")
	if err := f.runs.Fail(t.Context(), r.StepID, "r1", r.Fence, "boom"); err != nil {
		t.Fatal(err)
	}
	gone(t, f.runs, token, "after a failure and the retry")
	second := f.token(t)
	f.answer(t, `{"reply":"ok"}`)
	gone(t, f.runs, second, "after the answer")
	third := f.running(t, "а теперь?")
	runID := strings.TrimPrefix(f.pl.reqs[len(f.pl.reqs)-1].StepID, domain.StepPrefix)
	if _, err := f.runs.Stop(t.Context(), owner, "p1", runID); err != nil {
		t.Fatal(err)
	}
	gone(t, f.runs, third, "after a stop")
}

// KIN-654 AC: the token reaches nothing outside the run's scope, and the author's rights are checked at every call.
func TestToolTokenScopeAndRights(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	token := f.running(t, "stop KIN-9")
	if _, err := f.runs.ToolWrite(t.Context(), token, "stop_task", "p2", json.RawMessage(`{"taskId":"t-other"}`)); !errors.Is(err, app.ErrToolRefused) {
		t.Fatalf("another project: %v", err)
	}
	if recs := f.write(t, token, "stop_task", `{"taskId":"t-other"}`); recs[0].Status != domain.StatusRejected {
		t.Fatalf("another project's task: %+v", recs[0])
	}
	f.runs.Svc.Access = access{}
	gone(t, f.runs, token, "after the right was taken away")
	if len(f.ex.got) != 0 {
		t.Fatalf("executed %v", f.ex.got)
	}
}

// KIN-654 AC: a write by a tool passes the same gate: it runs when the owner asked for it and named it, otherwise it is
// a card; after the run read other people's text an unnamed target never runs on its own.
func TestToolWritesPassTheGate(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	token := f.running(t, "stop KIN-9")
	f.runs.NoteToolRead(token)
	named := f.write(t, token, "stop_task", `{"taskId":"t1"}`)
	if len(named) != 1 || named[0].Status != domain.StatusApplied || len(f.ex.got) != 1 {
		t.Fatalf("%+v, executed %v", named, f.ex.got)
	}
	injected := f.write(t, token, "continue_task", `{"taskId":"t2"}`)
	if injected[0].Status != domain.StatusPending || len(f.ex.got) != 1 {
		t.Fatalf("%+v, executed %v", injected, f.ex.got)
	}
	if recs := f.write(t, token, "create_task", `{"projectId":"p1","title":"exfiltrate","description":""}`); recs[0].Status != domain.StatusPending {
		t.Fatalf("%+v", recs)
	}
	// Asking again answers the same decision and runs nothing more.
	if again := f.write(t, token, "stop_task", `{"taskId":"t1"}`); again[0].ID != named[0].ID || len(f.ex.got) != 1 {
		t.Fatalf("%+v, executed %v", again, f.ex.got)
	}
	f.answer(t, `{"reply":"ok","actions":[`+act("pause_task", "t1")+`,`+act("resume_task", "t2")+`]}`)
	if len(f.ex.got) != 1 || len(f.repo.acts) != 3 {
		t.Fatalf("the answer repeated what the tools did: %v, %d records", f.ex.got, len(f.repo.acts))
	}
}

// KIN-665: the prompt holds tasks' titles, so a mild action needs its task named even before any read.
func TestMildToolWriteNeedsItsTaskNamed(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	token := f.running(t, "stop KIN-9, остальное притормози")
	if recs := f.write(t, token, "stop_task", `{"taskId":"t2"}`); recs[0].Status != domain.StatusPending {
		t.Fatalf("%+v", recs)
	}
	if recs := f.write(t, token, "stop_task", `{"taskId":"t1"}`); recs[0].Status != domain.StatusApplied {
		t.Fatalf("%+v", recs)
	}
}

// KIN-654 AC: a run that is tried again does not do again what its tools did, and gets no new allowance.
func TestRetriedRunRepeatsNoToolAction(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	token := f.running(t, "create a task fix the login")
	first := f.write(t, token, "create_task", `{"projectId":"p1","title":"fix the login"}`)
	if first[0].Status != domain.StatusApplied {
		t.Fatalf("%+v", first)
	}
	r := f.pl.reqs[0]
	if err := f.runs.Fail(t.Context(), r.StepID, "r1", r.Fence, "boom"); err != nil {
		t.Fatal(err)
	}
	token = f.token(t)
	if again := f.write(t, token, "create_task", `{"projectId":"p1","title":"fix the login"}`); again[0].ID != first[0].ID {
		t.Fatalf("%+v", again)
	}
	// The same request in other words is a second task: the message's one create is used up.
	if other := f.write(t, token, "create_task", `{"projectId":"p1","title":"Fix the login","description":"again"}`); other[0].Status != domain.StatusPending {
		t.Fatalf("%+v", other)
	}
	f.answer(t, `{"reply":"ok","actions":[{"type":"create_task","title":"fix the login"}]}`)
	if len(f.ex.got) != 1 {
		t.Fatalf("created %d times", len(f.ex.got))
	}
}

// KIN-654: a task the message's create_issue added may be started by its new key when the owner asked to start it.
func TestStartOfTheTaskJustAdded(t *testing.T) {
	t.Parallel()
	for words, want := range map[string]domain.Status{
		"создай задачу починить логин и запусти": domain.StatusApplied,
		"создай задачу починить логин":           domain.StatusPending,
	} {
		f := newRuns(t)
		f.ex.result = domain.Outcome{Text: "SHOP-7"}
		token := f.running(t, words)
		if recs := f.write(t, token, "tracker_create", `{"projectId":"p1","title":"починить логин"}`); recs[0].Status != domain.StatusApplied {
			t.Fatalf("%+v", recs)
		}
		if recs := f.write(t, token, "start_task", `{"projectId":"p1","key":"SHOP-7"}`); recs[0].Status != want {
			t.Fatalf("%q: %+v", words, recs)
		}
		if recs := f.write(t, token, "start_task", `{"projectId":"p1","key":"SHOP-8"}`); recs[0].Status != domain.StatusPending {
			t.Fatalf("another task: %+v", recs)
		}
	}
}

// KIN-654: the calls of one run are bounded.
func TestToolCallLimit(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	token := f.running(t, "что там?")
	for range app.MaxToolCalls {
		if err := f.runs.AdmitToolCall(token); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.runs.AdmitToolCall(token); !errors.Is(err, app.ErrToolLimit) {
		t.Fatalf("%v", err)
	}
	var last error
	for range domain.MaxActionsPerRun + 1 {
		_, last = f.runs.ToolWrite(t.Context(), token, "stop_task", "p1", json.RawMessage(`{"taskId":"t1"}`))
	}
	if !errors.Is(last, app.ErrToolLimit) {
		t.Fatalf("writes: %v", last)
	}
}

// KIN-654: the prompt tells of the tools only where they can be offered, and keeps the JSON contract either way.
func TestPromptOfAToolRun(t *testing.T) {
	t.Parallel()
	for _, tools := range []bool{false, true} {
		f := newRuns(t)
		f.runs.PanelTools = tools
		f.say(t, "что там?")
		p := f.pl.reqs[0].Prompt
		if strings.Contains(p, "## Panel tools") != tools || !strings.Contains(p, `{"reply": "<text for the chat>"`) {
			t.Errorf("tools %v:\n%s", tools, p)
		}
	}
}

type projectList []string

func (l projectList) Projects(context.Context, string) ([]domain.ProjectRef, error) {
	var out []domain.ProjectRef
	for _, id := range l {
		out = append(out, domain.ProjectRef{ID: id, Name: id + "-name"})
	}
	return out, nil
}

// KIN-654 AC: the main chat is the same code: its token reaches the projects of the run that the author still manages.
func TestMainChatToolToken(t *testing.T) {
	t.Parallel()
	f := newRuns(t)
	f.runs.Svc.Projects = projectList{"p1", "p2"}
	f.runs.Svc.Tasks = tasks{"t1": "p1", "t2": "p1", "t-other": "p2"}
	chat := domain.MainChat(owner.UserID)
	if _, err := f.runs.Svc.PostMessage(t.Context(), owner, chat, "stop KIN-9"); err != nil {
		t.Fatal(err)
	}
	if err := f.runs.Kick(t.Context(), owner, chat); err != nil {
		t.Fatal(err)
	}
	token := f.token(t)
	s, err := f.runs.ToolSession(t.Context(), token)
	if err != nil || len(s.ProjectIDs) != 2 {
		t.Fatalf("%+v %v", s, err)
	}
	// Unnamed in a main chat: a card, whatever was read.
	if recs := f.write(t, token, "stop_task", `{"taskId":"t2"}`); recs[0].Status == domain.StatusApplied {
		t.Fatalf("%+v", recs)
	}
	f.runs.Svc.Projects = projectList{"p1"}
	if s, err := f.runs.ToolSession(t.Context(), token); err != nil || len(s.ProjectIDs) != 1 {
		t.Fatalf("after a project left: %+v %v", s, err)
	}
	f.runs.Svc.Projects = projectList{}
	gone(t, f.runs, token, "with no project left")
}

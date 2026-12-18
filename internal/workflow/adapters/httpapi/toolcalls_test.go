package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// stepTools is the runners context's tool events of every attempt: the same ones for each.
type stepTools []domain.ToolEvent

func (s stepTools) AttemptTools(context.Context, string, int64, int) ([]domain.ToolEvent, error) {
	return s, nil
}

// KIN-497 AC: the running turn's live view and the stored answer carry the turn's tool calls — name, summary, input,
// output as untrusted text, status, duration — and GET …/attempts/{fence}/tools gives a step attempt's calls to whoever
// may read its log (404 for an outsider).
func TestToolCallsAPI(t *testing.T) {
	t.Parallel()
	srv, svc := newServer(t)
	repo := svc.Repo.(*sqlite.Repository)
	svc.Discussion, svc.Chats = repo, repo
	svc.Access = access{"member": {"p1": "member"}, "guest": {"p1": ""}, "outsider": {"p2": app.RoleOwner}}
	at := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	svc.Tools = stepTools{
		{Seq: 1, ID: "a", Tool: "Bash", Input: `{"command":"<b>ls</b>"}`, At: at},
		{Seq: 2, Result: true, ID: "a", Output: "<script>x</script>", Failed: true, At: at.Add(1500 * time.Millisecond)},
		{Seq: 3, ID: "b", Tool: "Read", Input: `{"file_path":"a.go"}`, At: at.Add(2 * time.Second)},
	}
	ctx := t.Context()
	task, err := svc.CreateTask(ctx, "p1", "Chat", "", "member")
	if err != nil {
		t.Fatal(err)
	}
	var posted TaskChatPostedView
	if code := call(t, srv, "member", http.MethodPost, "/api/tasks/"+task.ID+"/chat/messages", `{"text":"Why?"}`, &posted); code != http.StatusAccepted {
		t.Fatalf("ask: %d", code)
	}
	turn, err := repo.ChatTurn(ctx, posted.Message.Turn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := turn.Start("r1", "claude", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveChatTurn(ctx, &turn); err != nil {
		t.Fatal(err)
	}
	var v ChatLiveView
	if code := call(t, srv, "guest", http.MethodGet, "/api/tasks/"+task.ID+"/chat/turns/"+turn.ID+"/live", "", &v); code != http.StatusOK ||
		v.Tools == nil || len(v.Tools.Calls) != 2 {
		t.Fatalf("live: %d %+v", code, v.Tools)
	}
	a, b := v.Tools.Calls[0], v.Tools.Calls[1]
	if a.Tool != "Bash" || a.Summary != "<b>ls</b>" || a.Input != `{"command":"<b>ls</b>"}` || a.Output != "<script>x</script>" ||
		a.Status != "failed" || a.DurationMs == nil || *a.DurationMs != 1500 || !a.At.Equal(at) {
		t.Fatalf("call a %+v", a)
	}
	if b.Status != "running" || b.DurationMs != nil || b.Output != "" {
		t.Fatalf("call b %+v", b)
	}

	if err := svc.CompleteChatAttempt(ctx, turn.StepID(), "r1", turn.Fence, domain.AgentReport{Result: "Because."}); err != nil {
		t.Fatal(err)
	}
	var th TaskChatView
	if code := call(t, srv, "member", http.MethodGet, "/api/tasks/"+task.ID+"/chat", "", &th); code != http.StatusOK || len(th.Messages) != 2 {
		t.Fatalf("chat: %d %+v", code, th)
	}
	if q, ans := th.Messages[0], th.Messages[1]; q.Tools != nil || ans.Tools == nil || len(ans.Tools.Calls) != 2 || ans.Tools.Calls[1].Status != "" {
		t.Fatalf("question tools %+v answer tools %+v", q.Tools, ans.Tools)
	}

}

// KIN-497 AC (task talk): GET …/steps/{step}/attempts/{fence}/tools gives a step attempt's calls to whoever may read
// its log, never cached; a stranger or another attempt gets 404; a bad fence 400.
func TestAttemptToolsAPI(t *testing.T) {
	t.Parallel()
	srv, svc := newServer(t)
	svc.Runners = onePool{}
	ctx := t.Context()
	var d DetailView
	call(t, srv, "owner", "POST", "/api/tasks", `{"projectId":"p1","title":"Tools"}`, &d)
	id := d.Task.ID
	call(t, srv, "owner", "POST", "/api/tasks/"+id+"/mock-run", `{"scenario":"fail"}`, nil)
	if err := svc.Schedule(ctx); err != nil {
		t.Fatal(err)
	}
	call(t, srv, "member", "GET", "/api/tasks/"+id, "", &d)
	s := d.Execution.Steps[0]
	if err := svc.StartStepAt(ctx, s.ID, "r1", s.Fence, time.Now(), "claude"); err != nil {
		t.Fatal(err)
	}
	path := "/api/tasks/" + id + "/steps/" + s.ID + "/attempts/" + strconv.FormatInt(s.Fence, 10) + "/tools"
	var v ToolCallsView
	if c := call(t, srv, "member", "GET", path, "", &v); c != http.StatusOK || v.Calls == nil || len(v.Calls) != 0 {
		t.Fatalf("without a log: %d %+v", c, v)
	}
	svc.Tools = stepTools{{ID: "a", Tool: "Edit", Input: `{"file_path":"a.go"}`, At: time.Now()}}
	if c := call(t, srv, "member", "GET", path, "", &v); c != http.StatusOK || len(v.Calls) != 1 || v.Calls[0].Status != "running" ||
		v.Calls[0].Summary != "a.go" {
		t.Fatalf("running: %d %+v", c, v)
	}
	if c := call(t, srv, "stranger", "GET", path, "", nil); c != http.StatusNotFound {
		t.Fatalf("stranger: %d", c)
	}
	if c := call(t, srv, "member", "GET", strings.Replace(path, "/attempts/", "/attempts/9", 1), "", nil); c != http.StatusNotFound {
		t.Fatalf("another attempt: %d", c)
	}
	if c := call(t, srv, "member", "GET", "/api/tasks/"+id+"/steps/"+s.ID+"/attempts/x/tools", "", nil); c != http.StatusUnprocessableEntity {
		t.Fatalf("bad fence: %d", c)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(auth.WithPrincipal(ctx, auth.Principal{UserID: "owner", Owner: true}), http.MethodGet, path, nil)
	mux := http.NewServeMux()
	(&Handler{Service: svc}).Register(mux)
	if mux.ServeHTTP(rec, req); rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d, Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}

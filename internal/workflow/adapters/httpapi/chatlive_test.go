package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// liveTurn is the runners context's windows: what the running turn's runner streamed.
type liveTurn struct {
	answer   app.ChatAnswerText
	thinking app.AttemptThinking
	after    [2]int64
}

func (l *liveTurn) Answer(_ string, _, after int64) (app.ChatAnswerText, bool) {
	l.after[0] = after
	return l.answer, true
}

func (l *liveTurn) Thinking(_ string, _, after int64) (app.AttemptThinking, bool) {
	l.after[1] = after
	return l.thinking, true
}

func (*liveTurn) Forget(string, int64) {}

// KIN-420 AC: GET …/chat/turns/{turn}/live streams the running turn's answer and its thinking apart, as untrusted text
// nobody caches, to whoever may read the task; an outsider gets 404; an ended turn says so (the stored chat stands).
func TestTaskChatLiveAPI(t *testing.T) {
	t.Parallel()
	srv, svc := newServer(t)
	repo := svc.Repo.(*sqlite.Repository)
	svc.Discussion, svc.Chats = repo, repo
	svc.Access = access{"member": {"p1": "member"}, "guest": {"p1": ""}, "outsider": {"p2": app.RoleOwner}}
	live := &liveTurn{answer: app.ChatAnswerText{Text: "<script>x</script> keeps", From: 4, Next: 28},
		thinking: app.AttemptThinking{State: app.ThinkingText, Text: "hm", Next: 2, Active: true}}
	svc.Answers, svc.Thinking = live, live
	ctx := t.Context()
	task, err := svc.CreateTask(ctx, "p1", "Chat", "", "member")
	if err != nil {
		t.Fatal(err)
	}
	var posted TaskChatPostedView
	if code := call(t, srv, "member", http.MethodPost, "/api/tasks/"+task.ID+"/chat/messages", `{"text":"Why?"}`, &posted); code != http.StatusAccepted {
		t.Fatalf("ask: %d", code)
	}
	path := "/api/tasks/" + task.ID + "/chat/turns/" + posted.Message.Turn.ID + "/live"
	var v ChatLiveView
	if code := call(t, srv, "guest", http.MethodGet, path, "", &v); code != http.StatusOK || v.Turn.State != "QUEUED" ||
		v.Answer.State != "waiting" || v.Answer.Text != "" {
		t.Fatalf("queued: %d %+v", code, v)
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
	v = ChatLiveView{}
	if code := call(t, srv, "guest", http.MethodGet, path+"?after=4&thinkingAfter=1", "", &v); code != http.StatusOK ||
		v.Turn.State != "RUNNING" || v.Answer != (ChatLiveAnswerView{State: "text", Text: "<script>x</script> keeps", From: 4, Next: 28}) ||
		v.Thinking != (ThinkingView{State: "text", Text: "hm", Next: 2, Active: true}) || live.after != [2]int64{4, 1} {
		t.Fatalf("running: %d %+v %v", code, v, live.after)
	}
	for _, bad := range []string{"?after=-1", "?thinkingAfter=x"} {
		if code := call(t, srv, "member", http.MethodGet, path+bad, "", nil); code != http.StatusBadRequest && code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: %d", bad, code)
		}
	}
	if code := call(t, srv, "outsider", http.MethodGet, path, "", nil); code != http.StatusNotFound {
		t.Fatalf("outsider: %d", code)
	}
	if code := call(t, srv, "member", http.MethodGet, "/api/tasks/"+task.ID+"/chat/turns/nope/live", "", nil); code != http.StatusNotFound {
		t.Fatalf("unknown turn: %d", code)
	}
	if err := turn.Answer(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := repo.SaveChatTurn(ctx, &turn); err != nil {
		t.Fatal(err)
	}
	v = ChatLiveView{}
	if code := call(t, srv, "member", http.MethodGet, path, "", &v); code != http.StatusOK || v.Turn.State != "ANSWERED" ||
		v.Answer.State != "ended" || v.Answer.Text != "" || v.Thinking.State != "ended" {
		t.Fatalf("answered: %d %+v", code, v)
	}
}

// KIN-420: polling the live answer faster than the limit allows is refused per user (429); another user is not held up.
func TestTaskChatLiveIsRateLimited(t *testing.T) {
	t.Parallel()
	_, svc := newServer(t)
	repo := svc.Repo.(*sqlite.Repository)
	svc.Discussion, svc.Chats = repo, repo
	svc.Access = access{"member": {"p1": "member"}, "guest": {"p1": ""}}
	now := time.Unix(1000, 0)
	mux := http.NewServeMux()
	(&Handler{Service: svc, LiveLimiter: ratelimit.New(ratelimit.Config{Burst: 2, Every: time.Second, MaxKeys: 10},
		func() time.Time { return now })}).Register(mux)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(auth.WithPrincipal(r.Context(), auth.Principal{UserID: r.Header.Get("X-User")}))
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	task, err := svc.CreateTask(t.Context(), "p1", "Chat", "", "member")
	if err != nil {
		t.Fatal(err)
	}
	var posted TaskChatPostedView
	if code := call(t, srv, "member", http.MethodPost, "/api/tasks/"+task.ID+"/chat/messages", `{"text":"Why?"}`, &posted); code != http.StatusAccepted {
		t.Fatalf("ask: %d", code)
	}
	path := "/api/tasks/" + task.ID + "/chat/turns/" + posted.Message.Turn.ID + "/live"
	for i, want := range []int{http.StatusOK, http.StatusOK, http.StatusTooManyRequests} {
		if code := call(t, srv, "member", http.MethodGet, path, "", nil); code != want {
			t.Fatalf("poll %d: %d", i, code)
		}
	}
	if code := call(t, srv, "guest", http.MethodGet, path, "", nil); code != http.StatusOK {
		t.Fatalf("another user: %d", code)
	}
	now = now.Add(time.Second)
	if code := call(t, srv, "member", http.MethodGet, path, "", nil); code != http.StatusOK {
		t.Fatalf("a second later: %d", code)
	}
}

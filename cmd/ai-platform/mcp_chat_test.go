package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	mcphttp "github.com/tr1gl1de/kindevai/internal/mcpserver/adapters/httpapi"
	chatops "github.com/tr1gl1de/kindevai/internal/operations/adapters/chat"
	"github.com/tr1gl1de/kindevai/internal/operations/adapters/panel"
	operations "github.com/tr1gl1de/kindevai/internal/operations/app"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
)

// KIN-702: an external agent asks a project's chat over MCP and follows the answer.

// chatServer serves /mcp to one external agent whose token acts for the Owner; the clock of its limits is now.
func chatServer(t *testing.T, c chatEnv, now func() time.Time) *mcpClient {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	ops := &operations.Service{Audit: mcpAudit{newAudit(c.e.cp.inst, logger).Service},
		Extensions: append(panelExtensions(c.e.trk, c.e.integ), chatops.New(c.runs, logger, now).Extensions()...),
		Panel:      &panel.Panel{Workflow: c.e.cp.wf, ProjectsService: &projectsapp.Service{Repo: projectsdb.New(c.e.cp.inst.DB), Now: time.Now}}}
	mux := http.NewServeMux()
	mcphttp.New(mcphttp.Handler{Operations: ops, Version: "test", Logger: logger,
		Authenticate: func(_ context.Context, token string) (operations.Subject, error) {
			return operations.Subject{Principal: ownerP, CanAct: true, ProjectIDs: []string{"p1"},
				Origin: operations.Origin{Via: "MCP", Ref: token, Name: "laptop"}}, nil
		}}, time.Now).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &mcpClient{t: t, base: srv.URL, token: "t1"}
}

func list(v any) []map[string]any {
	var out []map[string]any
	b, _ := json.Marshal(v)
	_ = json.Unmarshal(b, &out)
	return out
}

func TestExternalAgentAsksTheProjectChat(t *testing.T) {
	t.Parallel()
	c := newChatEnv(t, newAcceptanceEnv(t, 0))
	created, err := c.e.trk.TaskReads.Writes.Create(t.Context(), ownerP, "p1", "Fix the cart", "Totals are wrong.", "")
	if err != nil {
		t.Fatal(err)
	}
	cli := chatServer(t, c, time.Now)
	if chat := cli.must("get_project_chat", map[string]any{"projectId": "p1"}); chat["state"] != "idle" || len(list(chat["messages"])) != 0 {
		t.Fatalf("an empty chat: %v", chat)
	}
	question := map[string]any{"projectId": "p1", "text": "comment " + created.Key + ": check the totals, and add a task pay by card",
		"requestKey": "0b9b6f0e-4a53-4c0f-9a4e-2f6a7b8c9d01"}
	asked := cli.must("ask_project", question)
	c.runs.Wait()
	if again := cli.must("ask_project", question); again["messageId"] != asked["messageId"] || again["repeated"] != true {
		t.Fatalf("a retry posted again: %v %v", asked, again)
	}
	c.runs.Wait()
	poll := map[string]any{"projectId": "p1", "after": asked["cursor"]}
	if chat := cli.must("get_project_chat", poll); chat["state"] != "running" || len(list(chat["messages"])) != 0 {
		t.Fatalf("before the answer: %v", chat)
	}
	req := c.pl.last
	answer := `{"reply":"**Totals** are summed twice.","actions":[{"type":"comment_issue","key":"` + created.Key + `","text":"check the totals"},` +
		`{"type":"create_issue","title":"pay by card"}]}`
	if err := c.runs.Complete(t.Context(), req.StepID, "r1", req.Fence, answer, ""); err != nil {
		t.Fatal(err)
	}
	c.runs.Wait()
	chat := cli.must("get_project_chat", poll)
	got := list(chat["messages"])
	if len(got) != 1 || got[0]["from"] != "orchestrator" || got[0]["text"] != "**Totals** are summed twice." || chat["state"] != "answered" ||
		got[0]["repliesTo"] != asked["cursor"] || got[0]["toYou"] != true || chat["next"] != got[0]["cursor"] {
		t.Fatalf("the answer: %v", chat)
	}
	// Both actions, though the words name the task and the new title, wait for a person; nothing was written.
	cards := list(chat["cards"])
	if len(cards) != 2 {
		t.Fatalf("cards %v", cards)
	}
	for _, card := range cards {
		if card["status"] != string(orchdomain.StatusPending) || card["messageId"] != asked["messageId"] {
			t.Errorf("card %v", card)
		}
	}
	v, err := c.e.trk.TaskReads.Task(t.Context(), ownerP, "p1", created.Key)
	if err != nil || len(v.Comments) != 0 {
		t.Fatalf("%+v %v", v, err)
	}
	// People see in the chat who wrote it.
	msgs, _, err := c.svc.Messages(t.Context(), ownerP, "p1", 0, 0)
	if err != nil || len(msgs) != 2 || msgs[1].Origin != orchdomain.OriginMCP || !strings.HasPrefix(msgs[1].Text, "[via MCP: laptop] comment ") {
		t.Fatalf("%+v %v", msgs, err)
	}
	// Nothing confirms or dismisses a card over MCP.
	for _, name := range cli.tools() {
		if strings.Contains(name, "confirm") || strings.Contains(name, "dismiss") || strings.Contains(name, "card") {
			t.Errorf("tool %s", name)
		}
	}
	if _, msg := cli.call("answer_question", map[string]any{"taskId": cards[0]["id"], "questionId": cards[0]["id"], "option": "confirm"}); msg != "not found" {
		t.Fatalf("a card answered as a question: %q", msg)
	}
	for _, tool := range []string{"ask_project", "get_project_chat"} {
		args := map[string]any{"projectId": "p2"}
		if tool == "ask_project" {
			args["text"] = "hello"
		}
		if _, msg := cli.call(tool, args); msg != "not found" {
			t.Errorf("%s outside the token: %q", tool, msg)
		}
		args["projectId"] = orchdomain.MainChat(ownerP.UserID)
		if _, msg := cli.call(tool, args); msg != "not found" {
			t.Errorf("%s of the main chat: %q", tool, msg)
		}
	}
}

// People and agents share the chat: an agent tells the answer to its message from the others, also when nobody could
// answer it and somebody else was answered since.
func TestExternalAgentFindsItsOwnAnswer(t *testing.T) {
	t.Parallel()
	c := newChatEnv(t, newAcceptanceEnv(t, 0))
	cli := chatServer(t, c, time.Now)
	person := func(text string) {
		t.Helper()
		if _, err := c.svc.PostMessage(t.Context(), ownerP, "p1", text); err != nil {
			t.Fatal(err)
		}
		if err := c.runs.Kick(t.Context(), ownerP, "p1"); err != nil {
			t.Fatal(err)
		}
		c.runs.Wait()
	}
	answer := func(text string) {
		t.Helper()
		if err := c.runs.Complete(t.Context(), c.pl.last.StepID, "r1", c.pl.last.Fence, `{"reply":"`+text+`"}`, ""); err != nil {
			t.Fatal(err)
		}
		c.runs.Wait()
	}
	ask := func(text string) any {
		t.Helper()
		cursor := cli.must("ask_project", map[string]any{"projectId": "p1", "text": text})["cursor"]
		c.runs.Wait()
		return cursor
	}
	// told are the texts after the cursor that are about it, as the tool's description says to look for them.
	told := func(cursor any) (texts []string, last map[string]any) {
		t.Helper()
		for _, m := range list(cli.must("get_project_chat", map[string]any{"projectId": "p1", "after": cursor})["messages"]) {
			if m["toYou"] == true && m["repliesTo"].(float64) >= cursor.(float64) {
				texts, last = append(texts, m["text"].(string)), m
			}
		}
		return texts, last
	}

	person("person's first")
	first := ask("agent's first")
	answer("to the person")
	if got, _ := told(first); len(got) != 0 {
		t.Fatalf("the person's answer taken for the agent's: %v", got)
	}
	answer("to the agent")
	if got, _ := told(first); !slices.Equal(got, []string{"to the agent"}) {
		t.Fatalf("%v", got)
	}

	lost := ask("agent's second")
	for range orchapp.MaxAttempts {
		if err := c.runs.Fail(t.Context(), c.pl.last.StepID, "r1", c.pl.last.Fence, "boom"); err != nil {
			t.Fatal(err)
		}
		c.runs.Wait()
	}
	person("person's second")
	answer("to the person again")
	got, last := told(lost)
	if len(got) != orchapp.MaxAttempts || last["code"] != "run_failed" || last["retrying"] != false {
		t.Fatalf("%v, last %v", got, last)
	}
}

// Long messages and cards never make the chat unreadable: they are cut or left to the next page.
func TestLongChatStaysReadable(t *testing.T) {
	t.Parallel()
	c := newChatEnv(t, newAcceptanceEnv(t, 0))
	cli := chatServer(t, c, time.Now)
	long := strings.Repeat("<", 7900) // six bytes each in JSON
	for i := range 20 {
		if _, err := c.svc.PostMessage(t.Context(), ownerP, "p1", long); err != nil {
			t.Fatal(err)
		}
		payload := fmt.Sprintf(`{"type":"create_task","title":"task %d","text":"%s"}`, i, long)
		if _, err := c.svc.SubmitWith(t.Context(), ownerP, "p1", "", []byte(payload),
			func(*orchdomain.Action) (orchapp.Verdict, string) { return orchapp.VerdictHold, "" }); err != nil {
			t.Fatal(err)
		}
	}
	newest := cli.must("get_project_chat", map[string]any{"projectId": "p1"})
	if n := len(list(newest["messages"])); n == 0 || n == 20 || newest["hasEarlier"] != true {
		t.Fatalf("%d messages, earlier %v", n, newest["hasEarlier"])
	}
	cards := list(newest["cards"])
	if len(cards) == 0 || len(cards) == 20 || cards[0]["title"] != "task 19" || len(cards[0]["text"].(string)) > 1100 {
		t.Fatalf("%d cards, the first %v", len(cards), cards[0]["title"])
	}
	all, _, err := c.svc.Messages(t.Context(), ownerP, "p1", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Following from a cursor gives every message once, in order.
	var got []any
	after, want := all[len(all)-1].Seq, len(all)-1
	for range 20 {
		page := cli.must("get_project_chat", map[string]any{"projectId": "p1", "after": after})
		for _, m := range list(page["messages"]) {
			got = append(got, m["cursor"])
		}
		after = int64(page["next"].(float64))
		if page["more"] != true {
			break
		}
	}
	if len(got) != want || after != all[0].Seq {
		t.Fatalf("%d messages of %d, next %d", len(got), want, after)
	}
}

func TestQuestionsToTheChatAreLimited(t *testing.T) {
	t.Parallel()
	c := newChatEnv(t, newAcceptanceEnv(t, 0))
	now := time.Now()
	cli := chatServer(t, c, func() time.Time { return now })
	// asked counts the questions a token gets through until it is refused.
	asked := func(token string) int {
		t.Helper()
		cli.token = token
		for i := range 30 {
			if _, msg := cli.call("ask_project", map[string]any{"projectId": "p1", "text": fmt.Sprint("question ", i)}); msg != "" {
				if !strings.Contains(msg, "too many questions") {
					t.Fatal(msg)
				}
				return i
			}
		}
		return 30
	}
	if a, b := asked("t1"), asked("t2"); a != 10 || b != 9 && b != 10 {
		t.Fatalf("one token asked %d, another %d", a, b)
	}
	if n := asked("t3"); n != 0 {
		t.Fatalf("a third token of the same person asked %d more", n)
	}
	cli.must("get_project_chat", map[string]any{"projectId": "p1"})
	now = now.Add(time.Minute)
	if n := asked("t1"); n != 1 {
		t.Fatalf("a minute later: %d", n)
	}
	c.runs.Wait()
}

// The panel's own runs never get these tools: an answer cannot ask the chat again.
func TestRunsAreNotOfferedTheChat(t *testing.T) {
	t.Parallel()
	for _, name := range []string{chatops.Ask, chatops.Read} {
		if orchdomain.ToolAllowed(name) || slices.Contains(orchdomain.ToolNames(), name) || slices.Contains(agentToolNames, name) {
			t.Errorf("%s is offered to a run", name)
		}
	}
}

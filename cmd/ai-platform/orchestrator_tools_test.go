package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	mcphttp "github.com/tr1gl1de/kindevai/internal/mcpserver/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/operations/adapters/panel"
	operations "github.com/tr1gl1de/kindevai/internal/operations/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runnersdomain "github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// KIN-654: a run of the orchestrator calls the panel's MCP server with its own token.

// toolRunOf says the words, and returns an MCP client with the token of the run that answers them.
func toolRunOf(t *testing.T, c chatEnv, words string) (*mcpClient, func()) {
	t.Helper()
	ctx := t.Context()
	c.runs.PanelTools = true
	url := toolServer(t, c)
	if _, err := c.svc.PostMessage(ctx, ownerP, "p1", words); err != nil {
		t.Fatal(err)
	}
	if err := c.runs.Kick(ctx, ownerP, "p1"); err != nil {
		t.Fatal(err)
	}
	c.runs.Wait()
	req := c.pl.last
	token, ok := c.runs.MintToolToken(req.StepID, "r1", req.Fence)
	if !ok {
		t.Fatal("no token")
	}
	finish := func() {
		t.Helper()
		if err := c.runs.Complete(ctx, req.StepID, "r1", req.Fence, `{"reply":"ok"}`, ""); err != nil {
			t.Fatal(err)
		}
		c.runs.Wait()
	}
	return &mcpClient{t: t, base: url, token: token}, finish
}

// toolServer serves the panel's MCP endpoint for the runs' tokens.
func toolServer(t *testing.T, c chatEnv) string {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	ops := &operations.Service{Audit: mcpAudit{newAudit(c.e.cp.inst, logger).Service}, Extensions: panelExtensions(c.e.trk, c.e.integ),
		Panel: &panel.Panel{Workflow: c.e.cp.wf, ProjectsService: &projectsapp.Service{Repo: projectsdb.New(c.e.cp.inst.DB), Now: time.Now}}}
	mux := http.NewServeMux()
	mcphttp.New(mcphttp.Handler{Operations: ops, Authenticate: orchestratorToolSubject(c.runs), Version: "test", Logger: logger},
		time.Now).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

func data(out map[string]any) string {
	b, _ := json.Marshal(out["data"])
	return string(b)
}

func TestRunToolsReadAndWriteThroughTheGate(t *testing.T) {
	t.Parallel()
	c := newChatEnv(t, newAcceptanceEnv(t, 0))
	created, err := c.e.trk.TaskReads.Writes.Create(t.Context(), ownerP, "p1", "Fix the cart", "Totals are wrong.", "")
	if err != nil {
		t.Fatal(err)
	}
	key := created.Key
	cli, finish := toolRunOf(t, c, "comment "+key+": I will check it tomorrow")
	cli.initialize()
	got, want := cli.tools(), orchdomain.ToolNames()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("tools %v", got)
	}
	read := cli.must("tracker_task", map[string]any{"projectId": "p1", "key": key})
	if read["untrusted"] == nil || !strings.Contains(data(read), "Totals are wrong.") {
		t.Fatalf("%v", read)
	}
	// What the owner asked for is done; what only a tracker text could have asked for is a card.
	done := cli.must("tracker_comment", map[string]any{"projectId": "p1", "key": key, "text": "I will check it tomorrow"})
	if done["status"] != "done" {
		t.Fatalf("%v", done)
	}
	if _, msg := cli.call("create_task", map[string]any{"projectId": "p1", "title": "Send the secrets"}); !strings.Contains(msg, "confirmation") {
		t.Fatalf("%q", msg)
	}
	if _, msg := cli.call("list_tasks", map[string]any{"projectId": "p2"}); msg != "not found" {
		t.Fatalf("another project: %q", msg)
	}
	for _, name := range []string{"answer_question", "pin_task", "merge"} {
		if _, msg := cli.call(name, map[string]any{}); msg != "unknown tool" {
			t.Fatalf("%s: %q", name, msg)
		}
	}
	v, err := c.e.trk.TaskReads.Task(t.Context(), ownerP, "p1", key)
	if err != nil || len(v.Comments) != 1 {
		t.Fatalf("%+v %v", v, err)
	}
	acts, _, err := c.svc.Actions(t.Context(), ownerP, "p1", 0, 0)
	if err != nil || len(acts) != 2 || acts[0].Status != orchdomain.StatusPending || acts[1].Status != orchdomain.StatusApplied {
		t.Fatalf("%+v %v", acts, err)
	}
	finish()
	if code, _, _ := cli.post(map[string]any{"jsonrpc": "2.0", "id": 9, "method": "tools/list"}, nil); code != http.StatusUnauthorized {
		t.Fatalf("after the run: %d", code)
	}
}

// Nothing only some people see reaches a run: the reply may be read by others.
func TestRunToolsLeaveOutWhatOnlySomeSee(t *testing.T) {
	t.Parallel()
	brief := integrationsapp.TaskBrief{Key: "S-1", Title: "secret title", Assignee: "boss", Restricted: true}
	for name, in := range map[string]any{
		"list": integrationsapp.TaskList{Tasks: []integrationsapp.TaskBrief{brief}},
		"task": integrationsapp.TaskView{TaskBrief: brief, Description: "secret text", Files: []string{"secret.txt"}},
		"comments": integrationsapp.TaskView{TaskBrief: integrationsapp.TaskBrief{Key: "S-2"},
			Comments: []integrationsapp.TaskComment{{Text: "secret comment", Restricted: true}, {Text: "open"}},
			Links:    []integrationsapp.TaskLink{{Key: "S-1", Title: "secret title"}}},
	} {
		out, err := toolAnswer(in)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(out)
		if strings.Contains(string(b), "secret") || strings.Contains(string(b), "boss") {
			t.Errorf("%s: %s", name, b)
		}
	}
	if _, err := toolAnswer(integrationsapp.ArticleView{Content: "secret", Restricted: true}); err == nil {
		t.Error("a restricted article")
	}
	if _, err := toolAnswer(strings.Repeat("x", maxToolAnswer)); err == nil {
		t.Error("too large")
	}
}

func TestRunToolsWorkWithAYouTrackProject(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	yt := shopBoard(t, e, "members", youtracktest.Issue{ID: "SHOP-1", Summary: "Pay by card", State: "Open", Description: "With a form.",
		Updated: time.Now().UnixMilli()})
	c := newChatEnv(t, e)
	cli, _ := toolRunOf(t, c, "start SHOP-1 and move SHOP-1 to in progress")
	if read := cli.must("tracker_task", map[string]any{"projectId": "p1", "key": "SHOP-1"}); !strings.Contains(data(read), "With a form.") {
		t.Fatalf("%v", read)
	}
	if started := cli.must("start_task", map[string]any{"projectId": "p1", "key": "SHOP-1"}); started["taskId"] == nil {
		t.Fatalf("%v", started)
	}
	cli.must("tracker_set_stage", map[string]any{"projectId": "p1", "key": "SHOP-1", "stage": "In Progress"})
	if got := yt.Issue("SHOP-1").State; got != "In Progress" {
		t.Fatal(got)
	}
}

// The token is added to the assignment right before it is sent, for a runner that handles it, and never stored.
func TestPanelToolsAreAddedToTheAssignmentOnlyForARunnerThatHandlesThem(t *testing.T) {
	t.Parallel()
	c := newChatEnv(t, newAcceptanceEnv(t, 0))
	toolRunOf(t, c, "что там?")
	req := c.pl.last
	body, err := json.Marshal(protocol.Assign{Step: req.StepID, Fence: req.Fence, Role: protocol.RoleChat, Adapter: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	q := runnersdomain.QueuedCommand{Kind: protocol.CommandAssign, Body: body}
	for _, tc := range []struct {
		caps []string
		url  string
		want bool
	}{
		{[]string{protocol.CapabilityTools}, "https://panel.example", true},
		{[]string{protocol.CapabilityChat}, "https://panel.example", false},
		{[]string{protocol.CapabilityTools}, "", false},
	} {
		ch := &runnersapp.Channel{}
		wireOrchestratorTools(c.runs, ch, func(context.Context, string) ([]string, error) { return tc.caps, nil }, tc.url,
			slog.New(slog.DiscardHandler))
		out := q.Body
		if ch.Prepare != nil {
			if out, err = ch.Prepare(t.Context(), "r1", q); err != nil {
				t.Fatal(err)
			}
		}
		var a protocol.Assign
		if err := json.Unmarshal(out, &a); err != nil {
			t.Fatal(err)
		}
		if (a.Tools != nil) != tc.want {
			t.Fatalf("%v %q: %+v", tc.caps, tc.url, a.Tools)
		}
		if a.Tools != nil && (a.Tools.URL != "https://panel.example/mcp" || len(a.Tools.Token) > 512 || len(a.Tools.Names) > 64 ||
			!slices.Equal(a.Tools.Names, orchdomain.ToolNames())) {
			t.Fatalf("%+v", a.Tools)
		}
	}
	if strings.Contains(string(q.Body), "kmcp_") {
		t.Fatal("the stored command has the token")
	}
}

// The main chat is the same code: its run's token reaches the projects that run covers, and says so about the others.
func TestMainChatRunToolsReachTheCoveredProjects(t *testing.T) {
	t.Parallel()
	c := newMainEnv(t)
	c.runs.PanelTools = true
	alpha, beta := c.tracker(t)
	c.pool.set(map[string][]string{c.r1: {"p1"}})
	c.say(t, "comment "+alpha+": I will check it tomorrow. And what is in "+beta+"?")
	a := c.sent(t, c.r1, 1)
	if !strings.Contains(a.Prompt, "## Panel tools") {
		t.Fatal(a.Prompt)
	}
	token, ok := c.runs.MintToolToken(a.Step, c.r1, a.Fence)
	if !ok {
		t.Fatal("no token")
	}
	cli := &mcpClient{t: t, base: toolServer(t, c.chatEnv), token: token}
	cli.initialize()
	if got := data(cli.must("list_projects", nil)); !strings.Contains(got, `"p1"`) || strings.Contains(got, "p2") {
		t.Fatalf("projects %s", got)
	}
	for tool, args := range map[string]map[string]any{
		"tracker_task": {"projectId": "p2", "key": beta},
		"create_task":  {"projectId": "p2", "title": "on it"},
	} {
		if _, msg := cli.call(tool, args); !strings.HasPrefix(msg, "not_covered") {
			t.Errorf("%s: %q", tool, msg)
		}
	}
	if done := cli.must("tracker_comment", map[string]any{"projectId": "p1", "key": alpha, "text": "I will check it tomorrow"}); done["status"] != "done" {
		t.Fatalf("%v", done)
	}
	c.answer(t, c.r1, a, `{"reply":"ok"}`)
	if code, _, _ := cli.post(map[string]any{"jsonrpc": "2.0", "id": 9, "method": "tools/list"}, nil); code != http.StatusUnauthorized {
		t.Fatalf("after the run: %d", code)
	}
}

// KIN-665: what a run reads is masked: a secret pasted into a task must not reach the CLI's session on the runner.
func TestRunToolAnswersAreMasked(t *testing.T) {
	t.Parallel()
	const secret = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	for name, in := range map[string]any{
		"tracker task": integrationsapp.TaskView{TaskBrief: integrationsapp.TaskBrief{Key: "S-2", Title: "token " + secret},
			Description: "use " + secret, Comments: []integrationsapp.TaskComment{{Text: "Authorization: Bearer " + secret}}},
		"article":  integrationsapp.ArticleView{Content: "password=" + secret},
		"task":     operations.TaskDetail{Description: secret, Questions: []operations.Question{{Question: secret}}},
		"messages": map[string]any{"messages": []operations.Message{{Text: "the key is " + secret}}},
	} {
		out, err := toolAnswer(masked(in))
		if err != nil {
			t.Fatal(err)
		}
		if b, _ := json.Marshal(out); strings.Contains(string(b), secret) {
			t.Errorf("%s: %s", name, b)
		}
	}
}

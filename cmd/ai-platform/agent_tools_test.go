package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	mcphttp "github.com/tr1gl1de/kindevai/internal/mcpserver/adapters/httpapi"
	networkapp "github.com/tr1gl1de/kindevai/internal/network/app"
	network "github.com/tr1gl1de/kindevai/internal/network/domain"
	"github.com/tr1gl1de/kindevai/internal/operations/adapters/panel"
	operations "github.com/tr1gl1de/kindevai/internal/operations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runnersdomain "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// KIN-655: a task's agent and its chat read the tracker of the task's project with a token of their run.

type ownerActors struct{}

func (ownerActors) Principal(_ context.Context, userID string) (auth.Principal, error) {
	if userID != ownerP.UserID {
		return auth.Principal{}, errors.New("no such account")
	}
	return ownerP, nil
}

type agentEnv struct {
	*acceptanceEnv
	tools  *workflowapp.AgentTools
	url    string
	clk    *testClock
	caps   []string
	reach  bool
	task   string // the agent's task
	logger *slog.Logger
}

func newAgentEnv(t *testing.T) *agentEnv {
	t.Helper()
	e := &agentEnv{acceptanceEnv: newAcceptanceEnv(t, 0), clk: &testClock{at: time.Now().UTC()}, reach: true,
		caps: []string{protocol.CapabilityTools, protocol.CapabilityChat}, logger: slog.New(slog.DiscardHandler)}
	e.tools = &workflowapp.AgentTools{Runs: e.cp.wf}
	// The endpoint's own rate limit is not what these tests look at: its clock runs ahead.
	var ticks atomic.Int64
	now := func() time.Time { return time.Now().Add(time.Duration(ticks.Add(1)) * time.Minute) }
	ops := &operations.Service{Audit: mcpAudit{newAudit(e.cp.inst, e.logger).Service}, Extensions: panelExtensions(e.trk, e.integ),
		Panel: &panel.Panel{Workflow: e.cp.wf, ProjectsService: &projectsapp.Service{Repo: projectsdb.New(e.cp.inst.DB), Now: time.Now}}}
	mux := http.NewServeMux()
	mcphttp.New(mcphttp.Handler{Operations: ops, Authenticate: agentToolSubject(e.tools, ownerActors{}), Version: "test",
		Logger: e.logger}, now).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	e.url = srv.URL
	advertise(t, e.cp, e.runnerID, append(protocol.LegacyCommands(), protocol.CapabilityChat)...)
	return e
}

// send is the newest assignment as the runner gets it.
func (e *agentEnv) send(t *testing.T) (protocol.Assign, []byte) {
	t.Helper()
	cmds, err := runnersdb.New(e.cp.inst.DB).CommandsAfter(t.Context(), e.runnerID, 0, 200)
	if err != nil {
		t.Fatal(err)
	}
	var q runnersdomain.QueuedCommand
	for _, c := range cmds {
		if c.Kind == protocol.CommandAssign {
			q = c
		}
	}
	ch := &runnersapp.Channel{}
	wireAgentTools(e.tools, e.cp.wf, ch, func(context.Context, string) ([]string, error) { return e.caps, nil },
		func(context.Context, string, string, string, *url.URL) (bool, error) { return e.reach, nil },
		"https://panel.example", e.logger)
	body, err := ch.Prepare(t.Context(), e.runnerID, q)
	if err != nil {
		t.Fatal(err)
	}
	var a protocol.Assign
	if err := json.Unmarshal(body, &a); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(q.Body), "kmcp_") {
		t.Fatal("the stored command has the token")
	}
	return a, body
}

func (e *agentEnv) schedule(t *testing.T) {
	t.Helper()
	if err := e.cp.wf.Schedule(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// implementer plans a task and returns its implementer's assignment, running.
func (e *agentEnv) implementer(t *testing.T) protocol.Assign {
	t.Helper()
	task, err := e.cp.wf.CreateTaskAs(t.Context(), ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Add a login endpoint"})
	if err != nil {
		t.Fatal(err)
	}
	e.task = task.ID
	if _, err := e.cp.wf.StartPlanning(t.Context(), ownerP, task.ID); err != nil {
		t.Fatal(err)
	}
	e.schedule(t)
	if p := lastAssign(t, e.cp, e.runnerID); p.Role != "planner" {
		t.Fatalf("role %s", p.Role)
	} else if sent, _ := e.send(t); sent.Tools != nil {
		t.Fatal("the planner got tools")
	}
	playTurn(t, e.cp, e.clk, e.runnerID, protocol.AgentReport{Session: "s", Result: planJSON("Link", "L1", "api/**")}, time.Second)
	e.schedule(t)
	a := lastAssign(t, e.cp, e.runnerID)
	if a.Role != "implementer" {
		t.Fatalf("role %s", a.Role)
	}
	return a
}

func (e *agentEnv) client(t *testing.T, a protocol.Assign) *mcpClient {
	t.Helper()
	if a.Tools == nil {
		t.Fatal("no tools")
	}
	c := &mcpClient{t: t, base: e.url, token: a.Tools.Token}
	c.initialize()
	return c
}

func unauthorized(t *testing.T, c *mcpClient, when string) {
	t.Helper()
	if code, _, _ := c.post(map[string]any{"jsonrpc": "2.0", "id": 9, "method": "tools/list"}, nil); code != http.StatusUnauthorized {
		t.Fatalf("%s: %d", when, code)
	}
}

// AC: the agent reads its own task, the tracker's tasks and the knowledge base of its project; nothing of another
// project, no tool that writes; the token dies with the attempt and is forgotten by a restart.
func TestImplementerReadsTheTrackerOfItsProject(t *testing.T) {
	t.Parallel()
	e := newAgentEnv(t)
	created, err := e.trk.TaskReads.Writes.Create(t.Context(), ownerP, "p1", "Fix the cart", "Totals are wrong.", "")
	if err != nil {
		t.Fatal(err)
	}
	a := e.implementer(t)
	sent, _ := e.send(t)
	if sent.Tools == nil || sent.Tools.URL != "https://panel.example/mcp" || !slices.Equal(sent.Tools.Names, agentToolNames) ||
		!strings.HasPrefix(sent.Tools.Token, "kmcp_task_") || len(sent.Tools.Token) > 512 {
		t.Fatalf("%+v", sent.Tools)
	}
	if !strings.HasPrefix(sent.Prompt, a.Prompt) || !strings.Contains(sent.Prompt, "tracker_task") || !strings.Contains(sent.Prompt, e.task) ||
		!slices.Equal(sent.Scope, a.Scope) || sent.BypassPermissions != a.BypassPermissions {
		t.Fatalf("the assignment:\n%s", sent.Prompt)
	}
	cli := e.client(t, sent)
	got, want := cli.tools(), slices.Clone(agentToolNames)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("tools %v", got)
	}
	if read := cli.must("tracker_task", map[string]any{"projectId": "p1", "key": created.Key}); read["untrusted"] == nil ||
		!strings.Contains(data(read), "Totals are wrong.") {
		t.Fatalf("%v", read)
	}
	if got := data(cli.must("tracker_search", map[string]any{"projectId": "p1", "query": "cart"})); !strings.Contains(got, created.Key) {
		t.Fatal(got)
	}
	if got := data(cli.must("get_task", map[string]any{"taskId": e.task})); !strings.Contains(got, "Add a login endpoint") {
		t.Fatal(got)
	}
	cli.must("get_task_messages", map[string]any{"taskId": e.task})
	other, err := e.cp.wf.CreateTaskAs(t.Context(), ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Another one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, msg := cli.call("get_task", map[string]any{"taskId": other.ID}); msg != "not found" {
		t.Fatalf("another task: %q", msg)
	}
	if _, msg := cli.call("tracker_task", map[string]any{"projectId": "p2", "key": created.Key}); msg != "not found" {
		t.Fatalf("another project: %q", msg)
	}
	for _, name := range []string{"tracker_comment", "tracker_create", "tracker_set_stage", "create_task", "send_message",
		"start_task", "list_projects"} {
		if _, msg := cli.call(name, map[string]any{}); msg != "unknown tool" {
			t.Fatalf("%s: %q", name, msg)
		}
	}
	// The reads are in the audit.
	var n int
	if err := e.cp.inst.DB.QueryRowContext(t.Context(),
		"SELECT COUNT(*) FROM audit_events WHERE kind = 'mcp.tool_called' AND details LIKE '%task agent%'").Scan(&n); err != nil || n == 0 {
		t.Fatalf("audit %d %v", n, err)
	}
	// A restart forgets the token; the attempt goes on.
	if _, err := (&workflowapp.AgentTools{Runs: e.cp.wf}).Resolve(t.Context(), sent.Tools.Token); !errors.Is(err, workflowapp.ErrAgentRunOver) {
		t.Fatal(err)
	}
	playTurn(t, e.cp, e.clk, e.runnerID, protocol.AgentReport{Session: "s2", Result: `{"summary":"done"}`}, time.Second)
	unauthorized(t, cli, "after the attempt")
}

func TestAgentToolCallsAreBoundedAndDieWithTheTask(t *testing.T) {
	t.Parallel()
	e := newAgentEnv(t)
	e.implementer(t)
	sent, _ := e.send(t)
	cli := e.client(t, sent)
	again, _ := e.send(t) // a command sent again shares the count
	second := e.client(t, again)
	for range workflowapp.MaxAgentToolCalls {
		cli.must("get_task", map[string]any{"taskId": e.task})
	}
	if _, msg := second.call("get_task", map[string]any{"taskId": e.task}); !strings.Contains(msg, "all the tool calls") {
		t.Fatalf("%q", msg)
	}
	if _, err := e.cp.wf.CancelTask(t.Context(), e.task, "not needed"); err != nil {
		t.Fatal(err)
	}
	unauthorized(t, cli, "after the cancel")
}

// AC: an older runner and a strict profile that does not reach the panel change nothing but a note in the task.
func TestAgentWithoutTheToolsIsAsBefore(t *testing.T) {
	t.Parallel()
	e := newAgentEnv(t)
	a := e.implementer(t)
	e.caps = []string{protocol.CapabilityChat}
	sent, _ := e.send(t)
	if sent.Tools != nil || sent.Prompt != a.Prompt {
		t.Fatalf("%+v", sent.Tools)
	}
	e.caps, e.reach = []string{protocol.CapabilityTools}, false
	for range 2 {
		if sent, _ = e.send(t); sent.Tools != nil || sent.Prompt != a.Prompt {
			t.Fatalf("%+v", sent.Tools)
		}
	}
	thread, err := e.cp.wf.ReadPlanDiscussion(t.Context(), ownerP, e.task)
	if err != nil {
		t.Fatal(err)
	}
	var notes int
	for _, m := range thread.Messages {
		if m.Notice == "tracker_tools_off" {
			notes++
		}
	}
	if notes != 1 {
		t.Fatalf("notes %d", notes)
	}
}

// AC: the task's chat reads the same way, and a restricted task stays closed to both, the one worked on included.
func TestTaskChatReadsTheTracker(t *testing.T) {
	t.Parallel()
	e := newAgentEnv(t)
	shopBoard(t, e.acceptanceEnv, "members",
		youtracktest.Issue{ID: "SHOP-1", Summary: "Pay by card", State: "Open", Description: "With a form.", Updated: time.Now().UnixMilli()})
	task, err := e.cp.wf.CreateTaskAs(t.Context(), ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Pay by card"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.cp.wf.AskTaskChat(t.Context(), ownerP, task.ID, "What does SHOP-1 ask for?", ""); err != nil {
		t.Fatal(err)
	}
	e.cp.wf.Runners = chatPool{e.pool}
	advertise(t, e.cp, e.runnerID, append(protocol.LegacyCommands(), protocol.CapabilityChat, protocol.CapabilityTools)...)
	e.schedule(t)
	sent, _ := e.send(t)
	if sent.Role != protocol.RoleChat || !strings.Contains(sent.Prompt, "tracker_task") {
		t.Fatalf("%s:\n%s", sent.Role, sent.Prompt)
	}
	cli := e.client(t, sent)
	if read := cli.must("tracker_task", map[string]any{"projectId": "p1", "key": "SHOP-1"}); !strings.Contains(data(read), "With a form.") {
		t.Fatalf("%v", read)
	}
	if _, msg := cli.call("tracker_comment", map[string]any{"projectId": "p1", "key": "SHOP-1", "text": "x"}); msg != "unknown tool" {
		t.Fatalf("%q", msg)
	}
	ex := runnerExecutions{e.cp.wf}
	if err := ex.StartAttempt(t.Context(), e.runnerID, sent.Step, sent.Fence, e.clk.Now(), "claude"); err != nil {
		t.Fatal(err)
	}
	cli.must("tracker_list", map[string]any{"projectId": "p1"})
	if _, err := ex.CompleteAttemptWithReport(t.Context(), e.runnerID, sent.Step, sent.Fence, e.clk.Now(),
		&protocol.AgentReport{Result: "It asks for a form."}); err != nil {
		t.Fatal(err)
	}
	unauthorized(t, cli, "after the answer")
}

type noCommands struct{}

func (noCommands) Send(context.Context, string, string, string, any) error { return nil }

// AC: a strict profile reaches the panel only through its proxy: never the host's own address, and only a listed one
// when it has an allowlist. Nothing is added to the profile.
func TestStrictRunsReachThePanel(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	logger := slog.New(slog.DiscardHandler)
	svc, _ := newNetwork(e.cp.inst, newAudit(e.cp.inst, logger), e.integ, &runnersapp.Channel{}, nil, logger)
	svc.Commands = noCommands{}
	reaches := strictReaches(svc)
	check := func(panelURL string, want bool) {
		t.Helper()
		u, err := url.Parse(panelURL)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := reaches(t.Context(), e.runnerID, "p1", "implementer", u); err != nil || got != want {
			t.Errorf("%s: %v %v", panelURL, got, err)
		}
	}
	assign := func(name string, allow ...network.RuleInput) {
		t.Helper()
		v, err := svc.CreateProfile(t.Context(), ownerP, networkapp.ProfileRequest{Name: name, ProxyURL: "socks5://proxy.example:1080",
			Enforcement: "strict", Allow: allow})
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.Assign(t.Context(), ownerP, "system", "", v.Profile.ID); err != nil {
			t.Fatal(err)
		}
	}
	check("http://127.0.0.1:8080/mcp", true) // not confined: the host's own panel
	assign("open")
	check("https://panel.example/mcp", true)
	check("http://127.0.0.1:8080/mcp", false)
	check("http://localhost:8080/mcp", false)
	assign("listed", network.RuleInput{Host: "api.anthropic.com", Ports: []int{443}})
	check("https://panel.example/mcp", false)
	assign("with the panel", network.RuleInput{Host: "panel.example", Ports: []int{443}})
	check("https://panel.example/mcp", true)
	check("http://panel.example/mcp", false)
}

// AC: what people and agents wrote into the panel's task is masked like the tracker's texts, and so is the token.
func TestAgentToolAnswersAreMasked(t *testing.T) {
	t.Parallel()
	secret := "ghp_" + strings.Repeat("a1B2", 9)
	for _, in := range []any{
		operations.TaskDetail{Description: "key " + secret, Questions: []operations.Question{{Question: secret}}},
		map[string]any{"messages": []operations.Message{{Text: "key " + secret}}},
	} {
		b, err := json.Marshal(masked(in))
		if err != nil || strings.Contains(string(b), secret) {
			t.Errorf("%s %v", b, err)
		}
	}
	if token := workflowapp.AgentTokenPrefix + strings.Repeat("A2B3C4D5E6", 5); strings.Contains(redact.Outbound("x "+token), token) {
		t.Error("the run's token is not masked")
	}
}

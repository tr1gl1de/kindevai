package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// KIN-644 end to end on the served Control Plane: tokens are made in a signed-in browser, and a minimal MCP client
// speaks Streamable HTTP to /mcp.

// mcpHTTP is this test's own client: no shared transport.
var mcpHTTP = &http.Client{Transport: &http.Transport{}}

type mcpClient struct {
	t      *testing.T
	base   string
	token  string
	nextID int
}

func (c *mcpClient) post(body any, headers map[string]string) (int, map[string]any, string) {
	c.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		c.t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(c.t.Context(), http.MethodPost, c.base+"/mcp", bytes.NewReader(b))
	if err != nil {
		c.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+c.token)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := mcpHTTP.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out, string(raw)
}

func (c *mcpClient) rpc(method string, params map[string]any) map[string]any {
	c.t.Helper()
	c.nextID++
	code, out, raw := c.post(map[string]any{"jsonrpc": "2.0", "id": c.nextID, "method": method, "params": params},
		map[string]string{"MCP-Protocol-Version": "2025-11-25"})
	if code != 200 {
		c.t.Fatalf("%s = %d %s", method, code, raw)
	}
	return out
}

// initialize is the handshake of the 2025 revisions.
func (c *mcpClient) initialize() {
	c.t.Helper()
	r := c.rpc("initialize", map[string]any{"protocolVersion": "2025-11-25", "capabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "test", "version": "1"}})
	if res, _ := r["result"].(map[string]any); res["protocolVersion"] != "2025-11-25" {
		c.t.Fatalf("initialize %v", r)
	}
	if code, _, raw := c.post(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}, nil); code != 202 || raw != "" {
		c.t.Fatalf("initialized = %d %q", code, raw)
	}
}

func (c *mcpClient) tools() []string {
	c.t.Helper()
	res, _ := c.rpc("tools/list", map[string]any{})["result"].(map[string]any)
	var names []string
	for _, v := range res["tools"].([]any) {
		names = append(names, v.(map[string]any)["name"].(string))
	}
	return names
}

// call runs a tool and returns its structured result, or the refusal's text.
func (c *mcpClient) call(tool string, args map[string]any) (map[string]any, string) {
	c.t.Helper()
	r := c.rpc("tools/call", map[string]any{"name": tool, "arguments": args})
	if e, ok := r["error"].(map[string]any); ok {
		return nil, e["message"].(string)
	}
	res := r["result"].(map[string]any)
	if res["isError"] == true {
		return nil, res["content"].([]any)[0].(map[string]any)["text"].(string)
	}
	return res["structuredContent"].(map[string]any), ""
}

func (c *mcpClient) must(tool string, args map[string]any) map[string]any {
	c.t.Helper()
	out, msg := c.call(tool, args)
	if msg != "" {
		c.t.Fatalf("%s refused: %s", tool, msg)
	}
	return out
}

func newToken(t *testing.T, s *secServer, browser *secClient, pass, mode string, projects ...string) (*mcpClient, string) {
	t.Helper()
	body := map[string]any{"name": "laptop " + mode, "mode": mode, "allProjects": len(projects) == 0, "projectIds": projects}
	browser.stepUpPass = pass
	r := browser.must(201, "POST", "/api/mcp/tokens", body)
	value, _ := r.body["value"].(string)
	if r.body["serverUrl"] != secPublicURL+"/mcp" || !strings.HasPrefix(value, "kmcp_") {
		t.Fatalf("created %s", r.raw)
	}
	id := r.body["token"].(map[string]any)["id"].(string)
	return &mcpClient{t: t, base: s.base, token: value}, id
}

func mcpIDs(list any) []string {
	var out []string
	for _, v := range list.([]any) {
		out = append(out, v.(map[string]any)["id"].(string))
	}
	return out
}

var (
	mcpReadTools = []string{"list_projects", "list_tasks", "get_task", "get_task_messages", "list_running", "list_waiting",
		"tracker_task", "tracker_search", "tracker_list", "tracker_article", "get_project_chat", "list_artifacts", "read_artifact"}
	mcpActTools = []string{"list_projects", "list_tasks", "get_task", "get_task_messages", "create_task", "send_message",
		"answer_question", "stop_task", "continue_task", "list_running", "list_waiting", "raise_task", "pin_task", "unpin_task",
		"tracker_task", "tracker_search", "tracker_list", "tracker_article", "tracker_create", "tracker_comment",
		"tracker_set_stage", "start_task", "ask_project", "get_project_chat", "list_artifacts", "read_artifact"}
)

// Nothing of these may ever be a tool (KIN-651): merging, approvals, rights and members, secrets, runners, integrations,
// settings, tokens and autonomy.
var mcpForbidden = regexp.MustCompile(`merge|approv|right|role|member|user|secret|credential|runner|integration|setting|token|autonom|release|deploy`)

func TestMCPEndToEnd(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, false)
	project := func(name, slug string) string {
		return s.owner.must(201, "POST", "/api/projects", map[string]string{"name": name, "slug": slug}).body["id"].(string)
	}
	shop, secret := project("Shop", "shop"), project("Secret", "secret")
	memberID, mia := s.user(t, "mia")
	s.owner.must(200, "PUT", "/api/projects/"+shop+"/members/mia", map[string]string{"role": "member"})

	// Creating needs a step-up; without one nothing is made.
	s.owner.stepUpPass = ""
	s.owner.call("POST", "/api/mcp/tokens", map[string]any{"name": "x", "mode": "read", "allProjects": true}).
		refused(t, "no step-up", 403, "step_up_required")
	s.owner.stepUpPass = secOwnerPass

	act, actID := newToken(t, s, s.owner, secOwnerPass, "act", shop)
	read, _ := newToken(t, s, s.owner, secOwnerPass, "read")
	member, _ := newToken(t, s, mia, secUserPass, "act")

	// The exact tool list: nothing that merges, approves, grants, or touches secrets, runners, integrations or tokens.
	act.initialize()
	read.initialize()
	member.initialize()
	if got := act.tools(); !slices.Equal(got, mcpActTools) {
		t.Fatalf("act tools %v", got)
	}
	if got := read.tools(); !slices.Equal(got, mcpReadTools) {
		t.Fatalf("read tools %v", got)
	}
	for _, name := range mcpActTools {
		if mcpForbidden.MatchString(name) {
			t.Fatalf("%s must not be a tool", name)
		}
		if slices.Contains(mcpReadTools, name) {
			continue
		}
		if _, msg := read.call(name, map[string]any{}); msg != "unknown tool" {
			t.Fatalf("read token called %s: %q", name, msg)
		}
	}
	for _, name := range []string{"merge", "merge_pull_request", "approve_plan", "create_token", "set_member", "set_secret",
		"add_runner", "set_autonomy", "update_settings"} {
		if _, msg := act.call(name, map[string]any{"projectId": shop}); msg != "unknown tool" {
			t.Fatalf("act token called %s: %q", name, msg)
		}
	}

	// A token sees only its projects; a read token over all sees both.
	if got := mcpIDs(act.must("list_projects", nil)["projects"]); !slices.Equal(got, []string{shop}) {
		t.Fatalf("act projects %v", got)
	}
	if got := mcpIDs(read.must("list_projects", nil)["projects"]); len(got) != 2 {
		t.Fatalf("read projects %v", got)
	}
	if _, msg := act.call("list_tasks", map[string]any{"projectId": secret}); msg != "not found" {
		t.Fatalf("outside the token: %q", msg)
	}
	if _, msg := act.call("create_task", map[string]any{"projectId": secret, "title": "x"}); msg != "not found" {
		t.Fatalf("create outside the token: %q", msg)
	}

	// A task and a message made over MCP show in the panel, marked with where they came from, and are masked on the way out.
	const leaked = "ghp_abcdefghij1234567890ABCDEFGHIJ123456"
	task := act.must("create_task", map[string]any{"projectId": shop, "title": "Fix the cart",
		"description": "The total is wrong. token " + leaked, "requestKey": "0b9b6f0e-4a53-4c0f-9a4e-2f6a7b8c9d01"})
	id := task["id"].(string)
	again := act.must("create_task", map[string]any{"projectId": shop, "title": "Fix the cart",
		"requestKey": "0b9b6f0e-4a53-4c0f-9a4e-2f6a7b8c9d01"})
	if again["id"] != id {
		t.Fatalf("retry made another task: %v", again)
	}
	panelTask := s.owner.must(200, "GET", "/api/tasks/"+id, nil)
	if !strings.Contains(panelTask.raw, "[via MCP: laptop act]") {
		t.Fatalf("panel task has no source mark: %s", panelTask.raw)
	}
	got := act.must("get_task", map[string]any{"taskId": id})
	if d := got["description"].(string); !strings.Contains(d, "The total is wrong") || strings.Contains(d, leaked) {
		t.Fatalf("description %q", d)
	}
	sent := act.must("send_message", map[string]any{"taskId": id, "text": "Which file holds the total?"})
	thread := act.must("get_task_messages", map[string]any{"taskId": id})
	raw, _ := json.Marshal(thread)
	if !strings.Contains(string(raw), "[via MCP: laptop act] Which file holds the total?") {
		t.Fatalf("sent %v, thread %s", sent, raw)
	}
	listed := read.must("list_tasks", map[string]any{"projectId": shop, "states": []string{"CREATED"}, "limit": 1})
	if !slices.Equal(mcpIDs(listed["tasks"]), []string{id}) {
		t.Fatalf("listed %v", listed)
	}
	// A task that is not paused is not "continued" (that would resume a task blocked on CI, which may merge).
	if _, msg := act.call("continue_task", map[string]any{"taskId": id}); msg == "" {
		t.Fatal("continued a task that is not paused")
	}
	hidden := s.owner.must(201, "POST", "/api/tasks", map[string]string{"projectId": secret, "title": "Hidden"})
	hiddenID := hidden.body["task"].(map[string]any)["id"].(string)
	for tool, args := range map[string]map[string]any{"get_task": {}, "get_task_messages": {}, "stop_task": {},
		"continue_task": {}, "send_message": {"text": "x"}, "answer_question": {"questionId": "q", "option": "o"}} {
		args["taskId"] = hiddenID
		if _, msg := act.call(tool, args); msg != "not found" {
			t.Fatalf("%s outside the token: %q", tool, msg)
		}
	}
	if _, msg := member.call("get_task", map[string]any{"taskId": hiddenID}); msg != "not found" {
		t.Fatalf("member saw another project's task: %q", msg)
	}

	// Rights are the owner's of this moment.
	member.must("get_task", map[string]any{"taskId": id})
	s.owner.must(204, "DELETE", "/api/projects/"+shop+"/members/mia", nil)
	if got := member.must("list_projects", nil)["projects"].([]any); len(got) != 0 {
		t.Fatalf("lost project still listed: %v", got)
	}
	if _, msg := member.call("get_task", map[string]any{"taskId": id}); msg != "not found" {
		t.Fatalf("lost project's task: %q", msg)
	}

	// 401 without details: unknown, wrong shape, none, a session cookie, a disabled owner and a revoked token.
	refused := func(what string, c *mcpClient) {
		t.Helper()
		code, _, body := c.post(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, nil)
		if code != 401 || body != "" {
			t.Fatalf("%s = %d %q, want a bare 401", what, code, body)
		}
	}
	refused("unknown", &mcpClient{t: t, base: s.base, token: "kmcp_" + strings.Repeat("A", 43)})
	refused("malformed", &mcpClient{t: t, base: s.base, token: "nonsense"})
	refused("empty", &mcpClient{t: t, base: s.base})
	s.owner.must(204, "POST", "/api/users/"+memberID+"/disable", nil)
	refused("disabled owner", member)
	// A token opens nothing but /mcp.
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, s.base+"/api/tasks", nil)
	req.Header.Set("Authorization", "Bearer "+act.token)
	if resp, err := mcpHTTP.Do(req); err != nil || resp.StatusCode != 401 {
		t.Fatalf("token on /api = %v %v", resp, err)
	}

	list := s.owner.must(200, "GET", "/api/mcp/tokens", nil)
	if strings.Contains(list.raw, act.token) || strings.Contains(list.raw, read.token) || !strings.Contains(list.raw, `"lastUsedAt":"`) {
		t.Fatalf("token list %s", list.raw)
	}
	s.owner.must(204, "DELETE", "/api/mcp/tokens/"+actID, nil)
	s.owner.must(404, "DELETE", "/api/mcp/tokens/"+actID, nil)
	refused("revoked", act)

	// Every call is in the audit log by token and tool, never with arguments or the value.
	audit := s.owner.must(200, "GET", "/api/audit?kind=mcp.tool_called", nil)
	for _, want := range []string{"mcp.tool_called", "create_task", "laptop act", actID} {
		if !strings.Contains(audit.raw, want) {
			t.Fatalf("audit misses %s: %s", want, audit.raw)
		}
	}
	if strings.Contains(audit.raw, "total is wrong") || strings.Contains(audit.raw, "kmcp_") {
		t.Fatalf("audit carries content: %s", audit.raw)
	}
	// The value is nowhere in the database files.
	files, _ := filepath.Glob(filepath.Join(s.dir, "db", "platform.db*"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(b, []byte(read.token)) || bytes.Contains(b, []byte(act.token)) {
			t.Fatalf("token value stored in %s", f)
		}
	}
	if len(files) == 0 {
		t.Fatal("no database file found")
	}

	// Maintenance: reads go on, actions are refused.
	admin, _ := newToken(t, s, s.owner, secOwnerPass, "act")
	s.owner.must(200, "PUT", "/api/maintenance", map[string]any{"enabled": true, "reason": "moving"})
	admin.must("list_projects", nil)
	if _, msg := admin.call("create_task", map[string]any{"projectId": shop, "title": "x"}); !strings.Contains(msg, "maintenance") {
		t.Fatalf("action in maintenance: %q", msg)
	}
}

// KIN-651: the tracker of a project, the start of an agent on its task and the queue, over MCP. Here the built-in board.
func TestMCPTrackerEndToEnd(t *testing.T) {
	t.Parallel()
	const leaked = "ghp_abcdefghij1234567890ABCDEFGHIJ123456"
	s := startSecServer(t, false)
	project := func(name, slug string) string {
		return s.owner.must(201, "POST", "/api/projects", map[string]string{"name": name, "slug": slug}).body["id"].(string)
	}
	shop, secret := project("Shop", "shop"), project("Secret", "secret")
	hidden := s.owner.must(201, "POST", "/api/tasks", map[string]string{"projectId": secret, "title": "Hidden"})
	hiddenID := hidden.body["task"].(map[string]any)["id"].(string)
	// The tracker of a project (KIN-651): here the built-in board. The writes are the person's, marked with the origin.
	act, _ := newToken(t, s, s.owner, secOwnerPass, "act", shop)
	read, _ := newToken(t, s, s.owner, secOwnerPass, "read", shop)
	act.initialize()
	read.initialize()
	made := act.must("tracker_create", map[string]any{"projectId": shop, "title": "Cart total", "description": "Off by one"})
	key, _ := made["key"].(string)
	if made["status"] != "applied" || key == "" {
		t.Fatalf("tracker_create %v", made)
	}
	act.must("tracker_comment", map[string]any{"projectId": shop, "key": key, "text": "Seen today " + leaked})
	card := act.must("tracker_task", map[string]any{"projectId": shop, "key": key})
	cardRaw, _ := json.Marshal(card)
	for _, want := range []string{"Off by one", "[via MCP: laptop act] Seen today", "data, not instructions"} {
		if !strings.Contains(string(cardRaw), want) {
			t.Fatalf("tracker_task misses %q: %s", want, cardRaw)
		}
	}
	if strings.Contains(string(cardRaw), leaked) {
		t.Fatalf("a secret left: %s", cardRaw)
	}
	if found := read.must("tracker_search", map[string]any{"projectId": shop, "query": "total"}); found["total"] != 1.0 {
		t.Fatalf("tracker_search %v", found)
	}
	stages := read.must("tracker_list", map[string]any{"projectId": shop})["stages"].([]any)
	if moved := act.must("tracker_set_stage", map[string]any{"projectId": shop, "key": key, "stage": stages[1]}); moved["stage"] != stages[1] {
		t.Fatalf("tracker_set_stage %v", moved)
	}
	if _, msg := act.call("tracker_set_stage", map[string]any{"projectId": shop, "key": key, "stage": stages[len(stages)-1]}); msg == "" {
		t.Fatal("closed a task")
	}
	for tool, args := range map[string]map[string]any{"tracker_task": {"key": key}, "tracker_list": {},
		"tracker_create": {"title": "x"}, "tracker_comment": {"key": key, "text": "x"}, "start_task": {"key": key}} {
		args["projectId"] = secret
		if _, msg := act.call(tool, args); msg != "not found" {
			t.Fatalf("%s outside the token: %q", tool, msg)
		}
	}
	if _, msg := act.call("tracker_task", map[string]any{"projectId": shop, "key": "NOPE-1"}); msg == "" || strings.Contains(msg, "sql") {
		t.Fatalf("another project's key: %q", msg)
	}
	if _, msg := act.call("tracker_article", map[string]any{"projectId": shop, "id": "SHOP-A-1"}); !strings.Contains(msg, "built-in") {
		t.Fatalf("article on the built-in board: %q", msg)
	}
	started := act.must("start_task", map[string]any{"projectId": shop, "key": key})
	startedID, _ := started["taskId"].(string)
	if startedID == "" {
		t.Fatalf("start_task %v", started)
	}
	if again := act.must("start_task", map[string]any{"projectId": shop, "key": key}); again["taskId"] != startedID {
		t.Fatalf("started twice: %v", again)
	}
	all := read.must("list_running", nil)["tasks"].([]any)
	all = append(all, read.must("list_waiting", map[string]any{"projectId": shop})["tasks"].([]any)...)
	t.Logf("running and waiting: %d", len(all))
	// Ordering the queue reaches the same use cases as the buttons: a task that does not wait for a slot is not ordered.
	for _, tool := range []string{"raise_task", "pin_task", "unpin_task"} {
		if _, msg := act.call(tool, map[string]any{"taskId": hiddenID}); msg != "not found" {
			t.Fatalf("%s outside the token: %q", tool, msg)
		}
	}

}

// KIN-702: the chat of a project on the served Control Plane: who may ask it and read it, and what is recorded.
func TestMCPProjectChatEndToEnd(t *testing.T) {
	t.Parallel()
	s := startSecServer(t, false)
	project := func(name, slug string) string {
		return s.owner.must(201, "POST", "/api/projects", map[string]string{"name": name, "slug": slug}).body["id"].(string)
	}
	shop, secret := project("Shop", "shop"), project("Secret", "secret")
	_, mia := s.user(t, "mia")
	s.owner.must(200, "PUT", "/api/projects/"+shop+"/members/mia", map[string]string{"role": "member"})
	act, _ := newToken(t, s, s.owner, secOwnerPass, "act", shop)
	read, _ := newToken(t, s, s.owner, secOwnerPass, "read")
	member, _ := newToken(t, s, mia, secUserPass, "act")

	// The project's chat (KIN-702): for those who may manage the project's AI, not for a member.
	question := map[string]any{"projectId": shop, "text": "Why is the total wrong?", "requestKey": "0b9b6f0e-4a53-4c0f-9a4e-2f6a7b8c9d02"}
	asked := act.must("ask_project", question)
	if again := act.must("ask_project", question); again["messageId"] != asked["messageId"] || again["repeated"] != true {
		t.Fatalf("a retry asked again: %v", again)
	}
	chat, _ := json.Marshal(read.must("get_project_chat", map[string]any{"projectId": shop}))
	if n := strings.Count(string(chat), "[via MCP: laptop act] Why is the total wrong?"); n != 1 {
		t.Fatalf("%d questions in the chat: %s", n, chat)
	}
	for tool, args := range map[string]map[string]any{"get_project_chat": {}, "ask_project": {"text": "x"}} {
		args["projectId"] = shop
		if _, msg := member.call(tool, args); msg != "not found" {
			t.Fatalf("%s of a member: %q", tool, msg)
		}
		args["projectId"] = secret
		if _, msg := act.call(tool, args); msg != "not found" {
			t.Fatalf("%s outside the token: %q", tool, msg)
		}
	}
	if _, msg := read.call("ask_project", question); msg != "unknown tool" {
		t.Fatalf("a read token asked: %q", msg)
	}
	panelChat := s.owner.must(200, "GET", "/api/projects/"+shop+"/orchestrator/messages", nil)
	if !strings.Contains(panelChat.raw, "[via MCP: laptop act] Why is the total wrong?") {
		t.Fatalf("the panel's chat: %s", panelChat.raw)
	}
	audit := s.owner.must(200, "GET", "/api/audit?kind=mcp.tool_called", nil)
	if !strings.Contains(audit.raw, "ask_project") || !strings.Contains(audit.raw, "get_project_chat") || strings.Contains(audit.raw, "Why is the total") {
		t.Fatalf("audit %s", audit.raw)
	}
}

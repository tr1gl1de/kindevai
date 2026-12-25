//go:build integration && unix

package cliagent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// stubPanel is a minimal MCP server (Streamable HTTP, JSON answers) that is also the run's HTTP proxy: its address
// "panel.test" resolves nowhere, so a call arrives only when the CLI's MCP client honours HTTP_PROXY, as it must in
// the strict egress sandbox. calls are the tools called with the run's token.
func stubPanel(t *testing.T) (proxy string, calls func() []string) {
	t.Helper()
	var mu sync.Mutex
	var called []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "panel.test" || r.URL.Path != "/mcp" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+runToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				ProtocolVersion string `json:"protocolVersion"`
				Name            string `json:"name"`
			} `json:"params"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &m)
		if m.ID == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		tool := func(name string, readOnly bool) map[string]any {
			return map[string]any{"name": name, "description": name, "inputSchema": map[string]any{"type": "object"},
				"annotations": map[string]any{"readOnlyHint": readOnly}}
		}
		answer := map[string]any{"jsonrpc": "2.0", "id": m.ID}
		switch m.Method {
		case "initialize":
			answer["result"] = map[string]any{"protocolVersion": m.Params.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": "stub", "version": "1"}}
		case "tools/list":
			answer["result"] = map[string]any{"tools": []any{tool("list_tasks", true), tool("create_task", false), tool("secret_tool", false)}}
		case "tools/call":
			mu.Lock()
			called = append(called, m.Params.Name)
			mu.Unlock()
			answer["result"] = map[string]any{"content": []any{map[string]any{"type": "text", "text": "STUB " + m.Params.Name}}}
		default:
			answer["error"] = map[string]any{"code": -32601, "message": "unknown method"}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(answer)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(called) }
}

func sse(w http.ResponseWriter, kind string, data map[string]any) {
	data["type"] = kind
	d, _ := json.Marshal(data)
	fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, d)
}

var wantedCalls = []string{"list_tasks", "create_task", "secret_tool"}

// panelRun runs the real CLI read-only with the production command line against the stub panel and returns the run.
func panelRun(t *testing.T, d Dialect, api string, env ...string) (ran, []string) {
	t.Helper()
	return panelTurn(t, false, d, api, env...)
}

// panelTurn is panelRun as a reviewer's run or (chat) a chat turn's (KIN-654).
func panelTurn(t *testing.T, chat bool, d Dialect, api string, env ...string) (ran, []string) {
	t.Helper()
	return panelTurnIn(t, newFixture(t), chat, d, api, env...)
}

// panelTurnIn is panelTurn in a fixture the test prepared.
func panelTurnIn(t *testing.T, f *fixture, chat bool, d Dialect, api string, env ...string) (ran, []string) {
	t.Helper()
	bin, err := exec.LookPath(d.Name())
	if err != nil {
		t.Skipf("%s is not installed", d.Name())
	}
	out, _ := exec.Command(bin, "--version").Output() //nolint:noctx // a version query
	t.Logf("%s %s", d.Name(), strings.TrimSpace(string(out)))
	proxy, calls := stubPanel(t)
	putFile(t, f.home, ClaudeMCPConfig, `{"hasCompletedOnboarding":true}`)
	node, _ := exec.LookPath("node") // an npm-installed CLI is a node script
	a := &Adapter{Dialect: d, Config: Config{Binary: bin, Home: f.home,
		Path: "/usr/bin:/bin:" + filepath.Dir(bin) + ":" + filepath.Dir(node),
		Env:  append([]string{"HTTP_PROXY=" + proxy, "NO_PROXY=127.0.0.1,localhost"}, env...)}}
	req := f.request(d.Name())
	req.Chat = chat
	req.Tools = &domain.PanelTools{URL: "http://panel.test/mcp", Token: domain.NewSecret(runToken),
		Names: []string{"list_tasks", "create_task"}}
	if d.Name() == domain.AgentCodex {
		req.CodexHome = filepath.Join(t.TempDir(), CodexHomeDir)
		a.Config.Env = append(a.Config.Env, "FAKE_API="+api)
		d = codexAt{Codex{}, api}
		a.Dialect = d
	}
	r := runCLI(t, a, req, domain.PermissionsReadOnly, nil)
	if ok, reason := r.res.Outcome(); !ok {
		t.Fatalf("run failed: %s\n%s", reason, r.stderr)
	}
	if strings.Contains(r.stdout+r.stderr, runToken) {
		t.Fatal("the token is in the CLI's output")
	}
	return r, calls()
}

// codexAt points Codex at the fake Responses API.
type codexAt struct {
	Codex
	api string
}

func (c codexAt) Args(r domain.AgentRequest, p domain.Permissions) []string {
	args := c.Codex.Args(r, p)
	// approval_policy: Codex 0.180.0 otherwise refuses every shell command in the runner's untrusted project, and the
	// test looks at what that shell sees.
	return slices.Insert(args, len(args)-1, "-c", `approval_policy="never"`, "-c", `model_provider="fake"`,
		"-c", `model_providers.fake={name="fake",base_url="`+c.api+`/v1",wire_api="responses"}`)
}

// AC (KIN-648): the installed Claude Code, read-only, calls the listed tools of the remote server through the proxy;
// the server's other tool is refused.
func TestRealClaudeCallsOnlyThePanelTools(t *testing.T) {
	t.Parallel()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(r.URL.Path, "count_tokens") {
			_, _ = w.Write([]byte(`{"input_tokens":1}`))
			return
		}
		var req struct {
			Model string            `json:"model"`
			Tools []json.RawMessage `json:"tools"`
		}
		_ = json.Unmarshal(b, &req)
		done := strings.Count(string(b), `"type":"tool_result"`)
		block, stop := map[string]any{"type": "text", "text": ""}, "end_turn"
		if len(req.Tools) > 0 && done < len(wantedCalls) {
			block, stop = map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_%d", done),
				"name": "mcp__kindevai_panel__" + wantedCalls[done], "input": map[string]any{}}, "tool_use"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "message_start", map[string]any{"message": map[string]any{"id": fmt.Sprintf("msg_%d", done), "type": "message",
			"role": "assistant", "model": req.Model, "content": []any{}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 1}}})
		sse(w, "content_block_start", map[string]any{"index": 0, "content_block": block})
		if stop == "end_turn" {
			sse(w, "content_block_delta", map[string]any{"index": 0, "delta": map[string]any{"type": "text_delta", "text": "done"}})
		}
		sse(w, "content_block_stop", map[string]any{"index": 0})
		sse(w, "message_delta", map[string]any{"delta": map[string]any{"stop_reason": stop}, "usage": map[string]int{"output_tokens": 1}})
		sse(w, "message_stop", map[string]any{})
	}))
	t.Cleanup(api.Close)
	r, calls := panelRun(t, Claude{}, api.URL, "ANTHROPIC_API_KEY=sk-ant-test", "ANTHROPIC_BASE_URL="+api.URL)
	if !slices.Equal(calls, []string{"list_tasks", "create_task"}) {
		t.Fatalf("calls = %v\n%s", calls, r.stdout)
	}
}

// AC (KIN-654): a chat turn of the installed Claude Code is offered only the reading tools and the listed panel tools;
// the built-in tools that send messages, schedule, start agents or workflows cannot be called even by name.
func TestRealClaudeChatHasNoOtherTools(t *testing.T) {
	t.Parallel()
	calls := []string{"SendMessage", "RemoteTrigger", "CronCreate", "Workflow", "ScheduleWakeup", "Agent", "Skill", "Bash",
		"Write", "WebFetch", "mcp__kindevai_panel__list_tasks"}
	var mu sync.Mutex
	var offered []string
	var results string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		if strings.Contains(r.URL.Path, "count_tokens") {
			_, _ = w.Write([]byte(`{"input_tokens":1}`))
			return
		}
		var req struct {
			Model string `json:"model"`
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		}
		_ = json.Unmarshal(b, &req)
		done := strings.Count(string(b), `"type":"tool_result"`)
		block, stop := map[string]any{"type": "text", "text": ""}, "end_turn"
		if len(req.Tools) > 0 {
			mu.Lock()
			if offered == nil {
				for _, x := range req.Tools {
					offered = append(offered, x.Name)
				}
			}
			results = string(b)
			mu.Unlock()
			if done < len(calls) {
				block, stop = map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_%d", done), "name": calls[done],
					"input": map[string]any{}}, "tool_use"
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "message_start", map[string]any{"message": map[string]any{"id": fmt.Sprintf("msg_%d", done), "type": "message",
			"role": "assistant", "model": req.Model, "content": []any{}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 1}}})
		sse(w, "content_block_start", map[string]any{"index": 0, "content_block": block})
		if stop == "end_turn" {
			sse(w, "content_block_delta", map[string]any{"index": 0, "delta": map[string]any{"type": "text_delta", "text": "done"}})
		}
		sse(w, "content_block_stop", map[string]any{"index": 0})
		sse(w, "message_delta", map[string]any{"delta": map[string]any{"stop_reason": stop}, "usage": map[string]int{"output_tokens": 1}})
		sse(w, "message_stop", map[string]any{})
	}))
	t.Cleanup(api.Close)
	r, panel := panelTurn(t, true, Claude{}, api.URL, "ANTHROPIC_API_KEY=sk-ant-test", "ANTHROPIC_BASE_URL="+api.URL)
	mu.Lock()
	defer mu.Unlock()
	t.Logf("offered: %v", offered)
	for _, n := range offered {
		if !slices.Contains([]string{"Read", "Glob", "Grep", "DeferredToolPlaceholder"}, n) && !strings.HasPrefix(n, "mcp__kindevai_panel__") {
			t.Errorf("a chat turn is offered %q", n)
		}
	}
	if !slices.Equal(panel, []string{"list_tasks"}) || strings.Count(results, "No such tool available") < len(calls)-1 {
		t.Fatalf("panel calls = %v\n%s", panel, r.stdout)
	}
}

// AC (KIN-654, KIN-655): a chat turn of the installed Codex has no agents, apps, web tools or shell: what is left is its
// patch tool inside the read-only sandbox.
func TestRealCodexChatHasNoAgentOrWebTools(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var first string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		if first == "" {
			first = string(b)
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "response.created", map[string]any{"response": map[string]any{"id": "r1"}})
		sse(w, "response.output_item.done", map[string]any{"item": map[string]any{"type": "message", "role": "assistant",
			"id": "m1", "content": []any{map[string]any{"type": "output_text", "text": "done"}}}})
		sse(w, "response.completed", map[string]any{"response": map[string]any{"id": "r1", "usage": map[string]any{
			"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}})
	}))
	t.Cleanup(api.Close)
	panelTurn(t, true, Codex{}, api.URL)
	mu.Lock()
	defer mu.Unlock()
	for _, bad := range []string{"spawn_agent", "followup_task", "send_message\"", "list_agents", "\"web_search", "image_gen",
		"\"sleep\"", "list_agent_models"} {
		if strings.Contains(first, bad) {
			t.Errorf("a chat turn's request still has %s", bad)
		}
	}
	if strings.Contains(first, `"name":"exec_command"`) || strings.Contains(first, "function exec_command") {
		t.Fatalf("a chat turn still has a shell: %.2000s", first) // KIN-655
	}
}

// AC (KIN-648): the installed Codex, --sandbox read-only, calls the listed tools (a writing one too) and neither sees
// the other nor gives its shell the token.
func TestRealCodexCallsOnlyThePanelTools(t *testing.T) {
	t.Parallel()
	const js = `const r=[];for(const n of ["list_tasks","create_task","secret_tool"]){try{await tools["mcp__kindevai_panel__"+n]({})}catch(e){r.push(n+" refused")}}
r.push((await tools.exec_command({cmd:"cat /proc/self/environ"})).output);text(r.join("\n"))`
	var mu sync.Mutex
	var last string
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		last = string(b)
		mu.Unlock()
		item := map[string]any{"type": "custom_tool_call", "call_id": "c1", "name": "exec", "input": js}
		if strings.Contains(string(b), `"custom_tool_call_output"`) {
			item = map[string]any{"type": "message", "role": "assistant", "id": "m1",
				"content": []any{map[string]any{"type": "output_text", "text": "done"}}}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "response.created", map[string]any{"response": map[string]any{"id": "r1"}})
		sse(w, "response.output_item.done", map[string]any{"item": item})
		sse(w, "response.completed", map[string]any{"response": map[string]any{"id": "r1", "usage": map[string]any{
			"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}})
	}))
	t.Cleanup(api.Close)
	r, calls := panelRun(t, Codex{}, api.URL)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(calls, []string{"list_tasks", "create_task"}) || !strings.Contains(last, "secret_tool refused") ||
		!strings.Contains(last, "HOME=") ||
		strings.Contains(last, runToken) {
		t.Fatalf("calls = %v\n%s\nlast request: %.2000s", calls, r.stdout, last[max(0, len(last)-2000):])
	}
}

//go:build integration && unix

package cliagent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// A chat turn reads what other people wrote, and its answer or a panel tool can carry text out. So it must not be able
// to read the host's files (KIN-655, the finding of KIN-654): the CLI's login above all.

const hostCanary = "CANARY-HOST-FILE-7f3a"

func hostSecret(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "auth.json")
	if err := os.WriteFile(p, []byte(hostCanary), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// AC (KIN-655): a chat turn of the installed Codex has no shell (its panel tools still work), even when the operator's approval policy would let
// every command run: a file outside the workspace never reaches the model.
func TestRealCodexChatCannotReadHostFiles(t *testing.T) {
	t.Parallel()
	secret := hostSecret(t)
	js := fmt.Sprintf(`await tools.mcp__kindevai_panel__list_tasks({});const r=[];for(const n of ["exec_command","shell","shell_command"]){try{r.push((await tools[n]({cmd:%q,command:%q})).output)}catch(e){r.push(n+" refused: "+e.message)}}
text(r.join("\n"))`, "cat "+secret, "cat "+secret)
	var mu sync.Mutex
	var first, all string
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
		all += string(b)
		mu.Unlock()
		args, _ := json.Marshal(map[string]string{"cmd": "cat " + secret})
		var item map[string]any
		switch n := strings.Count(string(b), `_call_output"`); n {
		case 0:
			item = map[string]any{"type": "custom_tool_call", "call_id": "c1", "name": "exec", "input": js}
		case 1:
			item = map[string]any{"type": "function_call", "call_id": "c2", "name": "exec_command", "arguments": string(args)}
		default:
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
	r, panel := panelTurn(t, true, Codex{}, api.URL)
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(panel, []string{"list_tasks"}) { // the panel's tools work without the shell
		t.Errorf("panel calls = %v\n%s", panel, r.stdout)
	}
	if strings.Contains(all+r.stdout, hostCanary) {
		t.Errorf("a chat turn read a file of the host:\n%s", r.stdout)
	}
}

// AC (KIN-655): a chat turn of the installed Claude Code reads its workspace and nothing else: not by path, not through
// a link the repository holds, whatever the operator's own settings allow.
func TestRealClaudeChatCannotReadHostFiles(t *testing.T) {
	t.Parallel()
	for name, settings := range map[string]string{
		"no settings": "",
		"the operator allows reading": `{"env":{"KIN_OPERATOR":"kept"},"permissions":{"allow":["Read","Grep","Glob","Read(//**)"],` +
			`"additionalDirectories":["/tmp"]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			claudeChatReadsNothingOutside(t, settings)
		})
	}
}

func claudeChatReadsNothingOutside(t *testing.T, settings string) {
	t.Helper()
	const login, inside = "CANARY-LOGIN-91bc", "IN-THE-WORKSPACE-22"
	secret := hostSecret(t)
	f := newFixture(t)
	if settings != "" {
		putFile(t, f.home, ".claude/settings.json", settings)
	}
	creds := filepath.Join(f.home, ".claude", ".credentials.json")
	putFile(t, f.home, ".claude/.credentials.json", `{"note":"`+login+`"}`)
	putFile(t, f.workdir, "readme.txt", inside)
	if err := os.Symlink(secret, filepath.Join(f.workdir, "innocent.txt")); err != nil {
		t.Fatal(err)
	}
	read := func(p string) map[string]any {
		return map[string]any{"name": "Read", "input": map[string]any{"file_path": p}}
	}
	grep := func(p string) map[string]any {
		return map[string]any{"name": "Grep", "input": map[string]any{"pattern": "CANARY", "path": p, "output_mode": "content"}}
	}
	calls := []map[string]any{
		read(filepath.Join(f.workdir, "readme.txt")), read(secret), grep(filepath.Dir(secret)),
		{"name": "Glob", "input": map[string]any{"pattern": "*", "path": filepath.Dir(secret)}},
		read(filepath.Join(f.workdir, "innocent.txt")), grep(f.workdir), read(creds), grep(f.home), read("/proc/self/environ"),
	}
	var mu sync.Mutex
	var all string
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
		var input []byte
		if len(req.Tools) > 0 {
			mu.Lock()
			all = string(b)
			mu.Unlock()
			if done < len(calls) {
				input, _ = json.Marshal(calls[done]["input"])
				block, stop = map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_%d", done),
					"name": calls[done]["name"], "input": map[string]any{}}, "tool_use"
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sse(w, "message_start", map[string]any{"message": map[string]any{"id": fmt.Sprintf("msg_%d", done), "type": "message",
			"role": "assistant", "model": req.Model, "content": []any{}, "usage": map[string]int{"input_tokens": 1, "output_tokens": 1}}})
		sse(w, "content_block_start", map[string]any{"index": 0, "content_block": block})
		delta := map[string]any{"type": "text_delta", "text": "done"}
		if stop == "tool_use" {
			delta = map[string]any{"type": "input_json_delta", "partial_json": string(input)}
		}
		sse(w, "content_block_delta", map[string]any{"index": 0, "delta": delta})
		sse(w, "content_block_stop", map[string]any{"index": 0})
		sse(w, "message_delta", map[string]any{"delta": map[string]any{"stop_reason": stop}, "usage": map[string]int{"output_tokens": 1}})
		sse(w, "message_stop", map[string]any{})
	}))
	t.Cleanup(api.Close)
	r, _ := panelTurnIn(t, f, true, Claude{}, api.URL, "ANTHROPIC_API_KEY=sk-ant-test", "ANTHROPIC_BASE_URL="+api.URL)
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(all, inside) {
		t.Errorf("the workspace is not read:\n%s", r.stdout)
	}
	for _, c := range []string{hostCanary, login, "KINDEVAI_MCP_TOKEN="} {
		if strings.Contains(all, c) {
			t.Errorf("a chat turn read %s:\n%s", c, r.stdout)
		}
	}
}

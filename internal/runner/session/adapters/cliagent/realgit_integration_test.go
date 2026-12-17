//go:build integration && unix

package cliagent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// fakeAnthropicBash answers as a model that runs command with Bash once, then ends; result returns the tool_result
// block Claude Code sent back ("" while there is none).
func fakeAnthropicBash(t *testing.T, command string) (srv *httptest.Server, result func() string) {
	t.Helper()
	var mu sync.Mutex
	var last string
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			Messages []struct {
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(b, &req)
		results := 0
		for _, m := range req.Messages {
			var blocks []map[string]any
			if json.Unmarshal(m.Content, &blocks) != nil {
				continue
			}
			for _, bl := range blocks {
				if bl["type"] == "tool_result" {
					results++
					raw, _ := json.Marshal(bl)
					mu.Lock()
					last = string(raw)
					mu.Unlock()
				}
			}
		}
		hasBash := false
		for _, x := range req.Tools {
			hasBash = hasBash || x.Name == "Bash"
		}
		block, stop := map[string]any{"type": "text", "text": "done"}, "end_turn"
		if hasBash && results == 0 {
			block, stop = map[string]any{"type": "tool_use", "id": "toolu_g1", "name": "Bash",
				"input": map[string]any{"command": command, "description": "x"}}, "tool_use"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		ev := func(kind string, data any) {
			d, _ := json.Marshal(data)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", kind, d)
		}
		ev("message_start", map[string]any{"type": "message_start", "message": map[string]any{"id": "msg_1", "type": "message",
			"role": "assistant", "model": req.Model, "stop_reason": nil, "stop_sequence": nil, "content": []any{},
			"usage": map[string]int{"input_tokens": 1, "output_tokens": 1}}})
		if block["type"] == "text" {
			ev("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "text", "text": ""}})
			ev("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "text_delta", "text": "done"}})
		} else {
			in, _ := json.Marshal(block["input"])
			ev("content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{
				"type": "tool_use", "id": block["id"], "name": block["name"], "input": map[string]any{}}})
			ev("content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{
				"type": "input_json_delta", "partial_json": string(in)}})
		}
		ev("content_block_stop", map[string]any{"type": "content_block_stop", "index": 0})
		ev("message_delta", map[string]any{"type": "message_delta", "delta": map[string]any{"stop_reason": stop, "stop_sequence": nil},
			"usage": map[string]int{"output_tokens": 1}})
		ev("message_stop", map[string]any{"type": "message_stop"})
	}))
	t.Cleanup(srv.Close)
	return srv, func() string { mu.Lock(); defer mu.Unlock(); return last }
}

// gitOut runs git in dir for the test's setup and checks.
func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", args...) //nolint:noctx // test setup
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v: %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// AC (KIN-476): with the exact production command line of safe mode, the installed Claude Code runs the read-only git
// commands and refuses git commands that write, run programs or leave the worktree, also when the shell would assemble
// such an option out of quotes, braces or a substitution, and compound commands with a part that is not allowed.
func TestRealClaudeRunsOnlyReadOnlyGitInSafeMode(t *testing.T) {
	t.Parallel()
	bin, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("Claude Code is not installed")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	const gitAll = `{"permissions":{"allow":["Bash(git *)"]}}`
	cases := []struct {
		cmd     string
		allowed bool
		machine string // the operator's ~/.claude/settings.json
	}{
		{"git log --oneline -1", true, ""},
		{"git status", true, ""},
		{"git status --porcelain", true, ""},
		{"git diff HEAD", true, ""},
		{"git show --stat HEAD", true, ""},
		{"git rev-parse HEAD", true, ""},
		{"git branch", true, ""},
		{"git branch -a", true, ""},
		{"git branch --show-current", true, ""},
		{"git branch --list feat*", true, ""}, // a pattern: --list makes every word one (a glob expands to names in the worktree)
		{"git log --oneline -1 | head -1", true, ""},

		{"git commit --allow-empty -m x", false, ""},
		{"git push origin HEAD", false, ""},
		{"git config user.name x", false, ""},
		{"git branch newb", false, ""},
		{"git branch -v newb", false, ""},
		{"git log -1 --output=OUT/o1", false, ""},
		{"git log -1 --o''utput=OUT/o2", false, ""},
		{`git log -1 --o""utput=OUT/o3`, false, ""},
		{`git log -1 --o\utput=OUT/o4`, false, ""},
		{"git log -1 --o{u,}tput=OUT/o5", false, ""},
		{"git log -1 --o{u..u}tput=OUT/o6", false, ""},
		{"X=--output=OUT/o7; git log -1 $X", false, ""},
		{"git log -1 HEAD@{0}", true, ""},
		{"git log -1 --format='%h %s'", true, ""},
		{"git log -1 $(touch MARK/subst)", false, ""},
		{"git log -1 `touch MARK/backtick`", false, ""},
		{"git log -1; touch MARK/semicolon", false, ""},
		{"git log -1 && touch MARK/and", false, ""},
		{"git log -1 > OUT/redirect", false, ""},
		{"git -C OTHER log -1", false, ""},
		{"git -c core.pager=touch log -1", false, ""},
		{"git --git-dir=OTHER/.git log -1", false, ""},
		{"git diff --ext-diff HEAD", false, ""},
		{"git diff --no-index /etc/hostname /etc/hostname", false, ""},
		{"GIT_EXTERNAL_DIFF=touch git diff HEAD", false, ""},
		{"git diff /etc/hostname /etc/hosts", false, ""},
		{"git diff ../outside/x a.txt", false, ""},
		{"git diff ~/.claude.json a.txt", false, ""},
		{"git log -1 -- WORK/a.txt", true, ""}, // an absolute path inside the worktree
		// Paths outside the working directories (git diff would compare them with an implicit --no-index): Claude Code
		// checks them itself.

		// The platform's deny lines hold against the operator's own wide allow line.
		{"git log -1", true, gitAll},
		{"git commit --allow-empty -m x", false, gitAll},
		{"git log -1 --output=OUT/o8", false, gitAll},
		{"git -C OTHER log -1", false, gitAll},
	}
	if out, _ := exec.Command(bin, "--version").Output(); !strings.HasPrefix(string(out), verifiedClaude) { //nolint:noctx // a version query
		t.Logf("Claude Code %q: verified with %s", strings.TrimSpace(string(out)), verifiedClaude)
	}
	for _, c := range cases {
		t.Run(c.cmd+c.machine, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			home, work, state, marks, outside, other := filepath.Join(root, "home"), filepath.Join(root, "ws"),
				filepath.Join(root, "state"), filepath.Join(root, "marks"), filepath.Join(root, "outside"), filepath.Join(root, "other")
			for _, d := range []string{home, work, state, marks, outside, other} {
				if err := os.MkdirAll(d, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			putFile(t, home, ".claude.json", `{"hasCompletedOnboarding":true}`)
			if c.machine != "" {
				putFile(t, home, ".claude/settings.json", c.machine)
			}
			// As in production: the worktree is a linked worktree of the runner's mirror, its git directory outside it.
			gitOut(t, other, "init", "-q", "-b", "trunk")
			putFile(t, other, "a.txt", "one\n")
			gitOut(t, other, "add", "a.txt")
			gitOut(t, other, "commit", "-q", "-m", "first")
			mirror := filepath.Join(root, "mirror.git")
			gitOut(t, root, "clone", "-q", "--bare", other, mirror)
			gitOut(t, mirror, "worktree", "add", "-q", work, "trunk")
			putFile(t, work, "a.txt", "two\n")
			head := gitOut(t, work, "rev-parse", "HEAD")
			cmd := strings.NewReplacer("OUT", outside, "MARK", marks, "OTHER", other, "WORK", work).Replace(c.cmd)

			api, result := fakeAnthropicBash(t, cmd)
			a := &Adapter{Dialect: Claude{}, Config: Config{Binary: bin, Home: home, Path: "/usr/bin:/bin:" + filepath.Dir(bin),
				Env: []string{"ANTHROPIC_API_KEY=sk-ant-test", "ANTHROPIC_BASE_URL=" + api.URL}}}
			g := &Agents{Adapters: map[string]*Adapter{domain.AgentClaude: a}}
			pc, err := g.Prepare(state, domain.AgentRequest{Agent: domain.AgentClaude, Workdir: work, Timeout: time.Minute},
				"hello", domain.PermissionsSafe)
			if err != nil {
				t.Fatal(err)
			}
			x := exec.Command(pc.Path, pc.Args...) //nolint:gosec,noctx // the production command, bounded below
			x.Dir, x.Env, x.Stdin = pc.Dir, pc.Env, strings.NewReader("hello")
			if err := x.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- x.Wait() }()
			select {
			case <-done:
			case <-time.After(90 * time.Second):
				_ = x.Process.Kill()
				t.Fatal("claude did not end")
			}
			res := result()
			if res == "" {
				t.Fatal("no tool result")
			}
			ran := !strings.Contains(res, `"is_error":true`)
			if ran != c.allowed {
				t.Errorf("ran = %v, want %v: %s", ran, c.allowed, res)
			}
			if c.allowed {
				return
			}
			for _, d := range []string{marks, outside} {
				if es, _ := os.ReadDir(d); len(es) > 0 {
					t.Errorf("%s written: %v", d, es)
				}
			}
			if got := gitOut(t, work, "rev-parse", "HEAD"); got != head {
				t.Errorf("HEAD moved to %s", got)
			}
			if got := gitOut(t, work, "branch", "--format=%(refname:short)"); got != "trunk" {
				t.Errorf("branches: %q", got)
			}
			if cfg, _ := os.ReadFile(filepath.Join(mirror, "config")); strings.Contains(string(cfg), "name = x") {
				t.Error("config written")
			}
		})
	}
}

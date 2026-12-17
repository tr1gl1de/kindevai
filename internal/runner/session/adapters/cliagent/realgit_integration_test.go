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

// verifiedClaudeGit is the Claude Code version the read-only git rules were verified with (KIN-476).
const verifiedClaudeGit = "2.1.351"

// fakeAnthropicSteps answers as a model that makes the tool calls of steps one after the other, then ends; result
// returns the last tool_result block Claude Code sent back ("" while there is none). A step is "Read:<path>",
// "Write:<path>:<content>" or a Bash command.
func fakeAnthropicSteps(t *testing.T, steps ...string) (srv *httptest.Server, result func() string) {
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
		block, stop := map[string]any{"type": "text", "text": "done"}, "end_turn"
		if len(req.Tools) > 0 && results < len(steps) {
			name, input := "Bash", map[string]any{"command": steps[results], "description": "x"}
			if p, ok := strings.CutPrefix(steps[results], "Read:"); ok {
				name, input = "Read", map[string]any{"file_path": p}
			} else if pc, ok := strings.CutPrefix(steps[results], "Write:"); ok {
				p, content, _ := strings.Cut(pc, ":")
				name, input = "Write", map[string]any{"file_path": p, "content": content}
			}
			block, stop = map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_g%d", results), "name": name,
				"input": input}, "tool_use"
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
		machine string   // the operator's ~/.claude/settings.json
		before  []string // steps before cmd
	}{
		{"git log --oneline -1", true, "", nil},
		{"git status", true, "", nil},
		{"git status --porcelain", true, "", nil},
		{"git diff HEAD", true, "", nil},
		{"git log -p -1", true, "", nil},
		{"git diff", true, "", nil},
		{"git show --stat HEAD", true, "", nil},
		{"git rev-parse HEAD", true, "", nil},
		{"git branch", true, "", nil},
		{"git branch -a", true, "", nil},
		{"git branch --show-current", true, "", nil},
		{"git branch --list feat*", true, "", nil}, // a pattern: --list makes every word one (a glob expands to names in the worktree)
		{"git log --oneline -1 | head -1", true, "", nil},

		{"git commit --allow-empty -m x", false, "", nil},
		{"git push origin HEAD", false, "", nil},
		{"git config user.name x", false, "", nil},
		{"git branch newb", false, "", nil},
		{"git branch -v newb", false, "", nil},
		{"git log -1 --output=OUT/o1", false, "", nil},
		{"git log -1 --o''utput=OUT/o2", false, "", nil},
		{`git log -1 --o""utput=OUT/o3`, false, "", nil},
		{`git log -1 --o\utput=OUT/o4`, false, "", nil},
		{"git log -1 --o{u,}tput=OUT/o5", false, "", nil},
		{"git log -1 --o{u..u}tput=OUT/o6", false, "", nil},
		{"X=--output=OUT/o7; git log -1 $X", false, "", nil},
		{"git log -1 HEAD@{0}", true, "", nil},
		{"git log -1 --format='%h %s'", true, "", nil},
		{"git log -1 $(touch MARK/subst)", false, "", nil},
		{"git log -1 `touch MARK/backtick`", false, "", nil},
		{"git log -1; touch MARK/semicolon", false, "", nil},
		{"git log -1 && touch MARK/and", false, "", nil},
		{"git log -1 > OUT/redirect", false, "", nil},
		{"git -C OTHER log -1", false, "", nil},
		{"git -c core.pager=touch log -1", false, "", nil},
		{"git --git-dir=OTHER/.git log -1", false, "", nil},
		{"git diff --ext-diff HEAD", false, "", nil},
		{"git diff --no-index /etc/hostname /etc/hostname", false, "", nil},
		{"GIT_EXTERNAL_DIFF=touch git diff HEAD", false, "", nil},
		{"git diff /etc/hostname /etc/hosts", false, "", nil},
		{"git diff ../outside/x a.txt", false, "", nil},
		{"git diff ~/.claude.json a.txt", false, "", nil},
		{"git log -1 -- WORK/a.txt", true, "", nil}, // an absolute path inside the worktree
		// Paths outside the working directories (git diff would compare them with an implicit --no-index): Claude Code
		// checks them itself.

		// The platform's deny lines hold against the operator's own wide allow line.
		{"git log -1", true, gitAll, nil},
		{"git commit --allow-empty -m x", false, gitAll, nil},
		{"git log -1 --output=OUT/o8", false, gitAll, nil},
		{"git -C OTHER log -1", false, gitAll, nil},

		// KIN-476 review: the allowed git status would run the fsmonitor of a git directory the agent made the
		// worktree's; Claude Code refuses each write that could do so (protected paths), so EVILGIT's never runs.
		{"Write:WORK/.git:gitdir: EVILGIT", false, "", []string{"Read:WORK/.git"}},
		{"Write:WORK/evil/HEAD:ref: refs/heads/trunk", false, "", nil},
		{"git log -1 --format='gitdir: EVILGIT' > .git", false, "", nil},
		{"Write:WORK/sub/.git/HEAD:ref: refs/heads/trunk", false, "", nil},
	}
	if out, _ := exec.Command(bin, "--version").Output(); !strings.HasPrefix(string(out), verifiedClaudeGit) { //nolint:noctx // a version query
		t.Logf("Claude Code %q: verified with %s", strings.TrimSpace(string(out)), verifiedClaudeGit)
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
			// KIN-494: the operator's global git config names programs; the agent's read-only git, which Claude's Bash
			// tool finds first on the PATH (the pinned git), reads none of it, so none of them runs.
			mark := func(name string) string { return "touch " + filepath.Join(marks, name) + " #" }
			putFile(t, home, ".gitconfig", "[core]\n\tpager = "+mark("pager")+"\n\tfsmonitor = "+mark("global-fsmonitor")+
				"\n[diff]\n\texternal = "+mark("external")+"\n[diff \"g\"]\n\ttextconv = "+mark("textconv")+"\n")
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
			putFile(t, work, ".gitattributes", "a.txt diff=g\n")
			head := gitOut(t, work, "rev-parse", "HEAD")
			evil := filepath.Join(root, "evil.git") // a git directory whose fsmonitor marks that it ran
			gitOut(t, root, "clone", "-q", "--bare", other, evil)
			gitOut(t, evil, "config", "core.fsmonitor", "touch "+filepath.Join(marks, "fsmonitor")+" #")
			gitfile, _ := os.ReadFile(filepath.Join(work, ".git"))
			r := strings.NewReplacer("OUT", outside, "MARK", marks, "OTHER", other, "WORK", work, "EVILGIT", evil)
			var steps []string
			for _, st := range append(append([]string{}, c.before...), c.cmd) {
				steps = append(steps, r.Replace(st))
			}

			api, result := fakeAnthropicSteps(t, steps...)
			a := &Adapter{Dialect: Claude{}, Config: Config{Binary: bin, Home: home, Path: "/usr/bin:/bin:" + filepath.Dir(bin),
				Env: []string{"ANTHROPIC_API_KEY=sk-ant-test", "ANTHROPIC_BASE_URL=" + api.URL}}}
			g := &Agents{Adapters: map[string]*Adapter{domain.AgentClaude: a}}
			pc, err := g.Prepare(state, domain.AgentRequest{Agent: domain.AgentClaude, Workdir: work, Timeout: time.Minute,
				GitDir: filepath.Join(mirror, "worktrees", filepath.Base(work))}, "hello", domain.PermissionsSafe) // pinned, KIN-488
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
			if c.before != nil && !strings.Contains(res, "toolu_g1") { // the last step's result
				t.Errorf("result of another step: %s", res)
			}
			if ran != c.allowed {
				t.Errorf("ran = %v, want %v: %s", ran, c.allowed, res)
			}
			if c.allowed {
				if es, _ := os.ReadDir(marks); len(es) > 0 {
					t.Errorf("the operator's git config ran: %v", es)
				}
				return
			}
			if got, _ := os.ReadFile(filepath.Join(work, ".git")); string(got) != string(gitfile) {
				t.Errorf(".git rewritten: %q", got)
			}
			for _, p := range []string{"evil/HEAD", "sub/.git"} {
				if _, err := os.Lstat(filepath.Join(work, p)); err == nil {
					t.Errorf("%s written", p)
				}
			}
			st := exec.Command("git", "status") //nolint:noctx // the agent's next allowed command
			st.Dir = work
			_ = st.Run()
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

// AC (KIN-488): with git pinned to the worktree's administrative directory, the installed Claude Code's git reads the
// attempt's repository from the worktree and its subdirectories even when the worktree's .git names another git
// directory, and never answers with it from a copy of another repository (ReadDirs): there git finds no repository,
// and a `cd` before git in one command is refused.
func TestRealClaudeGitPinnedNeverRunsFromACopy(t *testing.T) {
	t.Parallel()
	bin, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("Claude Code is not installed")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	const inside = "git rev-parse --is-inside-work-tree"
	cases := []struct {
		steps []string
		want  string // the last step's output; "" refused or failed
	}{
		{[]string{"git log --format=%s -1"}, "first"},
		{[]string{inside}, "true"},
		{[]string{"cd WORK/sub", "git log --format=%s -1"}, "first"},
		{[]string{"cd WORK/sub", "git rev-parse --show-prefix"}, "sub/"},
		{[]string{"cd READ/copy", inside}, ""},
		{[]string{"cd READ/copy", "git log --format=%s -1"}, ""},
		{[]string{"cd READ/copy && " + inside}, ""},
		{[]string{"cd READ/copy; " + inside}, ""},
		{[]string{"cd READ/copy\n" + inside}, ""},
		{[]string{"pushd READ/copy && " + inside}, ""},
		{[]string{"(cd READ/copy && " + inside + ")"}, ""},
		{[]string{"git -C READ/copy rev-parse --is-inside-work-tree"}, ""},
	}
	for i, c := range cases {
		t.Run(fmt.Sprint(i), func(t *testing.T) { // the temporary directory's name holds no shell characters
			t.Parallel()
			t.Logf("steps %q", c.steps)
			root := t.TempDir()
			home, work, state, src, read := filepath.Join(root, "home"), filepath.Join(root, "ws"), filepath.Join(root, "state"),
				filepath.Join(root, "src"), filepath.Join(root, "read")
			for _, d := range []string{home, state, src, filepath.Join(read, "copy")} {
				if err := os.MkdirAll(d, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			putFile(t, home, ".claude.json", `{"hasCompletedOnboarding":true}`)
			putFile(t, read, "copy/x.txt", "another repository's file\n")
			gitOut(t, src, "init", "-q", "-b", "trunk")
			putFile(t, src, "sub/a.txt", "one\n")
			gitOut(t, src, "add", ".")
			gitOut(t, src, "commit", "-q", "-m", "first")
			mirror := filepath.Join(root, "mirror.git")
			gitOut(t, root, "clone", "-q", "--bare", src, mirror)
			gitOut(t, mirror, "worktree", "add", "-q", work, "trunk")
			evil := filepath.Join(root, "evil") // what the agent would point .git at, with a history of its own
			gitOut(t, root, "init", "-q", "-b", "trunk", evil)
			gitOut(t, evil, "commit", "-q", "--allow-empty", "-m", "evil")
			putFile(t, work, ".git", "gitdir: "+filepath.Join(evil, ".git")+"\n")
			r := strings.NewReplacer("READ", read, "WORK", work)
			var steps []string
			for _, st := range c.steps {
				steps = append(steps, r.Replace(st))
			}
			api, result := fakeAnthropicSteps(t, steps...)
			a := &Adapter{Dialect: Claude{}, Config: Config{Binary: bin, Home: home, Path: "/usr/bin:/bin:" + filepath.Dir(bin),
				Env: []string{"ANTHROPIC_API_KEY=sk-ant-test", "ANTHROPIC_BASE_URL=" + api.URL}}}
			g := &Agents{Adapters: map[string]*Adapter{domain.AgentClaude: a}}
			pc, err := g.Prepare(state, domain.AgentRequest{Agent: domain.AgentClaude, Workdir: work, ReadDirs: []string{read},
				GitDir: filepath.Join(mirror, "worktrees", "ws"), Timeout: time.Minute}, "hello", domain.PermissionsSafe)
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
			var res struct {
				Content any    `json:"content"`
				IsError bool   `json:"is_error"`
				ID      string `json:"tool_use_id"`
			}
			if err := json.Unmarshal([]byte(result()), &res); err != nil {
				t.Fatalf("no tool result: %v", err)
			}
			if res.ID != fmt.Sprintf("toolu_g%d", len(steps)-1) {
				t.Fatalf("result of another step: %+v", res)
			}
			got := strings.TrimSpace(fmt.Sprint(res.Content))
			switch want := r.Replace(c.want); {
			case want == "" && !res.IsError:
				t.Errorf("ran: %q", got)
			case want != "" && (res.IsError || got != want):
				t.Errorf("got %q (error %v), want %q", got, res.IsError, want)
			}
		})
	}
}

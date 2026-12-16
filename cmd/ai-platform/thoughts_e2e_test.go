package main

import (
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/livethoughts"
	sessionapp "github.com/tr1gl1de/kindevai/internal/runner/session/app"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

const (
	thoughtMark = "THOUGHT-MARK-91c2" // only in the agent's thinking
	spokenMark  = "SPOKEN-MARK-77d0"  // in what the agent says: it must be found, so that the search is known to work
)

// The fake CLIs print all they think in every shape and what they say, then wait for the file RELEASE, so that the search
// meets a running attempt with everything already written; Claude's shapes are those of 2.1.347, Codex's of its source.
const (
	fakeClaude = `#!/bin/sh
cat > /dev/null
s='"session_id":"2e09f582-b226-4d32-b186-82390622e9ce","parent_tool_use_id":null'
delta() { printf '{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"%s"}},%s}\n' "$1" "$s"; }
printf '{"type":"system","subtype":"init","model":"opus","claude_code_version":"2.1.347",%s}\n' "$s"
delta 'First THOUGHT-MARK-91c2\\n'
printf '{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"First THOUGHT-MARK-91c2","signature":"x"},{"type":"text","text":"SPOKEN-MARK-77d0"}]},%s}\n' "$s"
printf '{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"Second THOUGHT-MARK-91c2"}]},%s}\n' "$s"
i=0; while [ ! -e "RELEASE" ] && [ $i -lt 1200 ]; do sleep 0.1; i=$((i+1)); done
printf '{"type":"result","subtype":"success","is_error":false,"result":"done","num_turns":1,"usage":{"input_tokens":1,"output_tokens":1},%s}\n' "$s"
printf '{"type":"assistant","message":{"content":[{"type":"thinking","thinking":"Cut THOUGHT-MARK-91c2'
`
	fakeCodex = `#!/bin/sh
cat > /dev/null
echo '{"type":"thread.started","thread_id":"0199a213-81c0-7800-8aa1-bbab2a035a53"}'
echo '{"type":"item.completed","item":{"id":"item_0","type":"reasoning","text":"**THOUGHT-MARK-91c2**"}}'
echo '{"type":"item.completed","item":{"id":"item_1","type":"agent_message","text":"SPOKEN-MARK-77d0"}}'
i=0; while [ ! -e "RELEASE" ] && [ $i -lt 1200 ]; do sleep 0.1; i=$((i+1)); done
echo '{"type":"turn.completed","usage":{"input_tokens":1,"cached_input_tokens":0,"output_tokens":1}}'
`
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// filesWith lists the regular files under dir that hold s.
func filesWith(t *testing.T, dir, s string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) { // the running attempt removed it
			return nil
		}
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		b, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if bytes.Contains(b, []byte(s)) {
			out = append(out, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// KIN-371, the owner's condition: the thinking of a running attempt is seen live by those who may see its log, and is
// stored nowhere: not in the database, the data directories of the Control Plane and the runner, their logs or an
// export, neither while the attempt runs nor after it.
func TestLiveThinkingIsShownAndStoredNowhere(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, agent, script string
		cancel              bool
	}{{"claude", "claude", fakeClaude, false}, {"codex", "codex", fakeCodex, false}, {"cancelled", "claude", fakeClaude, true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			thinkingStoredNowhere(t, c.agent, c.script, c.cancel)
		})
	}
}

func thinkingStoredNowhere(t *testing.T, agent, script string, cancel bool) {
	t.Helper()
	e2eSlot(t)
	logs := &syncBuf{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	cpDir, runDir, bin := newDataDir(t), t.TempDir(), t.TempDir()
	releaseFile := filepath.Join(bin, "release")
	if err := os.WriteFile(filepath.Join(bin, agent), []byte(strings.Replace(script, "RELEASE", releaseFile, 1)), 0o700); err != nil { //nolint:gosec // executable fake CLI
		t.Fatal(err)
	}
	pool := &onePool{}
	cp := startCPTuned(t, cpDir, "127.0.0.1:0", nil, &e2eClock{}, logger,
		func(inst *bootstrap.Installation, wf *workflowapp.Service, gw *runnersgw.Handler, ch *runnersapp.Channel) {
			wf.Runners, wf.Agents = pool, plannerRouter{agent: agent}
			wf.Planning, wf.Discussion = workflowdb.New(inst.DB), workflowdb.New(inst.DB)
			wireThoughts(wf, gw, ch, logger, true, false)
		})
	id, key := cp.seed(t, "p1")
	thoughts := &sessionapp.Thoughts{}
	startRunnerTuned(t, runDir, cp.addr, id, key, nil, nil, nil, 0, func(x *sessionapp.Executor, ch *connapp.Channel) []connapp.LinkHandler {
		x.Logger, ch.Logger = logger, logger
		x.Thoughts = thoughts
		dialect, err := cliagent.DialectFor(agent)
		if err != nil {
			t.Fatal(err)
		}
		x.Agents = &cliagent.Agents{Poll: 5 * time.Millisecond, Adapters: map[string]*cliagent.Adapter{agent: {
			Dialect: dialect, Config: cliagent.Config{Binary: filepath.Join(bin, agent), Home: t.TempDir()}}}}
		return []connapp.LinkHandler{&livethoughts.Link{Source: thoughts, Every: 10 * time.Millisecond}}
	})
	waitFor(t, "the grant", func() (bool, string) { return thoughts.Wanted(), "not granted" })
	pool.mu.Lock()
	pool.ids = []string{id}
	pool.mu.Unlock()
	task, err := cp.wf.CreateTaskAs(t.Context(), ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Add a login endpoint"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cp.wf.StartPlanning(t.Context(), ownerP, task.ID); err != nil {
		t.Fatal(err)
	}
	taskID := task.ID
	d := cp.waitTask(t, taskID, func(d workflowapp.TaskDetail) bool {
		return d.Planning != nil && d.Planning.State == workflow.PlanningRunning
	})
	step, fence := d.Planning.StepID(), d.Planning.Fence

	var seen workflowapp.AttemptThinking
	waitFor(t, "the thinking", func() (bool, string) {
		var err error
		if seen, err = cp.wf.AttemptThinking(t.Context(), ownerP, taskID, step, fence, 0); err != nil {
			t.Fatal(err)
		}
		return strings.Contains(seen.Text, thoughtMark), seen.State + "\n" + logs.String()
	})
	if seen.State != workflowapp.ThinkingText || !seen.Active || seen.Next == 0 {
		t.Fatalf("thinking %+v", seen)
	}
	stranger := auth.Principal{UserID: "u2", Login: "stranger"}
	if _, err := cp.wf.AttemptThinking(t.Context(), stranger, taskID, step, fence, 0); !errors.Is(err, workflow.ErrNotFound) {
		t.Fatalf("a person who may not see the task: %v", err)
	}
	nowhere := func(when string) {
		t.Helper()
		for _, dir := range []string{cpDir, runDir} {
			if f := filesWith(t, dir, thoughtMark); len(f) > 0 {
				t.Errorf("%s: the thinking is in %q", when, f)
			}
		}
		if strings.Contains(logs.String(), thoughtMark) {
			t.Errorf("%s: the thinking is in the log", when)
		}
	}
	// All was printed and is on its way: the runner's own files, its spool and the database hold what the agent said.
	waitFor(t, "what the agent said", func() (bool, string) {
		run, stored := filesWith(t, runDir, spokenMark), filesWith(t, cpDir, spokenMark)
		return len(run) > 0 && len(stored) > 0, strings.Join(append(run, stored...), " ")
	})
	nowhere("while it runs")

	if cancel {
		if _, err := cp.wf.CancelTaskAs(t.Context(), ownerP, taskID, "not needed"); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(releaseFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cp.waitTask(t, taskID, func(d workflowapp.TaskDetail) bool { // "done" is no plan: the planner gives up or repeats
		return d.Planning.State != workflow.PlanningRunning || d.Planning.Fence > fence
	})
	after, err := cp.wf.AttemptThinking(t.Context(), ownerP, taskID, step, fence, 0)
	if err != nil || after != (workflowapp.AttemptThinking{State: workflowapp.ThinkingEnded}) {
		t.Fatalf("after the end: %+v %v", after, err)
	}
	if v, ok := cp.wf.Thinking.Thinking(step, fence, 0); ok {
		t.Fatalf("still in memory: %+v", v)
	}
	waitFor(t, "the runner to forget the attempt", func() (bool, string) {
		f := filesWith(t, filepath.Join(runDir, "attempts"), spokenMark)
		return len(f) == 0, strings.Join(f, " ")
	})
	nowhere("after the end")
	if f := filesWith(t, cpDir, spokenMark); len(f) == 0 {
		t.Error("the search does not find what the agent said: it proves nothing")
	}
	cp.stop()
	nowhere("after the Control Plane stopped")

	out := filepath.Join(t.TempDir(), "export.tar.gz")
	if err := exportCmd(t.Context(), []string{"--data-dir", cpDir, "--out", out, "--without-key"}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tar, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	holds := func(s string) bool { return bytes.Contains(tar, []byte(s)) }
	if holds(thoughtMark) || !holds(spokenMark) {
		t.Errorf("export: thinking %v, spoken %v", holds(thoughtMark), holds(spokenMark))
	}
}

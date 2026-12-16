package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/protocol"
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

// fakeChatClaude thinks (THOUGHT-MARK), writes its answer in pieces, waits for RELEASE and ends with the whole answer;
// it records its arguments in ARGS.
const fakeChatClaude = `#!/bin/sh
cat > /dev/null
echo "$@" > "ARGS"
s='"session_id":"2e09f582-b226-4d32-b186-82390622e9ce","parent_tool_use_id":null'
ev() { printf '{"type":"stream_event","event":%s,%s}\n' "$1" "$s"; }
printf '{"type":"system","subtype":"init","model":"opus","claude_code_version":"2.1.347",%s}\n' "$s"
ev '{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"First THOUGHT-MARK-91c2"}}'
ev '{"type":"content_block_stop","index":0}'
ev '{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"LIVE-ANSWER "}}'
ev '{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"in two pieces\n"}}'
i=0; while [ ! -e "RELEASE" ] && [ $i -lt 1200 ]; do sleep 0.1; i=$((i+1)); done
ev '{"type":"content_block_stop","index":1}'
printf '{"type":"assistant","message":{"content":[{"type":"text","text":"LIVE-ANSWER in two pieces"}]},%s}\n' "$s"
printf '{"type":"result","subtype":"success","is_error":false,"result":"LIVE-ANSWER in two pieces","num_turns":1,"usage":{"input_tokens":1,"output_tokens":1},%s}\n' "$s"
`

// KIN-420 AC, end to end with a fake CLI: a chat turn's answer reaches a reader of the task while the CLI writes it;
// with the answer granted and the thinking not, Claude is asked for partial messages but not for thinking summaries,
// the thinking is "off" and stored nowhere; once the turn ends the stored answer is the one that counts.
func TestChatAnswerStreamsEndToEnd(t *testing.T) {
	t.Parallel()
	e2eSlot(t)
	logs := &syncBuf{}
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	cpDir, runDir, bin := newDataDir(t), t.TempDir(), t.TempDir()
	releaseFile, argsFile := filepath.Join(bin, "release"), filepath.Join(bin, "args")
	script := strings.NewReplacer("RELEASE", releaseFile, "ARGS", argsFile).Replace(fakeChatClaude)
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o700); err != nil { //nolint:gosec // executable fake CLI
		t.Fatal(err)
	}
	pool := &onePool{}
	cp := startCPTuned(t, cpDir, "127.0.0.1:0", nil, &e2eClock{}, logger,
		func(inst *bootstrap.Installation, wf *workflowapp.Service, gw *runnersgw.Handler, ch *runnersapp.Channel) {
			wf.Runners, wf.Agents = chatPool{pool}, plannerRouter{agent: "claude"}
			wf.Planning, wf.Discussion, wf.Chats = workflowdb.New(inst.DB), workflowdb.New(inst.DB), workflowdb.New(inst.DB)
			wireThoughts(wf, gw, ch, logger, false, true)
		})
	id, key := cp.seed(t, "p1")
	thoughts := &sessionapp.Thoughts{}
	startRunnerTuned(t, runDir, cp.addr, id, key, nil, nil, nil, 0, func(x *sessionapp.Executor, ch *connapp.Channel) []connapp.LinkHandler {
		x.Logger, ch.Logger = logger, logger
		x.Thoughts = thoughts
		dialect, err := cliagent.DialectFor("claude")
		if err != nil {
			t.Fatal(err)
		}
		x.Agents = &cliagent.Agents{Poll: 5 * time.Millisecond, Adapters: map[string]*cliagent.Adapter{"claude": {
			Dialect: dialect, Config: cliagent.Config{Binary: filepath.Join(bin, "claude"), Home: t.TempDir()}}}}
		return []connapp.LinkHandler{&livethoughts.Link{Source: thoughts, Every: 10 * time.Millisecond}}
	})
	waitFor(t, "the grant", func() (bool, string) { return thoughts.AnswersWanted() && !thoughts.Wanted(), "not granted" })
	advertise(t, cp, id, append(protocol.LegacyCommands(), protocol.CapabilityChat)...)
	pool.mu.Lock()
	pool.ids = []string{id}
	pool.mu.Unlock()
	ctx := t.Context()
	task, err := cp.wf.CreateTaskAs(ctx, ownerP, workflowapp.ManualTask{ProjectID: "p1", Title: "Add a login endpoint"})
	if err != nil {
		t.Fatal(err)
	}
	asked, err := cp.wf.AskTaskChat(ctx, ownerP, task.ID, "Why no rate limit?", "")
	if err != nil {
		t.Fatal(err)
	}
	var live workflowapp.ChatLive
	waitFor(t, "the answer while it is written", func() (bool, string) {
		if live, err = cp.wf.TaskChatLive(ctx, ownerP, task.ID, asked.Turn.ID, 0, 0); err != nil {
			t.Fatal(err)
		}
		return strings.Contains(live.Answer.Text, "LIVE-ANSWER in two pieces"), live.Answer.State + " " + string(live.Turn.State) + " " + strconv.Quote(live.Answer.Text)
	})
	if live.Turn.State != workflow.ChatRunning || live.Answer.State != workflowapp.ThinkingText || live.Thinking.State != workflowapp.ThinkingOff {
		t.Fatalf("live %+v", live)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil || !strings.Contains(string(args), "--include-partial-messages") || strings.Contains(string(args), "showThinkingSummaries") {
		t.Fatalf("the CLI's arguments %q %v", args, err)
	}
	if err := os.WriteFile(releaseFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the stored answer", func() (bool, string) {
		th, err := cp.wf.TaskChat(ctx, ownerP, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		return len(th.Messages) == 2 && th.Messages[1].Message.Text == "LIVE-ANSWER in two pieces", logs.String()
	})
	if live, err = cp.wf.TaskChatLive(ctx, ownerP, task.ID, asked.Turn.ID, 0, 0); err != nil || live.Answer.State != workflowapp.ThinkingEnded ||
		live.Answer.Text != "" {
		t.Fatalf("after the end: %+v %v", live, err)
	}
	for _, dir := range []string{cpDir, runDir} {
		if f := filesWith(t, dir, thoughtMark); len(f) > 0 {
			t.Errorf("the thinking is in %q", f)
		}
	}
	if strings.Contains(logs.String(), thoughtMark) {
		t.Error("the thinking is in the log")
	}
}

package main

import (
	"context"
	"crypto/rand"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	orchhttp "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/httpapi"
	orchdb "github.com/tr1gl1de/kindevai/internal/orchestrator/adapters/sqlite"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	connapp "github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/livethoughts"
	sessionapp "github.com/tr1gl1de/kindevai/internal/runner/session/app"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// fakeOrchestratorClaude writes the contract's JSON in pieces, waits for RELEASE and ends with the whole answer.
const fakeOrchestratorClaude = `#!/bin/sh
cat > /dev/null
s='"session_id":"2e09f582-b226-4d32-b186-82390622e9ce","parent_tool_use_id":null'
ev() { printf '%s\n' '{"type":"stream_event","event":'"$1,$s}"; }
printf '%s\n' '{"type":"system","subtype":"init","model":"opus","claude_code_version":"2.1.347",'"$s}"
: > "STARTED"
ev '{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"{\"reply\":\"LIVE-REPLY in \\\"two\\\" "}}'
ev '{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pieces of one line"}}'
i=0; while [ ! -e "RELEASE" ] && [ $i -lt 1200 ]; do sleep 0.1; i=$((i+1)); done
ev '{"type":"content_block_stop","index":0}'
printf '%s\n' '{"type":"result","subtype":"success","is_error":false,"result":"{\"reply\":\"LIVE-REPLY in \\\"two\\\" pieces of one line\",\"actions\":[]}","num_turns":1,"usage":{"input_tokens":1,"output_tokens":1},'"$s}"
`

// allManage lets everybody use every chat.
type allManage struct{ orchapp.Access }

func (allManage) CanManage(context.Context, string, string) (bool, error) { return true, nil }

// KIN-700, end to end with a fake CLI: the reply of a project chat's run reaches the reader while the CLI writes it,
// without the JSON around it and stored nowhere; a panel that grants no live answers works as before.
func TestOrchestratorReplyStreamsEndToEnd(t *testing.T) {
	t.Parallel()
	for name, granted := range map[string]bool{"granted": true, "no live answers": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e2eSlot(t)
			logs := &syncBuf{}
			logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			cpDir, runDir, bin := newDataDir(t), t.TempDir(), t.TempDir()
			release, started := filepath.Join(bin, "release"), filepath.Join(bin, "started")
			script := strings.NewReplacer("RELEASE", release, "STARTED", started).Replace(fakeOrchestratorClaude)
			if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o700); err != nil { //nolint:gosec // executable fake CLI
				t.Fatal(err)
			}
			pool := &onePool{}
			h := &orchhttp.Handler{}
			var svc *orchapp.Service
			cp := startCPTuned(t, cpDir, "127.0.0.1:0", nil, &e2eClock{}, logger,
				func(inst *bootstrap.Installation, wf *workflowapp.Service, gw *runnersgw.Handler, ch *runnersapp.Channel) {
					wf.Runners, wf.Agents = chatPool{pool}, plannerRouter{agent: "claude"}
					wf.Planning, wf.Discussion, wf.Chats = workflowdb.New(inst.DB), workflowdb.New(inst.DB), workflowdb.New(inst.DB)
					wireThoughts(wf, gw, ch, logger, false, granted)
					svc = &orchapp.Service{Repo: orchdb.New(inst.DB), Audit: newAudit(inst, logger).Service, Tx: db.Transactor{DB: inst.DB},
						Access: allManage{}, Tasks: orchestratorTasks{inst.DB}, Now: time.Now, NewID: rand.Text, Logger: logger}
					_ = wireOrchestratorRuns(inst.DB, nil, svc, h, wf, ch, logger) // not started: the test asks itself
					wireOrchestratorAnswers(gw, h.Runs, logger)
				})
			id, key := cp.seed(t, "p1")
			thoughts := &sessionapp.Thoughts{}
			startRunnerTuned(t, runDir, cp.addr, id, key, nil, nil, nil, 0, func(x *sessionapp.Executor, ch *connapp.Channel) []connapp.LinkHandler {
				x.Logger, ch.Logger, x.Thoughts = logger, logger, thoughts
				dialect, err := cliagent.DialectFor("claude")
				if err != nil {
					t.Fatal(err)
				}
				x.Agents = &cliagent.Agents{Poll: 5 * time.Millisecond, Adapters: map[string]*cliagent.Adapter{"claude": {
					Dialect: dialect, Config: cliagent.Config{Binary: filepath.Join(bin, "claude"), Home: t.TempDir()}}}}
				return []connapp.LinkHandler{&livethoughts.Link{Source: thoughts, Every: 10 * time.Millisecond}}
			})
			if granted {
				waitFor(t, "the grant", func() (bool, string) { return thoughts.AnswersWanted(), "not granted" })
			}
			pool.mu.Lock()
			pool.ids = []string{id}
			pool.mu.Unlock()
			ctx := t.Context()
			if _, err := svc.PostMessage(ctx, ownerP, "p1", "What is left?"); err != nil {
				t.Fatal(err)
			}
			_ = h.Runs.Kick(ctx, ownerP, "p1") // refused until the runner told what it can do; Tick tries again
			live := func() orchapp.Live {
				h.Runs.Tick(ctx) // a run no runner could take at once is placed again
				l, err := h.Runs.Live(ctx, ownerP, "p1", orchapp.LiveCursors{})
				if err != nil {
					t.Fatal(err)
				}
				return l
			}
			waitFor(t, "the CLI", func() (bool, string) {
				state := live().State
				_, err := os.Stat(started)
				return err == nil, string(state) + "\n" + logs.String()
			})
			if granted {
				waitFor(t, "the reply while it is written", func() (bool, string) {
					l := live()
					if l.Reply == nil {
						return false, logs.String()
					}
					if !strings.HasPrefix(`LIVE-REPLY in "two" pieces of one line`, l.Reply.Text) {
						t.Fatalf("live %q", l.Reply.Text)
					}
					return strings.HasPrefix(l.Reply.Text, `LIVE-REPLY in `), l.Reply.Text
				})
			} else if l := live(); l.Reply != nil || !l.Running {
				t.Fatalf("live %+v", l)
			}
			for _, dir := range []string{cpDir, runDir} {
				if f := filesWith(t, dir, "LIVE-REPLY"); len(f) > 0 {
					t.Errorf("the unfinished reply is in %q", f)
				}
			}
			if err := os.WriteFile(release, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the stored reply", func() (bool, string) {
				ms, _, err := svc.Messages(ctx, ownerP, "p1", 0, 0)
				if err != nil {
					t.Fatal(err)
				}
				return len(ms) == 2 && ms[0].Role == orchdomain.RoleAssistant && ms[0].Text == `LIVE-REPLY in "two" pieces of one line`, logs.String()
			})
			if l := live(); l.Reply != nil || l.State != orchdomain.RunAnswered {
				t.Fatalf("after the end %+v", l)
			}
		})
	}
}

// onlyProjects lists fixed projects: what the person manages now.
type onlyProjects []orchdomain.ProjectRef

func (o onlyProjects) Projects(context.Context, string) ([]orchdomain.ProjectRef, error) {
	return o, nil
}

// KIN-700: the main chat shows its run's growing reply too, as long as its reader manages every project the run was
// told of.
func TestMainChatLiveReplyStaysWithItsProjects(t *testing.T) {
	t.Parallel()
	c := newMainEnv(t)
	c.pool.set(map[string][]string{c.r1: {"p1", "p2"}})
	c.say(t, "what is left?")
	a := c.sent(t, c.r1, 1)
	if err := c.runs.AddAnswer("c1", c.r1, a.Step, a.Fence, `{"reply":"Both","actions":[{"title":"ACTION"}]}`); err != nil {
		t.Fatal(err)
	}
	if l := c.live(t); l.Reply == nil || l.Reply.Text != "Both" {
		t.Fatalf("live %+v", l.Reply)
	}
	c.svc.Projects = onlyProjects{{ID: "p1", Name: "Alpha"}}
	if l := c.live(t); l.Reply != nil || !l.Running {
		t.Fatalf("after p2 left the reader's reach: %+v", l)
	}
}

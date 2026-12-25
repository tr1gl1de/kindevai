package main

import (
	"context"
	"crypto/rand"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

// KIN-650: the project chat sees the tracker and acts in it, through the real operations of the tracker.

type keptRun struct {
	mu   sync.Mutex
	last orchapp.PlaceRequest
}

func (k *keptRun) Place(_ context.Context, r orchapp.PlaceRequest) (orchapp.Placement, bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if r.Compose != nil { // the main chat: the fake runner may serve every project
		r.Prompt, _, _ = r.Compose(orchapp.Target{RunnerID: "r1", Agent: "claude", Projects: r.Projects})
	}
	k.last = r
	return orchapp.Placement{RunnerID: "r1", Agent: "claude", Timeout: time.Minute}, true, nil
}
func (*keptRun) Cancel(context.Context, string, string, int64, string) error { return nil }

type chatEnv struct {
	e    *acceptanceEnv
	svc  *orchapp.Service
	runs *orchapp.Runs
	pl   *keptRun
}

func newChatEnv(t *testing.T, e *acceptanceEnv) chatEnv {
	t.Helper()
	logger := slog.New(slog.DiscardHandler)
	_, svc := newOrchestrator(e.cp.inst.DB, e.trk.Projects.svc, newAudit(e.cp.inst, logger), logger)
	pl := &keptRun{}
	runs := &orchapp.Runs{Svc: svc, Placer: pl, Brief: orchestratorBrief{e.cp.inst.DB, e.cp.wf}}
	svc.Executor, svc.NewID = orchestratorExecutor{e.cp.wf}, rand.Text
	wireOrchestratorTracker(runs, svc, e.trk, e.integ)
	return chatEnv{e: e, svc: svc, runs: runs, pl: pl}
}

// turn says the words, answers as the model would and returns the prompt and the actions of the message.
func (c chatEnv) turn(t *testing.T, words, answer string) (string, []orchdomain.ActionRecord) {
	t.Helper()
	ctx := t.Context()
	m, err := c.svc.PostMessage(ctx, ownerP, "p1", words)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.runs.Kick(ctx, ownerP, "p1"); err != nil {
		t.Fatal(err)
	}
	c.runs.Wait()
	req := c.pl.last
	if err := c.runs.Complete(ctx, req.StepID, "r1", req.Fence, answer, ""); err != nil {
		t.Fatal(err)
	}
	c.runs.Wait()
	all, _, err := c.svc.Actions(ctx, ownerP, "p1", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var out []orchdomain.ActionRecord
	for i := len(all) - 1; i >= 0; i-- {
		if all[i].MessageID == m.ID {
			out = append(out, all[i])
		}
	}
	return req.Prompt, out
}

func TestProjectChatWorksWithTheBuiltInBoard(t *testing.T) {
	t.Parallel()
	c := newChatEnv(t, newAcceptanceEnv(t, 0))
	created, err := c.e.trk.TaskReads.Writes.Create(t.Context(), ownerP, "p1", "Fix the cart", "Totals are wrong.", "")
	if err != nil {
		t.Fatal(err)
	}
	key := created.Key

	prompt, acts := c.turn(t, "what is in "+key, `{"reply":"Totals.","actions":[]}`)
	if !strings.Contains(prompt, "Totals are wrong.") || len(acts) != 0 {
		t.Fatal(prompt)
	}
	list, err := c.e.trk.TaskReads.List(t.Context(), ownerP, "p1", integrationsapp.TaskQuery{})
	if err != nil {
		t.Fatal(err)
	}
	stage := list.Stages[1]
	_, acts = c.turn(t, "move "+key+" to "+stage+" and comment "+key+": I will check it tomorrow",
		`{"reply":"ok","actions":[{"type":"comment_issue","key":"`+key+`","text":"I will check it tomorrow"},{"type":"set_stage","key":"`+key+`","stage":"`+stage+`"}]}`)
	for _, a := range acts {
		if a.Status != orchdomain.StatusApplied || a.Issue == nil || a.Issue.Title != "Fix the cart" {
			t.Fatalf("%+v %+v", a, a.Issue)
		}
	}
	v, err := c.e.trk.TaskReads.Task(t.Context(), ownerP, "p1", key)
	if err != nil || len(acts) != 2 || len(v.Comments) != 1 || v.Stage != stage {
		t.Fatalf("%+v %v %v", v, err, acts)
	}

	// KIN-670: a stage that closes the task is a card, whatever was said.
	closing := list.Stages[len(list.Stages)-1]
	_, acts = c.turn(t, "move "+key+" to "+closing, `{"reply":"ok","actions":[{"type":"set_stage","key":"`+key+`","stage":"`+closing+`"}]}`)
	if len(acts) != 1 || acts[0].Status != orchdomain.StatusPending {
		t.Fatalf("%s: %+v", closing, acts)
	}

	_, acts = c.turn(t, "create a task add refunds and start it",
		`{"reply":"ok","actions":[{"type":"create_issue","title":"Add refunds","start":true}]}`)
	if len(acts) != 2 || acts[0].Status != orchdomain.StatusApplied || acts[1].Type != "start_task" ||
		acts[1].Status != orchdomain.StatusApplied || len(acts[1].Tasks) != 1 {
		t.Fatalf("%+v", acts)
	}

	_, acts = c.turn(t, "start NOPE-7", `{"reply":"ok","actions":[{"type":"start_task","key":"NOPE-7"}]}`)
	if len(acts) != 1 || acts[0].Status != orchdomain.StatusFailed || acts[0].Reason != orchdomain.ReasonOtherProject {
		t.Fatalf("%+v", acts)
	}
}

func TestProjectChatWorksWithAYouTrackProject(t *testing.T) {
	t.Parallel()
	e := newAcceptanceEnv(t, 0)
	yt := shopBoard(t, e, "members", youtracktest.Issue{ID: "SHOP-1", Summary: "Pay by card", State: "Open", Description: "With a form.",
		Updated: time.Now().UnixMilli()})
	c := newChatEnv(t, e)
	prompt, acts := c.turn(t, "start SHOP-1 and move SHOP-1 to in progress",
		`{"reply":"ok","actions":[{"type":"start_task","key":"SHOP-1"},{"type":"set_stage","key":"SHOP-1","stage":"In Progress"}]}`)
	if !strings.Contains(prompt, "With a form.") || len(acts) != 2 {
		t.Fatal(prompt, acts)
	}
	for _, a := range acts {
		if a.Status != orchdomain.StatusApplied || a.Issue == nil || !strings.HasSuffix(a.Issue.URL, "/issue/SHOP-1") {
			t.Fatalf("%+v %+v", a, a.Issue)
		}
	}
	if len(acts[0].Tasks) != 1 || yt.Issue("SHOP-1").State != "In Progress" {
		t.Fatalf("%+v %s", acts[0], yt.Issue("SHOP-1").State)
	}
	// KIN-670: a stage that closes the issue is a card.
	_, acts = c.turn(t, "move SHOP-1 to done", `{"reply":"ok","actions":[{"type":"set_stage","key":"SHOP-1","stage":"Done"}]}`)
	if len(acts) != 1 || acts[0].Status != orchdomain.StatusPending {
		t.Fatalf("%+v", acts)
	}
}

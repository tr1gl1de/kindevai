package main

import (
	"log/slog"
	"maps"

	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// wireThoughts shows the thinking of running attempts (KIN-371) and, apart from it, the chat turns' answers while they
// are written (KIN-420): runners send each live only with its grant ("thinking", "answer"), it is held in memory until
// the attempt ends, and the task API serves the thinking to whoever may see the attempt's log and a chat answer to
// whoever may read the task. Without the thinking (--live-thinking=false) the CLIs are not asked for its summary and the
// API says "off"; without answers (--live-answer=false) a chat answer shows when it is complete.
func wireThoughts(wf *workflowapp.Service, gw *runnersgw.Handler, ch *runnersapp.Channel, logger *slog.Logger, thinking, answers bool) {
	if !thinking && !answers {
		return
	}
	live := &runnersapp.LiveThoughts{Check: runnerExecutions{wf}.CheckAttempt, Chat: chat}
	ch.AttemptEnded = live.End
	if thinking {
		maps.Copy(gw.Messages, runnersgw.ThoughtsMessages(live, logger))
		wf.Thinking = workflowThinking{live}
	}
	if answers {
		maps.Copy(gw.Messages, runnersgw.AnswerMessages(live, logger))
		wf.Answers = workflowThinking{live}
	}
}

// Answer is the chat turn's answer while it is written (KIN-420).
func (w workflowThinking) Answer(stepID string, fence, after int64) (workflowapp.ChatAnswerText, bool) {
	v, ok := w.live.Answer(stepID, fence, after)
	return workflowapp.ChatAnswerText(v), ok
}

// workflowThinking is the runners context's live thinking as the task API needs it.
type workflowThinking struct{ live *runnersapp.LiveThoughts }

func (w workflowThinking) Forget(stepID string, fence int64) { w.live.Forget(stepID, fence) }

func (w workflowThinking) Thinking(stepID string, fence, after int64) (workflowapp.AttemptThinking, bool) {
	v, ok := w.live.View(stepID, fence, after)
	if !ok {
		return workflowapp.AttemptThinking{}, false
	}
	t := workflowapp.AttemptThinking{State: workflowapp.ThinkingWaiting, Text: v.Text, From: v.From, Next: v.Next, Active: v.Active}
	switch {
	case v.Any:
		t.State = workflowapp.ThinkingText
	case v.Hidden:
		t.State = workflowapp.ThinkingHidden
	}
	return t, true
}

// wireOrchestratorAnswers shows the orchestrator's reply while it is written (KIN-700): the answers of its runs go to the
// chat's own window, which knows who holds the run. Call after wireThoughts; without the live answers it does nothing.
func wireOrchestratorAnswers(gw *runnersgw.Handler, runs *orchapp.Runs, logger *slog.Logger) {
	if next := gw.Messages[protocol.TypeAnswer]; next != nil {
		gw.Messages[protocol.TypeAnswer] = runnersgw.ReplyMessages(orchestratorStep, runs, next, logger)
	}
}

func orchestratorStep(step string) bool {
	_, ok := orchdomain.RunIDOf(step)
	return ok
}

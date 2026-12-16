package main

import (
	"log/slog"
	"maps"

	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// wireThoughts shows the thinking of running attempts (KIN-371): runners send it live (the grant "thinking"), it is held
// in memory until the attempt ends, and the task API serves it to whoever may see the attempt's log. A chat turn's answer
// while it is written comes the same way (KIN-420) and is served to whoever may read the task. Not called
// (--live-thinking=false): runners are not granted it and do not ask the CLIs for it; a chat answer then shows when it
// is complete.
func wireThoughts(wf *workflowapp.Service, gw *runnersgw.Handler, ch *runnersapp.Channel, logger *slog.Logger) {
	live := &runnersapp.LiveThoughts{Check: runnerExecutions{wf}.CheckAttempt}
	maps.Copy(gw.Messages, runnersgw.ThoughtsMessages(live, logger))
	ch.AttemptEnded = live.End
	wf.Thinking = workflowThinking{live}
	wf.Answers = workflowThinking{live}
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

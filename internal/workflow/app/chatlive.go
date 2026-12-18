package app

import (
	"context"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-420: a chat turn's answer is shown while its CLI writes it, its thinking folded apart (KIN-371). The runner sends
// both live, best effort, beside the durable events; the runners context holds them in memory for the turn's current
// fence only (a runner that does not hold the turn under that fence is not heard) and drops them when the turn ends.
// Nothing of it is stored: the answer the chat keeps is the one the turn completes with under its fence.

// LiveAnswers is the runners context's window of the task chat's answers while they are written: in memory only.
type LiveAnswers interface {
	// Answer returns what is held after the position; ok false when the turn's runner sends nothing.
	Answer(stepID string, fence, after int64) (t ChatAnswerText, ok bool)
}

// ChatAnswerText is the part of an answer written so far after a position: Text begins at From (later than asked when
// the older part is gone), Next is where to ask on. It is the model's untrusted text, masked like the attempt's log.
type ChatAnswerText struct {
	Text       string
	From, Next int64
}

// ChatLiveAnswer is ChatAnswerText with what is known of it: State is one of the thinking's (ThinkingOff | Ended | None
// | Waiting | Text; never Hidden).
type ChatLiveAnswer struct {
	State      string
	Text       string
	From, Next int64
}

// ChatLive is what a reader of the task sees of a turn while it runs.
type ChatLive struct {
	Turn     domain.ChatTurn
	Answer   ChatLiveAnswer
	Thinking AttemptThinking
	// Tools are the turn's tool calls so far (KIN-497); nil: none, or the turn does not run.
	Tools *domain.ToolCalls
	// ToolsNext is the cursor to ask the tool calls on with (KIN-540); ToolsCapped: more is waiting, ask at once.
	ToolsNext   int64
	ToolsCapped bool
}

// LiveCursors are where a reader left off: the answer's and the thinking's positions, and the tool calls' cursor.
type LiveCursors struct{ Answer, Thinking, Tools int64 }

// TaskChatLive returns the turn of the task with its answer after the position `after` and its thinking after
// thinkingAfter, for anyone who sees the task (domain.ErrNotFound otherwise, also for a turn of another task). Once the
// turn is not RUNNING both are ThinkingEnded and nothing live is shown: the stored chat (TaskChat) is the answer.
// Nothing is recorded and nothing is called outside the process.
func (s *Service) TaskChatLive(ctx context.Context, p auth.Principal, taskID, turnID string, after, thinkingAfter int64) (ChatLive, error) {
	return s.TaskChatLiveFrom(ctx, p, taskID, turnID, LiveCursors{Answer: after, Thinking: thinkingAfter})
}

// TaskChatLiveFrom is TaskChatLive with the tool calls' cursor too (KIN-540): only the calls the reader has not seen
// are returned, bounded (domain.MaxLiveToolBytes), so a phone that slept catches up without the whole turn again.
func (s *Service) TaskChatLiveFrom(ctx context.Context, p auth.Principal, taskID, turnID string, cur LiveCursors) (ChatLive, error) {
	after, thinkingAfter := cur.Answer, cur.Thinking
	if err := s.taskChatOn(); err != nil {
		return ChatLive{}, err
	}
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return ChatLive{}, err
	}
	v, err := s.visible(ctx, p)
	if err != nil {
		return ChatLive{}, err
	}
	if _, ok := v[t.ProjectID]; !ok {
		return ChatLive{}, domain.ErrNotFound
	}
	c, err := s.Chats.ChatTurn(ctx, turnID)
	if err != nil {
		return ChatLive{}, err
	}
	if c.TaskID != t.ID {
		return ChatLive{}, domain.ErrNotFound
	}
	out := ChatLive{Turn: c, Answer: ChatLiveAnswer{State: ThinkingOff}, Thinking: AttemptThinking{State: ThinkingOff}}
	switch {
	case c.State == domain.ChatQueued:
		if s.Answers != nil {
			out.Answer.State = ThinkingWaiting
		}
		if s.Thinking != nil {
			out.Thinking.State = ThinkingWaiting
		}
		return out, nil
	case c.State != domain.ChatRunning:
		if s.Answers != nil {
			out.Answer.State = ThinkingEnded
		}
		if s.Thinking != nil {
			out.Thinking.State = ThinkingEnded
		}
		return out, nil // the windows go with the turn's end event or its silence: reading changes nothing
	}
	if s.Answers != nil {
		out.Answer.State = ThinkingNone
		if a, ok := s.Answers.Answer(c.StepID(), c.Fence, after); ok {
			out.Answer = ChatLiveAnswer{State: ThinkingWaiting, Text: a.Text, From: a.From, Next: a.Next}
			if a.Next > 0 {
				out.Answer.State = ThinkingText
			}
		}
	}
	if s.Thinking != nil {
		out.Thinking.State = ThinkingNone
		if th, ok := s.Thinking.Thinking(c.StepID(), c.Fence, thinkingAfter); ok {
			out.Thinking = th
		}
	}
	all, err := s.toolCalls(ctx, c.StepID(), c.Fence, true)
	if err != nil {
		return ChatLive{}, err
	}
	out.ToolsNext = cur.Tools
	if all != nil {
		fresh, tc := all.Since(cur.Tools, domain.MaxLiveToolBytes)
		out.ToolsNext, out.ToolsCapped = tc.Next, tc.Capped
		if len(fresh.Calls) > 0 {
			out.Tools = &fresh
		}
	}
	return out, nil
}

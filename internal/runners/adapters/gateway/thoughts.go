package gateway

import (
	"context"
	"log/slog"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
)

// ThoughtsKeeper is app.LiveThoughts.
type ThoughtsKeeper interface {
	Add(ctx context.Context, runnerID string, m protocol.Thinking) error
}

// ThoughtsMessages handles runner.thinking (KIN-371). It is best effort: a message that is malformed or not about an
// attempt of this runner is dropped, the connection stays. Its content never reaches the log.
func ThoughtsMessages(keep ThoughtsKeeper, logger *slog.Logger) map[string]MessageFunc {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return map[string]MessageFunc{
		protocol.TypeThinking: func(ctx context.Context, s app.Session, env protocol.Envelope) error {
			var m protocol.Thinking
			if decode(env.Payload, &m) != nil || m.Validate() != nil {
				logger.Warn("dropping malformed runner thinking", "runner", s.RunnerID) // no err: it may quote the payload
				return nil
			}
			if keep.Add(ctx, s.RunnerID, m) != nil {
				logger.Debug("dropping thinking of an attempt the runner does not hold", "runner", s.RunnerID, "fence", m.Fence)
			}
			return nil
		},
	}
}

// AnswersKeeper is app.LiveThoughts for runner.answer.
type AnswersKeeper interface {
	AddAnswer(ctx context.Context, runnerID string, m protocol.Answer) error
}

// AnswerMessages handles runner.answer (KIN-420) like runner.thinking: best effort, a message that is malformed or not
// about a chat turn this runner holds under its fence is dropped, the connection stays, its content never reaches the
// log.
func AnswerMessages(keep AnswersKeeper, logger *slog.Logger) map[string]MessageFunc {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return map[string]MessageFunc{
		protocol.TypeAnswer: func(ctx context.Context, s app.Session, env protocol.Envelope) error {
			var m protocol.Answer
			if decode(env.Payload, &m) != nil || m.Validate() != nil {
				logger.Warn("dropping a malformed chat answer", "runner", s.RunnerID) // no err: it may quote the payload
				return nil
			}
			if keep.AddAnswer(ctx, s.RunnerID, m) != nil {
				logger.Debug("dropping the answer of a chat turn the runner does not hold", "runner", s.RunnerID, "fence", m.Fence)
			}
			return nil
		},
	}
}

// RepliesKeeper takes the answers of the orchestrator's runs. connection names the runner's connection: what was sent
// over an earlier one may have been lost.
type RepliesKeeper interface {
	AddAnswer(connection, runnerID, step string, fence int64, text string) error
}

// ReplyMessages handles runner.answer of the steps mine names (KIN-700) with keep, under the same terms as
// AnswerMessages, and leaves every other message to next.
func ReplyMessages(mine func(step string) bool, keep RepliesKeeper, next MessageFunc, logger *slog.Logger) MessageFunc {
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return func(ctx context.Context, s app.Session, env protocol.Envelope) error {
		var m protocol.Answer
		if decode(env.Payload, &m) != nil || m.Validate() != nil || !mine(m.Step) {
			return next(ctx, s, env)
		}
		if keep.AddAnswer(s.ID, s.RunnerID, m.Step, m.Fence, m.Text) != nil {
			logger.Debug("dropping the answer of an orchestrator run the runner does not hold", "runner", s.RunnerID, "fence", m.Fence)
		}
		return nil
	}
}

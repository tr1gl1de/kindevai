package app

import (
	"context"

	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// MaxAttemptLogPage bounds one page of an attempt's events (output events carry ≤8 KiB, so a page is ≤256 KiB).
const MaxAttemptLogPage = 32

// AttemptLogRepo reads recorded attempt events.
type AttemptLogRepo interface {
	// AttemptEvents returns the applied events of the attempt (step, fence) with attempt_seq > after, in order.
	AttemptEvents(ctx context.Context, step string, fence, after int64, limit int) ([]domain.AttemptEvent, error)
	// LatestAttemptEvent returns the attempt's applied event of the kind with the highest attempt_seq (ok false: none).
	LatestAttemptEvent(ctx context.Context, step string, fence int64, kind string) (e domain.AttemptEvent, ok bool, err error)
	// LastAttemptEvents returns the attempt's newest limit applied events, in order (KIN-419).
	LastAttemptEvents(ctx context.Context, step string, fence int64, limit int) ([]domain.AttemptEvent, error)
	// LastToolEvents returns the attempt's newest limit applied execution.agent events of kind tool_use or
	// tool_result, in order (KIN-497).
	LastToolEvents(ctx context.Context, step string, fence int64, limit int) ([]domain.AttemptEvent, error)
}

// MaxAttemptTail bounds the events one Tail returns.
const MaxAttemptTail = 1000

// AttemptLog reads an attempt's recorded runner events for the task UI (KIN-25): events, output and failures in
// the order the runner sent them, in bounded pages after a cursor. Only applied events are returned; access is
// checked by the caller (the workflow's task API).
type AttemptLog struct{ Repo AttemptLogRepo }

// Events returns at most min(limit, MaxAttemptLogPage) events of the attempt after the cursor. Output and failure
// reasons are redacted again (KIN-77): ingest already masked them, this covers events stored before that.
func (l AttemptLog) Events(ctx context.Context, step string, fence, after int64, limit int) ([]domain.AttemptEvent, error) {
	limit = min(max(limit, 1), MaxAttemptLogPage)
	evs, err := l.Repo.AttemptEvents(ctx, step, fence, max(after, 0), limit)
	for i := range evs {
		if evs[i].Body != nil {
			evs[i].Body = redactBody(evs[i].Kind, evs[i].Body)
		}
	}
	return evs, err
}

// Tail returns the attempt's newest min(limit, MaxAttemptTail) events in order, redacted like Events (KIN-419: the
// task chat's context package reads the end of the log, where the failure is).
func (l AttemptLog) Tail(ctx context.Context, step string, fence int64, limit int) ([]domain.AttemptEvent, error) {
	evs, err := l.Repo.LastAttemptEvents(ctx, step, fence, min(max(limit, 1), MaxAttemptTail))
	for i := range evs {
		if evs[i].Body != nil {
			evs[i].Body = redactBody(evs[i].Kind, evs[i].Body)
		}
	}
	return evs, err
}

// MaxAttemptTools bounds the tool events one Tools returns.
const MaxAttemptTools = 200

// Tools returns the attempt's newest min(limit, MaxAttemptTools) tool calls and results (KIN-497: the chats show what
// the agent did), in order and redacted like Events. They are the durable execution.agent events the attempt log keeps
// anyway: no second copy, gone with the log's retention.
func (l AttemptLog) Tools(ctx context.Context, step string, fence int64, limit int) ([]domain.AttemptEvent, error) {
	evs, err := l.Repo.LastToolEvents(ctx, step, fence, min(max(limit, 1), MaxAttemptTools))
	for i := range evs {
		if evs[i].Body != nil {
			evs[i].Body = redactBody(evs[i].Kind, evs[i].Body)
		}
	}
	return evs, err
}

// Latest returns the attempt's newest applied event of the kind (the workspace reports of KIN-29 shown in the task
// UI, KIN-70: the same records the scope check of KIN-51 reads, no second copy); ok is false when there is none.
func (l AttemptLog) Latest(ctx context.Context, step string, fence int64, kind string) (domain.AttemptEvent, bool, error) {
	return l.Repo.LatestAttemptEvent(ctx, step, fence, kind)
}

package messaging

import (
	"context"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// Coalesce marks a topic whose every message redoes the same whole job (a periodic sync, KIN-630); register it
// before Run. Such a topic keeps one dead message per cause (adapter and error text): the oldest, its Attempts the
// count over all of them and its UpdatedAt the last time. A later success of the topic closes them all.
func (o *Outbox) Coalesce(topic string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.coalesced[topic] = true
}

// The statements below take the adapter, topic and time as ?1, ?2 and ?3, the cause as ?4.
const (
	sameCause   = `status = 'dead' AND adapter = ?1 AND topic = ?2 AND last_error = ?4`
	oldestCause = `(SELECT min(id) FROM outbox_events WHERE ` + sameCause + `)`
	countCause  = `UPDATE outbox_events SET updated_at = ?3,
		attempts = (SELECT sum(attempts) FROM outbox_events WHERE ` + sameCause + `) WHERE id = ` + oldestCause
	foldCause = `UPDATE outbox_events SET status = 'done', updated_at = ?3 WHERE ` + sameCause + ` AND id > ` + oldestCause
	closeDead = `UPDATE outbox_events SET status = 'done', last_error = NULL, updated_at = ?3
		WHERE status = 'dead' AND adapter = ?1 AND topic = ?2`
)

// mergeDead folds the dead messages of r's cause into the oldest one. It runs in the transaction that marked r dead.
func (o *Outbox) mergeDead(ctx context.Context, r record, cause error) error {
	args := []any{r.endpoint, r.topic, ms(o.q.cfg.Now()), errorText(cause)}
	conn := db.Conn(ctx, o.q.d)
	if _, err := conn.ExecContext(ctx, countCause, args...); err != nil {
		return err
	}
	_, err := conn.ExecContext(ctx, foldCause, args...)
	return err
}

// resolveDead closes the topic's dead messages: the job they stand for has just worked.
func (o *Outbox) resolveDead(ctx context.Context, r record) error {
	_, err := db.Conn(ctx, o.q.d).ExecContext(ctx, closeDead, r.endpoint, r.topic, ms(o.q.cfg.Now()))
	return err
}

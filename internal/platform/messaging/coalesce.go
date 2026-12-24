package messaging

import (
	"context"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// Coalesce marks a topic whose every message redoes the same whole job (a periodic sync, KIN-630); register it
// before Run. cause says what of a stored error text stays the same while the problem does (no waiting times). The
// topic keeps one dead message per adapter and cause: the oldest, with the newest text, UpdatedAt the last time and
// Attempts the number of failed messages, not of delivery attempts. A later success of the topic closes them all.
func (o *Outbox) Coalesce(topic string, cause func(text string) string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.coalesced[topic] = cause
}

const (
	deadOfTopic = `SELECT id, attempts, coalesce(last_error, '') FROM outbox_events
		WHERE status = 'dead' AND adapter = ? AND topic = ? ORDER BY id`
	keepDead  = `UPDATE outbox_events SET attempts = ?, last_error = ?, updated_at = ? WHERE id = ?`
	foldDead  = `UPDATE outbox_events SET status = 'done', updated_at = ? WHERE id = ?`
	closeDead = `UPDATE outbox_events SET status = 'done', last_error = NULL, updated_at = ?
		WHERE status = 'dead' AND adapter = ? AND topic = ?`
)

// mergeDead folds the dead messages of r's cause into the oldest one. It runs in the transaction that marked r dead.
// r counts as one failure; an older record's Attempts are the failures it already stands for.
func (o *Outbox) mergeDead(ctx context.Context, r record, failure error, cause func(string) string) error {
	conn := db.Conn(ctx, o.q.d)
	text := errorText(failure)
	ids, count, err := sameCause(ctx, conn, r, cause(text), cause)
	if err != nil || len(ids) == 0 {
		return err
	}
	now := ms(o.q.cfg.Now())
	if _, err := conn.ExecContext(ctx, keepDead, count, text, now, ids[0]); err != nil {
		return err
	}
	for _, id := range ids[1:] {
		if _, err := conn.ExecContext(ctx, foldDead, now, id); err != nil {
			return err
		}
	}
	return nil
}

// sameCause lists the dead messages of r's adapter and topic with the cause want, oldest first, and the failures
// they stand for. The rows are closed on return: the database has one connection.
func sameCause(ctx context.Context, conn db.Executor, r record, want string, cause func(string) string) (ids []int64, count int, err error) {
	rows, err := conn.QueryContext(ctx, deadOfTopic, r.endpoint, r.topic)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var attempts int
		var text string
		if err := rows.Scan(&id, &attempts, &text); err != nil {
			return nil, 0, err
		}
		if cause(text) != want {
			continue
		}
		if id == r.id {
			attempts = 1
		}
		ids, count = append(ids, id), count+attempts
	}
	return ids, count, rows.Err()
}

// resolveDead closes the topic's dead messages: the job they stand for has just worked.
func (o *Outbox) resolveDead(ctx context.Context, r record) error {
	_, err := db.Conn(ctx, o.q.d).ExecContext(ctx, closeDead, ms(o.q.cfg.Now()), r.endpoint, r.topic)
	return err
}

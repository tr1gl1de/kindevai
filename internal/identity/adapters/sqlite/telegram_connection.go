package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

// Connection loads how the bot reaches the Bot API and when that was saved; domain.ErrNotFound until it is. The
// proxy credentials are not in the database (they are in the vault).
func (r *TelegramRepository) Connection(ctx context.Context) (domain.TelegramConnection, time.Time, error) {
	var mode, scheme, host, updated string
	var c domain.TelegramConnection
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT update_mode, proxy_scheme, proxy_host, proxy_port, generation,
		updated_at FROM telegram_connection WHERE id = 1`).Scan(&mode, &scheme, &host, &c.Proxy.Port, &c.Generation, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.TelegramConnection{}, time.Time{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.TelegramConnection{}, time.Time{}, fmt.Errorf("reading Telegram connection settings: %w", err)
	}
	if c.Mode, err = domain.NewUpdateMode(mode); err != nil {
		return domain.TelegramConnection{}, time.Time{}, fmt.Errorf("reading Telegram connection settings: %w", err)
	}
	c.Proxy.Scheme, c.Proxy.Host = domain.ProxyScheme(scheme), host
	at, err := parseTS(updated)
	if err != nil {
		return domain.TelegramConnection{}, time.Time{}, fmt.Errorf("reading Telegram connection settings: %w", err)
	}
	return c, at, nil
}

// SaveConnection upserts the connection settings.
func (r *TelegramRepository) SaveConnection(ctx context.Context, c domain.TelegramConnection, now time.Time) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO telegram_connection(id, update_mode, proxy_scheme,
		proxy_host, proxy_port, generation, updated_at) VALUES (1, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET update_mode = excluded.update_mode, proxy_scheme = excluded.proxy_scheme,
		proxy_host = excluded.proxy_host, proxy_port = excluded.proxy_port, generation = excluded.generation,
		updated_at = excluded.updated_at`, string(c.Mode), string(c.Proxy.Scheme), c.Proxy.Host, c.Proxy.Port,
		c.Generation, ts(now)); err != nil {
		return fmt.Errorf("saving Telegram connection settings: %w", err)
	}
	return nil
}

// ConnectionCheck loads the latest connection check; domain.ErrNotFound if none was requested.
func (r *TelegramRepository) ConnectionCheck(ctx context.Context) (domain.ConnectionCheck, error) {
	var c domain.ConnectionCheck
	var state, reason, requested string
	var finished sql.NullString
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT check_id, state, reason, bot_username, generation, requested_at,
		finished_at FROM telegram_connection_checks WHERE id = 1`).
		Scan(&c.ID, &state, &reason, &c.BotUsername, &c.Generation, &requested, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ConnectionCheck{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.ConnectionCheck{}, fmt.Errorf("reading connection check: %w", err)
	}
	c.State, c.Reason = domain.CheckState(state), domain.CheckReason(reason)
	if c.RequestedAt, err = parseTS(requested); err != nil {
		return domain.ConnectionCheck{}, fmt.Errorf("reading connection check: %w", err)
	}
	if finished.Valid {
		at, err := parseTS(finished.String)
		if err != nil {
			return domain.ConnectionCheck{}, fmt.Errorf("reading connection check: %w", err)
		}
		c.FinishedAt = &at
	}
	return c, nil
}

// SaveConnectionCheck stores c as the latest connection check: only one is kept.
func (r *TelegramRepository) SaveConnectionCheck(ctx context.Context, c domain.ConnectionCheck) error {
	if _, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO telegram_connection_checks(id, check_id, state, reason,
		bot_username, generation, requested_at, finished_at) VALUES (1, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET check_id = excluded.check_id, state = excluded.state, reason = excluded.reason,
		bot_username = excluded.bot_username, generation = excluded.generation, requested_at = excluded.requested_at,
		finished_at = excluded.finished_at`, c.ID, string(c.State), string(c.Reason), c.BotUsername, c.Generation,
		ts(c.RequestedAt), nullTS(c.FinishedAt)); err != nil {
		return fmt.Errorf("saving connection check: %w", err)
	}
	return nil
}

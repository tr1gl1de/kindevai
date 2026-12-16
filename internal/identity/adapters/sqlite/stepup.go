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

// StepUpRepository stores step-up grants and Telegram challenges (KIN-137). Rows cascade with their session.
type StepUpRepository struct{ db *sql.DB }

// NewStepUpRepository returns a repository on d.
func NewStepUpRepository(d *sql.DB) *StepUpRepository { return &StepUpRepository{db: d} }

// CreateGrant stores a grant.
func (r *StepUpRepository) CreateGrant(ctx context.Context, g domain.StepUpGrant) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO step_up_grants(id, session_hash, user_id, scope, method,
		created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, g.ID, g.SessionHash, g.UserID, string(g.Scope),
		string(g.Method), ts(g.CreatedAt), ts(g.ExpiresAt))
	if err != nil {
		return fmt.Errorf("saving step-up grant: %w", err)
	}
	return nil
}

// ConsumeGrant marks one usable grant of the session and scope used at now, in a single statement so two
// concurrent requests cannot both use it; false when there is none.
func (r *StepUpRepository) ConsumeGrant(ctx context.Context, sessionHash []byte, scope domain.StepUpScope, now time.Time) (bool, error) {
	res, err := db.Conn(ctx, r.db).ExecContext(ctx, `UPDATE step_up_grants SET used_at = ?
		WHERE id = (SELECT id FROM step_up_grants WHERE session_hash = ? AND scope = ? AND used_at IS NULL
			AND expires_at > ? ORDER BY expires_at LIMIT 1)`, ts(now), sessionHash, string(scope), ts(now))
	if err != nil {
		return false, fmt.Errorf("consuming step-up grant: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("consuming step-up grant: %w", err)
	}
	return n == 1, nil
}

// SessionGrants returns the grants of the session sessionHash that have not expired at now, used or not; the
// domain decides which of them cover an action (KIN-440 sensitive reuse window).
func (r *StepUpRepository) SessionGrants(ctx context.Context, sessionHash []byte, now time.Time) ([]domain.StepUpGrant, error) {
	rows, err := db.Conn(ctx, r.db).QueryContext(ctx, `SELECT id, session_hash, user_id, scope, method, created_at,
		expires_at, used_at FROM step_up_grants WHERE session_hash = ? AND expires_at > ? ORDER BY expires_at, id`,
		sessionHash, ts(now))
	if err != nil {
		return nil, fmt.Errorf("listing step-up grants: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []domain.StepUpGrant
	for rows.Next() {
		var g domain.StepUpGrant
		var scope, method, created, expires string
		var used sql.NullString
		if err := rows.Scan(&g.ID, &g.SessionHash, &g.UserID, &scope, &method, &created, &expires, &used); err != nil {
			return nil, fmt.Errorf("reading step-up grant: %w", err)
		}
		g.Scope, g.Method = domain.StepUpScope(scope), domain.StepUpMethod(method)
		if g.CreatedAt, err = parseTS(created); err != nil {
			return nil, fmt.Errorf("reading step-up grant: %w", err)
		}
		if g.ExpiresAt, err = parseTS(expires); err != nil {
			return nil, fmt.Errorf("reading step-up grant: %w", err)
		}
		if used.Valid {
			t, err := parseTS(used.String)
			if err != nil {
				return nil, fmt.Errorf("reading step-up grant: %w", err)
			}
			g.UsedAt = &t
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing step-up grants: %w", err)
	}
	return out, nil
}

// CreateChallenge stores a pending Telegram challenge.
func (r *StepUpRepository) CreateChallenge(ctx context.Context, c domain.StepUpChallenge) error {
	_, err := db.Conn(ctx, r.db).ExecContext(ctx, `INSERT INTO step_up_challenges(id, session_hash, user_id, scope,
		telegram_id, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`, c.ID, c.SessionHash, c.UserID,
		string(c.Scope), c.TelegramID, ts(c.CreatedAt), ts(c.ExpiresAt))
	if err != nil {
		return fmt.Errorf("saving step-up challenge: %w", err)
	}
	return nil
}

// Challenge loads a challenge; domain.ErrNotFound if it does not exist (or its session ended).
func (r *StepUpRepository) Challenge(ctx context.Context, id string) (domain.StepUpChallenge, error) {
	var c domain.StepUpChallenge
	var scope, decision, created, expires string
	var decided sql.NullString
	err := db.Conn(ctx, r.db).QueryRowContext(ctx, `SELECT id, session_hash, user_id, scope, telegram_id, created_at,
		expires_at, decision, decided_at FROM step_up_challenges WHERE id = ?`, id).
		Scan(&c.ID, &c.SessionHash, &c.UserID, &scope, &c.TelegramID, &created, &expires, &decision, &decided)
	if errors.Is(err, sql.ErrNoRows) {
		return c, domain.ErrNotFound
	}
	if err != nil {
		return c, fmt.Errorf("reading step-up challenge: %w", err)
	}
	c.Scope, c.Decision = domain.StepUpScope(scope), domain.ChallengeState(decision)
	if c.CreatedAt, err = parseTS(created); err != nil {
		return c, fmt.Errorf("reading step-up challenge: %w", err)
	}
	if c.ExpiresAt, err = parseTS(expires); err != nil {
		return c, fmt.Errorf("reading step-up challenge: %w", err)
	}
	if decided.Valid {
		t, err := parseTS(decided.String)
		if err != nil {
			return c, fmt.Errorf("reading step-up challenge: %w", err)
		}
		c.DecidedAt = &t
	}
	return c, nil
}

// SaveDecision records a decided challenge; domain.ErrStepUpChallengeClosed if it was decided already.
func (r *StepUpRepository) SaveDecision(ctx context.Context, c domain.StepUpChallenge) error {
	if c.DecidedAt == nil || c.Decision == domain.ChallengePending {
		return errors.New("saving step-up decision: challenge is not decided")
	}
	res, err := db.Conn(ctx, r.db).ExecContext(ctx,
		"UPDATE step_up_challenges SET decision = ?, decided_at = ? WHERE id = ? AND decision = 'pending'",
		string(c.Decision), ts(*c.DecidedAt), c.ID)
	if err != nil {
		return fmt.Errorf("saving step-up decision: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("saving step-up decision: %w", err)
	} else if n != 1 {
		return domain.ErrStepUpChallengeClosed
	}
	return nil
}

// HasPendingChallenges reports whether any challenge still waits for a Telegram answer at now.
func (r *StepUpRepository) HasPendingChallenges(ctx context.Context, now time.Time) (bool, error) {
	var n int
	err := db.Conn(ctx, r.db).QueryRowContext(ctx,
		"SELECT EXISTS(SELECT 1 FROM step_up_challenges WHERE decision = 'pending' AND expires_at > ?)", ts(now)).Scan(&n)
	if err != nil {
		return false, fmt.Errorf("checking step-up challenges: %w", err)
	}
	return n == 1, nil
}

// DeleteBefore removes grants and challenges that expired before cutoff (housekeeping).
func (r *StepUpRepository) DeleteBefore(ctx context.Context, cutoff time.Time) error {
	c := db.Conn(ctx, r.db)
	if _, err := c.ExecContext(ctx, "DELETE FROM step_up_grants WHERE expires_at < ?", ts(cutoff)); err != nil {
		return fmt.Errorf("purging step-up grants: %w", err)
	}
	if _, err := c.ExecContext(ctx, "DELETE FROM step_up_challenges WHERE expires_at < ?", ts(cutoff)); err != nil {
		return fmt.Errorf("purging step-up challenges: %w", err)
	}
	return nil
}

// RevokeByUser removes every step-up grant and challenge of userID, used or pending, on any session (Owner
// recovery, KIN-196).
func (r *StepUpRepository) RevokeByUser(ctx context.Context, userID string) error {
	c := db.Conn(ctx, r.db)
	if _, err := c.ExecContext(ctx, "DELETE FROM step_up_grants WHERE user_id = ?", userID); err != nil {
		return fmt.Errorf("revoking step-up grants: %w", err)
	}
	if _, err := c.ExecContext(ctx, "DELETE FROM step_up_challenges WHERE user_id = ?", userID); err != nil {
		return fmt.Errorf("revoking step-up challenges: %w", err)
	}
	return nil
}

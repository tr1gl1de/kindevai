package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
)

const settingGuideDismissed = "setup.guide_dismissed_at"

// SetupGuideStore keeps the setup guide dismissal in the settings table (no migration needed).
type SetupGuideStore struct{ db *sql.DB }

// NewSetupGuideStore returns a store on d.
func NewSetupGuideStore(d *sql.DB) *SetupGuideStore { return &SetupGuideStore{db: d} }

// GuideDismissedAt returns when the guide was dismissed, or nil.
func (s *SetupGuideStore) GuideDismissedAt(ctx context.Context) (*time.Time, error) {
	var v []byte
	err := db.Conn(ctx, s.db).QueryRowContext(ctx, "SELECT value FROM settings WHERE key = ?", settingGuideDismissed).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", settingGuideDismissed, err)
	}
	at, err := time.Parse(time.RFC3339Nano, string(v))
	if err != nil {
		return nil, fmt.Errorf("decoding %s: %w", settingGuideDismissed, err)
	}
	return &at, nil
}

// SaveGuideDismissed stores the dismissal time.
func (s *SetupGuideStore) SaveGuideDismissed(ctx context.Context, at time.Time) error {
	ts := at.UTC().Format(time.RFC3339Nano)
	if _, err := db.Conn(ctx, s.db).ExecContext(ctx,
		"INSERT INTO settings(key, value, encrypted, updated_at) VALUES (?, ?, 0, ?) "+
			"ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at",
		settingGuideDismissed, []byte(ts), ts); err != nil {
		return fmt.Errorf("saving %s: %w", settingGuideDismissed, err)
	}
	return nil
}

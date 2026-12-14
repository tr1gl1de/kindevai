package bootstrap

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
)

// sealedKeyBytes is the size of a key made by SealedKey.
const sealedKeyBytes = 32

// SealedKey returns the installation's random key called name (32 bytes), creating it on first use (KIN-132: the
// runner-token signing key must survive a restart, or an attempt started before it could no longer upload). It is
// stored in the meta table sealed with the master key, so the database, its backups and `ai-platform export` never
// hold it in plain; it is never logged.
func (i *Installation) SealedKey(ctx context.Context, name string) ([]byte, error) {
	k, err := i.openSealed(ctx, name)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return k, err
	}
	k = make([]byte, sealedKeyBytes)
	if _, err := rand.Read(k); err != nil {
		return nil, fmt.Errorf("generating %s: %w", name, err)
	}
	ct, err := i.Box.Seal(k, name)
	if err != nil {
		return nil, err
	}
	// INSERT OR IGNORE: a concurrent first use keeps the stored key, which is read back.
	if _, err := i.DB.ExecContext(ctx, "INSERT OR IGNORE INTO meta(key, value) VALUES (?, ?)", name,
		base64.StdEncoding.EncodeToString(ct)); err != nil {
		return nil, fmt.Errorf("storing %s: %w", name, err)
	}
	return i.openSealed(ctx, name)
}

func (i *Installation) openSealed(ctx context.Context, name string) ([]byte, error) {
	var v string
	if err := i.DB.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", name).Scan(&v); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	ct, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return nil, fmt.Errorf("%s is corrupted: %w", name, err)
	}
	k, err := i.Box.Open(ct, name)
	if err != nil || len(k) != sealedKeyBytes {
		return nil, fmt.Errorf("%s cannot be opened with the master key", name)
	}
	return k, nil
}

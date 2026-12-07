// Package keystore keeps the Control Plane's terminal grant signing key (KIN-139): an Ed25519 key generated once,
// stored in the meta table sealed with the installation's master key (so it moves with export/import like every
// other secret and is never written in plain text). Its public half is sent to runners in runner.authorized.
package keystore

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
)

// MetaKey is the meta row holding the sealed seed; it is also the seal's associated data.
const MetaKey = "terminal_signing_key"

// Sealer is the installation's secret box (platform/secrets.Box).
type Sealer interface {
	Seal(plaintext []byte, aad string) ([]byte, error)
	Open(ciphertext []byte, aad string) ([]byte, error)
}

// ErrCorrupt: the stored key cannot be opened; it is never regenerated silently (runners would refuse every grant
// until they reconnect, and a wrong master key must not be papered over).
var ErrCorrupt = errors.New("terminal signing key cannot be read")

// LoadOrCreate returns the signing key, generating and storing it on first use.
func LoadOrCreate(ctx context.Context, d *sql.DB, box Sealer, rnd io.Reader) (ed25519.PrivateKey, error) {
	var stored string
	switch err := d.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = ?", MetaKey).Scan(&stored); {
	case err == nil:
		ct, err := base64.StdEncoding.DecodeString(stored)
		if err != nil {
			return nil, ErrCorrupt
		}
		seed, err := box.Open(ct, MetaKey)
		if err != nil || len(seed) != ed25519.SeedSize {
			return nil, ErrCorrupt
		}
		return ed25519.NewKeyFromSeed(seed), nil
	case !errors.Is(err, sql.ErrNoRows):
		return nil, fmt.Errorf("reading the terminal signing key: %w", err)
	}
	_, priv, err := ed25519.GenerateKey(rnd)
	if err != nil {
		return nil, fmt.Errorf("generating the terminal signing key: %w", err)
	}
	ct, err := box.Seal(priv.Seed(), MetaKey)
	if err != nil {
		return nil, fmt.Errorf("sealing the terminal signing key: %w", err)
	}
	// INSERT OR IGNORE + re-read: two starts racing on one database end up with the same key.
	if _, err := d.ExecContext(ctx, "INSERT OR IGNORE INTO meta(key, value) VALUES (?, ?)", MetaKey,
		base64.StdEncoding.EncodeToString(ct)); err != nil {
		return nil, fmt.Errorf("storing the terminal signing key: %w", err)
	}
	return LoadOrCreate(ctx, d, box, rnd)
}

// PublicKey is the key's public half as runner.authorized carries it (standard base64).
func PublicKey(k ed25519.PrivateKey) string {
	return base64.StdEncoding.EncodeToString(k.Public().(ed25519.PublicKey))
}

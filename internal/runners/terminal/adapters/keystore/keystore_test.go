package keystore

import (
	"bytes"
	"crypto/rand"
	"errors"
	"path/filepath"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// xorBox is a toy sealer: enough to prove the seed is not stored in plain text and the aad is used.
type xorBox struct{}

func (xorBox) Seal(p []byte, aad string) ([]byte, error) {
	return append([]byte(aad), xor(p)...), nil
}
func (xorBox) Open(c []byte, aad string) ([]byte, error) {
	if !bytes.HasPrefix(c, []byte(aad)) {
		return nil, errors.New("aad")
	}
	return xor(c[len(aad):]), nil
}
func xor(b []byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[i] = b[i] ^ 0x5a
	}
	return out
}

// AC: the Control Plane generates its terminal key once and keeps it across restarts; grants it signs verify with
// the public key runners receive.
func TestLoadOrCreateIsStable(t *testing.T) {
	t.Parallel()
	d, err := db.Open(t.Context(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	if _, err := db.Migrate(t.Context(), d, db.Migrations()); err != nil {
		t.Fatal(err)
	}
	k1, err := LoadOrCreate(t.Context(), d, xorBox{}, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := LoadOrCreate(t.Context(), d, xorBox{}, rand.Reader)
	if err != nil || !k1.Equal(k2) {
		t.Fatalf("key changed: %v", err)
	}
	var stored string
	if err := d.QueryRowContext(t.Context(), "SELECT value FROM meta WHERE key = ?", MetaKey).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains([]byte(stored), k1.Seed()) {
		t.Fatal("seed stored in plain text")
	}
	pub, err := protocol.ParseTerminalKey(PublicKey(k1))
	if err != nil {
		t.Fatal(err)
	}
	g, _ := protocol.SignTerminalGrant(k1, protocol.TerminalGrantFields{RunnerID: "r", Connection: "c", Session: "s",
		User: "u", ExpiresAt: 1})
	if err := protocol.VerifyTerminalGrant(pub, "r", "c", "s", g); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ExecContext(t.Context(), "UPDATE meta SET value = 'garbage' WHERE key = ?", MetaKey); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadOrCreate(t.Context(), d, xorBox{}, rand.Reader); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("corrupt key: %v", err)
	}
}

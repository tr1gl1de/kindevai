package bootstrap

import (
	"bytes"
	"strings"
	"testing"
)

// KIN-132: the runner-token signing key survives a restart and is stored only sealed with the master key.
func TestSealedKeySurvivesRestartAndIsNotStoredInPlain(t *testing.T) {
	dir := t.TempDir()
	inst := mustRun(t, dir)
	k1, err := inst.SealedKey(t.Context(), "runner_token_key")
	if err != nil || len(k1) != 32 {
		t.Fatalf("SealedKey = %d bytes, %v", len(k1), err)
	}
	if again, err := inst.SealedKey(t.Context(), "runner_token_key"); err != nil || !bytes.Equal(again, k1) {
		t.Fatalf("second call returned another key (%v)", err)
	}
	other, err := inst.SealedKey(t.Context(), "other_key")
	if err != nil || bytes.Equal(other, k1) {
		t.Fatalf("another name must get its own key (%v)", err)
	}
	var stored string
	if err := inst.DB.QueryRowContext(t.Context(), "SELECT value FROM meta WHERE key = ?", "runner_token_key").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, string(k1)) || bytes.Contains([]byte(stored), k1) {
		t.Fatal("the key is stored in plain")
	}
	if err := inst.Close(); err != nil {
		t.Fatal(err)
	}
	inst2 := mustRun(t, dir)
	k2, err := inst2.SealedKey(t.Context(), "runner_token_key")
	if err != nil || !bytes.Equal(k2, k1) {
		t.Fatalf("after a restart the key changed (%v)", err)
	}
}

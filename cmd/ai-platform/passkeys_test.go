package main

import (
	"io"
	"strings"
	"testing"
)

// AC (KIN-147): public origins that cannot share one passkey RP ID stop the server at startup with a clear error.
func TestServeRefusesPublicURLOriginsOutsideThePasskeyRPID(t *testing.T) {
	t.Parallel()
	err := serve(t.Context(), []string{"--data-dir", t.TempDir(), "--addr", "127.0.0.1:0",
		"--public-url", "https://kindev.example.com,https://kindev.example.org"}, io.Discard, nil)
	if err == nil || !strings.Contains(err.Error(), "passkey") || !strings.Contains(err.Error(), "kindev.example.org") {
		t.Fatalf("serve = %v, want a passkey RP ID startup error", err)
	}
}

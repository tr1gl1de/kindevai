package domain

import (
	"strings"
	"testing"
	"time"
)

// AC (KIN-133): TTL defaults to 24 h and is at most 7 days.
func TestShareTTL(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in   int64
		want time.Duration
		ok   bool
	}{
		{0, 24 * time.Hour, true},
		{3600, time.Hour, true},
		{7 * 24 * 3600, 7 * 24 * time.Hour, true},
		{7*24*3600 + 1, 0, false},
		{299, 0, false},
		{-1, 0, false},
	} {
		got, err := ShareTTL(c.in)
		if (err == nil) != c.ok || got != c.want {
			t.Errorf("ShareTTL(%d) = %v, %v", c.in, got, err)
		}
	}
}

func TestShareActive(t *testing.T) {
	t.Parallel()
	now := time.Now()
	s := ArtifactShare{OneTime: true, ExpiresAt: now.Add(time.Hour)}
	if !s.Active(now) {
		t.Fatal("fresh one-time link inactive")
	}
	if s.Active(now.Add(time.Hour)) {
		t.Fatal("expired link active")
	}
	s.Uses = 1
	if s.Active(now) {
		t.Fatal("consumed one-time link active")
	}
	s.OneTime = false
	if !s.Active(now) {
		t.Fatal("used multi-use link inactive")
	}
}

func TestHashShareToken(t *testing.T) {
	t.Parallel()
	tok := EncodeShareToken(make([]byte, ShareTokenBytes))
	if len(tok) != ShareTokenLen {
		t.Fatalf("token length %d", len(tok))
	}
	h, ok := HashShareToken(tok)
	if !ok || len(h) != 32 {
		t.Fatalf("hash %x %v", h, ok)
	}
	for _, bad := range []string{"", "abc", strings.Repeat("A", ShareTokenLen-1) + "=", strings.Repeat("A", ShareTokenLen+1),
		strings.Repeat("!", ShareTokenLen)} {
		if _, ok := HashShareToken(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

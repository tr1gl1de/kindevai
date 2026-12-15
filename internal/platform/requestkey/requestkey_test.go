package requestkey

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestValid(t *testing.T) {
	t.Parallel()
	for _, k := range []string{"", "0b6c7d1e-2f3a-4b5c-8d9e-0a1b2c3d4e5f", "abcdefgh", strings.Repeat("a", MaxLen)} {
		if err := Valid(k); err != nil {
			t.Errorf("%q: %v", k, err)
		}
	}
	for _, k := range []string{"short", strings.Repeat("a", MaxLen+1), "has space in it", "über-key-1234", "a/b/c/d/e/f"} {
		if err := Valid(k); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %v", k, err)
		}
	}
}

func TestLive(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	if !Live(now.Add(-Window+time.Second), now) || Live(now.Add(-Window), now) {
		t.Fatal("the window is 24 hours")
	}
}

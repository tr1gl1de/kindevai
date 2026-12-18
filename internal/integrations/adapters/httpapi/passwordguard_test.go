package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
)

const guardPassword = "Correct-Horse-Battery-Staple-9"

type guardMatcher struct{}

func (guardMatcher) Matches(_ context.Context, _, candidate string) (bool, error) {
	return candidate == guardPassword, nil
}

func (e *env) guarded(burst int) {
	e.svc.Passwords = guardMatcher{}
	mk := func() *ratelimit.Limiter {
		return ratelimit.New(ratelimit.Config{Burst: burst, Every: time.Hour, MaxKeys: 100}, time.Now)
	}
	e.handler.IPLimiter, e.handler.LoginLimiter = mk(), mk()
}

func TestSaveTokenOverHTTPRejectsOwnPasswordAndWritesNothing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.guarded(5)
	w := e.do(t, "owner", "PUT", "/api/integrations/youtrack", YouTrackRequest{BaseURL: "https://a.youtrack.cloud", Token: guardPassword})
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "token_is_password") ||
		strings.Contains(w.Body.String(), guardPassword) {
		t.Fatalf("= %d %s", w.Code, w.Body)
	}
	if n := e.count(t, "SELECT count(*) FROM integration_secrets"); n != 0 {
		t.Fatal("a secret was stored")
	}
	if n := e.count(t, "SELECT count(*) FROM outbox_events"); n != 0 {
		t.Fatal("a message for YouTrack was queued")
	}
	if strings.Contains(e.logs.String(), guardPassword) {
		t.Fatal("the password reached the logs")
	}
}

func TestSaveTokenRateLimitedLikeLogin(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.guarded(2)
	put := func(tok string) int {
		return e.do(t, "owner", "PUT", "/api/integrations/youtrack", YouTrackRequest{BaseURL: "https://a.youtrack.cloud", Token: tok}).Code
	}
	for i := 0; i < 2; i++ {
		if c := put("Wrong-Guess-0123456789"); c != http.StatusOK {
			t.Fatalf("attempt %d = %d", i, c)
		}
	}
	if c := put("Wrong-Guess-0123456789"); c != http.StatusTooManyRequests {
		t.Fatalf("third attempt = %d, want 429", c)
	}
	if c := put(guardPassword); c != http.StatusTooManyRequests {
		t.Fatalf("a matching value must not bypass the limit: %d", c)
	}
	// perm: tokens do not spend attempts, even once limited.
	if c := put("perm:abc.def.ghi0123456789"); c != http.StatusOK {
		t.Fatalf("perm token = %d", c)
	}
}

func TestSaveTokenWithoutLimitersFailsClosed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.svc.Passwords = guardMatcher{}
	w := e.do(t, "owner", "PUT", "/api/integrations/youtrack", YouTrackRequest{BaseURL: "https://a.youtrack.cloud", Token: "Wrong-Guess-0123456789"})
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("= %d", w.Code)
	}
}

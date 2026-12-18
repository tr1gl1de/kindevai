package app_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

const ownPassword = "Correct-Horse-Battery-Staple-9"

// pwMatcher is a fake identity: the owner has a password, everyone else has none.
type pwMatcher struct {
	mu    sync.Mutex
	calls []string
}

func (m *pwMatcher) Matches(_ context.Context, userID, candidate string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, candidate)
	return userID == "owner1" && candidate == ownPassword, nil
}

const ytURL = "https://acme.youtrack.cloud"

func (e *env) untouched(t *testing.T) {
	t.Helper()
	if len(e.store.secrets) != 0 || e.store.yt != nil {
		t.Fatal("something was written")
	}
	if len(e.out.msgs) != 0 || len(e.probe.calls) != 0 {
		t.Fatal("YouTrack was asked")
	}
}

func isTokenIsPassword(err error) bool {
	var ve *domain.ValidationError
	return errors.As(err, &ve) && ve.Field == "token" && ve.Code == "token_is_password"
}

func TestSaveTokenRejectsOwnPassword(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.svc.Passwords = &pwMatcher{}
	if _, err := e.svc.ConfigureYouTrack(t.Context(), owner, ytURL, ownPassword); !isTokenIsPassword(err) {
		t.Fatalf("err = %v", err)
	}
	e.untouched(t)
}

func TestSaveTokenRejectsTrimmedPassword(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.svc.Passwords = &pwMatcher{}
	if _, err := e.svc.ConfigureYouTrack(t.Context(), owner, ytURL, "  "+ownPassword+"\n"); !isTokenIsPassword(err) {
		t.Fatalf("err = %v", err)
	}
	e.untouched(t)
}

func TestSaveTokenPermTokenSkipsCheck(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	m := &pwMatcher{}
	e.svc.Passwords = m
	if _, err := e.svc.ConfigureYouTrack(t.Context(), owner, ytURL, token); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{"perm-YWRtaW4=.NDQtMQ==.s3cr3tT0kenValue1234", "PERM-abc.def.ghi0123456789"} {
		if _, err := e.svc.ConfigureYouTrack(t.Context(), owner, ytURL, tok); err != nil {
			t.Fatal(err)
		}
	}
	if len(m.calls) != 0 {
		t.Fatalf("a perm token was compared: %v", m.calls)
	}
}

func TestSaveTokenNoPasswordAccountSaves(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.svc.Passwords = &pwMatcher{}
	// bob is not the owner, so the saver is the owner principal without a stored password: model it by another user id.
	nopw := owner
	nopw.UserID = "nopw1"
	if _, err := e.svc.ConfigureYouTrack(t.Context(), nopw, ytURL, ownPassword); err != nil {
		t.Fatalf("a passwordless account must save as before: %v", err)
	}
}

func TestSaveTokenRealTokenSaves(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.svc.Passwords = &pwMatcher{}
	if _, err := e.svc.ConfigureYouTrack(t.Context(), owner, ytURL, "ABCDEFGH-real-token-0123456789"); err != nil {
		t.Fatal(err)
	}
	if len(e.store.secrets) != 1 {
		t.Fatal("token not stored")
	}
}

func TestSaveTokenPasswordCheckErrorFailsClosed(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.svc.Passwords = failingMatcher{}
	if _, err := e.svc.ConfigureYouTrack(t.Context(), owner, ytURL, "ABCDEFGH-real-token-0123456789"); err == nil {
		t.Fatal("saved although the check failed")
	}
	e.untouched(t)
}

type failingMatcher struct{}

func (failingMatcher) Matches(context.Context, string, string) (bool, error) {
	return false, errors.New("boom")
}

func TestSaveTokenAuditHasNoSecret(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.svc.Passwords = &pwMatcher{}
	_, _ = e.svc.ConfigureYouTrack(t.Context(), owner, ytURL, ownPassword)
	if len(e.audit.entries) != 1 || e.audit.entries[0].Kind != "integration.youtrack_token_rejected" {
		t.Fatalf("audit = %+v", e.audit.entries)
	}
	if s := fmt.Sprintf("%+v|%s", e.audit.entries, e.logs.String()); strings.Contains(s, ownPassword) {
		t.Fatalf("the password leaked into the audit or logs: %s", s)
	}
}

type countAllow struct{ n, max int }

func (c *countAllow) Allow(string) bool { c.n++; return c.n <= c.max }

func TestLimitedMatcherChargesEveryComparison(t *testing.T) {
	t.Parallel()
	acc, cl := &countAllow{max: 100}, &countAllow{max: 100}
	e := newEnv(t)
	e.svc.Passwords = app.LimitedPasswordMatcher{Next: &pwMatcher{}, Account: acc, Client: cl}
	// A padded value is compared twice (as sent and trimmed): two attempts; a clean one once.
	_, _ = e.svc.ConfigureYouTrack(t.Context(), owner, ytURL, " Wrong-Guess-0123456789 ")
	if acc.n != 2 || cl.n != 2 {
		t.Fatalf("charged %d/%d, want 2/2", acc.n, cl.n)
	}
	_, _ = e.svc.ConfigureYouTrack(t.Context(), owner, ytURL, "Wrong-Guess-0123456780")
	if acc.n != 3 {
		t.Fatalf("charged %d, want 3", acc.n)
	}
}

func TestLimitedMatcherRefusesWhenLimitedOrUnconfigured(t *testing.T) {
	t.Parallel()
	for name, m := range map[string]app.LimitedPasswordMatcher{
		"account": {Next: &pwMatcher{}, Account: &countAllow{}, Client: &countAllow{max: 9}},
		"client":  {Next: &pwMatcher{}, Account: &countAllow{max: 9}, Client: &countAllow{}},
		"nil":     {Next: &pwMatcher{}},
	} {
		e := newEnv(t)
		e.svc.Passwords = m
		if _, err := e.svc.ConfigureYouTrack(t.Context(), owner, ytURL, ownPassword); !errors.Is(err, app.ErrPasswordCheckLimited) {
			t.Fatalf("%s: %v", name, err)
		}
		e.untouched(t)
	}
}

package app

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

func TestPasswordMatcherMatchesOnlyOwnPassword(t *testing.T) {
	t.Parallel()
	m := PasswordMatcher{
		Users: &fakeUsers{byLogin: map[domain.Login]domain.User{
			"anna": {ID: "u1", PasswordHash: "h:Secret-pass-12345"},
			"nopw": {ID: "u2"},
		}},
		Passwords: &fakeVerifier{},
	}
	for _, c := range []struct {
		user, cand string
		want       bool
	}{{"u1", "Secret-pass-12345", true}, {"u1", "other", false}, {"u2", "", false}, {"u2", "anything", false}} {
		got, err := m.Matches(t.Context(), c.user, c.cand)
		if err != nil || got != c.want {
			t.Fatalf("%s/%q = %v, %v; want %v", c.user, c.cand, got, err, c.want)
		}
	}
	if _, err := m.Matches(t.Context(), "ghost", "x"); err == nil {
		t.Fatal("an unknown user must be an error, not a silent no-match")
	}
}

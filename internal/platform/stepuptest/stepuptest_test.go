package stepuptest_test

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/stepuptest"
)

type fakeT struct {
	testing.TB
	failed bool
}

func (f *fakeT) Helper()               {}
func (f *fakeT) Fatalf(string, ...any) { f.failed = true }

func TestCoversIsTheAssertion(t *testing.T) {
	t.Parallel()
	ok := []byte(`{"error":"step_up_required","scope":"telegram:unlink"}`)
	stepuptest.Covers(t, "DELETE /api/telegram/link", "telegram:unlink", 403, ok)
	stepuptest.CoversError(t, "POST /x", "passkey:register", "reauth_required", 403,
		[]byte(`{"error":"reauth_required","scope":"passkey:register"}`))
	for name, c := range map[string]struct {
		route, scope string
		code         int
		body         string
	}{
		"status":         {"GET /x", "telegram:unlink", 200, string(ok)},
		"error":          {"GET /x", "telegram:unlink", 403, `{"error":"forbidden","scope":"telegram:unlink"}`},
		"other target":   {"GET /x", "telegram:other", 403, string(ok)},
		"no scope":       {"GET /x", "telegram:unlink", 403, `{"error":"step_up_required"}`},
		"not json":       {"GET /x", "telegram:unlink", 403, `nope`},
		"bad route":      {"api/x", "telegram:unlink", 403, string(ok)},
		"unregistered":   {"GET /x", "nope:1", 403, `{"error":"step_up_required","scope":"nope:1"}`},
		"empty target":   {"GET /x", "telegram:", 403, `{"error":"step_up_required","scope":"telegram:"}`},
		"scope no colon": {"GET /x", "telegram", 403, `{"error":"step_up_required","scope":"telegram"}`},
	} {
		f := &fakeT{TB: t}
		stepuptest.Covers(f, c.route, c.scope, c.code, []byte(c.body))
		if !f.failed {
			t.Errorf("%s: Covers accepted it", name)
		}
	}
}

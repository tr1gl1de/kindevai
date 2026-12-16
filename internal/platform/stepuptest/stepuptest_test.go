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

func TestCoversValidatesRouteAndScope(t *testing.T) {
	t.Parallel()
	stepuptest.Covers(t, "DELETE /api/telegram/link", "telegram:unlink")
	covers := stepuptest.Covers // not a literal call: the matrix reads call sites, these are invalid on purpose
	for _, c := range [][2]string{{"api/x", "telegram:unlink"}, {"GET", "telegram:unlink"}, {"GET /x", "nope:1"}, {"GET /x", "telegram"}} {
		f := &fakeT{TB: t}
		covers(f, c[0], c[1])
		if !f.failed {
			t.Errorf("Covers(%q, %q) accepted", c[0], c[1])
		}
	}
}

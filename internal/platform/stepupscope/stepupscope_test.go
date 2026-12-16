package stepupscope_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
)

var targetRe = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

func TestTargetJoinsAndSplitsUnambiguously(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		parts      []string
		want, a, b string
	}{
		{[]string{"P1"}, "P1", "P1", ""},
		{[]string{"P1", "bob.smith"}, "P1.bob.smith", "P1", "bob.smith"}, // only the last part may hold a dot
		{[]string{"A1", strings.Repeat("f", 64)}, "A1." + strings.Repeat("f", 64), "A1", strings.Repeat("f", 64)},
	} {
		got := stepupscope.Target(c.parts...)
		if got != c.want {
			t.Errorf("Target(%q) = %q, want %q", c.parts, got, c.want)
		}
		if a, b, hashed := stepupscope.Split(got); a != c.a || b != c.b || hashed {
			t.Errorf("Split(%q) = %q %q %v", got, a, b, hashed)
		}
	}
}

// A target that would be too long, ambiguous (a dot in a leading part) or hold other characters is replaced by a
// fixed-length digest: always a valid scope target, distinct per input, never split into names.
func TestTargetHashesLongAmbiguousOrForeignInput(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, parts := range [][]string{
		{strings.Repeat("x", 200)},
		{"a.b", "c"},
		{"a", "b.c"}, // the unambiguous twin of the line above stays readable
		{"proj", "Ünïcode login"},
		{"proj", ""},
		{strings.Repeat("y", 100), strings.Repeat("z", 100)},
	} {
		got := stepupscope.Target(parts...)
		if !targetRe.MatchString(got) {
			t.Errorf("Target(%q) = %q is not a valid scope target", parts, got)
		}
		if seen[got] {
			t.Errorf("Target(%q) = %q collides", parts, got)
		}
		seen[got] = true
	}
	if got := stepupscope.Target("a", "b.c"); got != "a.b.c" {
		t.Fatalf("readable target = %q", got)
	}
	long := stepupscope.Target(strings.Repeat("x", 200))
	if !strings.HasPrefix(long, stepupscope.HashPrefix) || len(long) > 128 {
		t.Fatalf("long target = %q", long)
	}
	if a, b, hashed := stepupscope.Split(long); !hashed || a != "" || b != "" {
		t.Fatalf("Split(hashed) = %q %q %v", a, b, hashed)
	}
	if stepupscope.Target("a.b", "c") == stepupscope.Target("a", "b.c") {
		t.Fatal("ambiguous parts map to the same target")
	}
}

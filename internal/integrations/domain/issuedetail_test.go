package domain

import "testing"

// KIN-687 AC3: a link's kind comes from its type's name and direction, never from the wording, which may be in any language.
func TestLinkKindOfAType(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, direction, want string }{
		{"Subtask", "OUTWARD", "parent"},
		{"Subtask", "INWARD", "subtask"},
		{"Depend", "OUTWARD", "blocks"},
		{"Depend", "INWARD", "blocked_by"},
		{" subtask ", "INWARD", "subtask"},
		{"Relates", "BOTH", "relates"},
		{"Duplicate", "OUTWARD", "relates"},
		{"Subtask", "BOTH", "relates"},
		{"Depend", "", "relates"},
		{"depends on", "INWARD", "relates"},
		{"", "", "relates"},
	} {
		if got := LinkKindOf(c.name, c.direction); string(got) != c.want {
			t.Errorf("%q %s = %s, want %s", c.name, c.direction, got, c.want)
		}
	}
}

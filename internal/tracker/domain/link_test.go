package domain

import (
	"errors"
	"testing"
)

// KIN-687 AC1: a link asked for from either end is the same stored link, and each end reads its own side of it.
func TestLinkKindsReadFromBothEnds(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		kind, other string
		want        Link
	}{
		{"blocks", "blocked_by", Link{From: "b", To: "a", Kind: LinkBlocks}},
		{"blocked_by", "blocks", Link{From: "a", To: "b", Kind: LinkBlocks}},
		{"parent", "subtask", Link{From: "b", To: "a", Kind: LinkParent}},
		{"subtask", "parent", Link{From: "a", To: "b", Kind: LinkParent}},
		{"relates", "relates", Link{From: "a", To: "b", Kind: LinkRelates}},
	} {
		l, err := NewLinkFrom("b", "a", c.kind)
		if err != nil || l != c.want {
			t.Errorf("%s = %+v, %v, want %+v", c.kind, l, err, c.want)
		}
		if here, there := l.KindFrom("b"), l.KindFrom("a"); here != c.kind || there != c.other {
			t.Errorf("%s reads %s and %s, want %s", c.kind, here, there, c.other)
		}
	}
	for _, kind := range []string{"", "Parent", "duplicates"} {
		if _, err := NewLinkFrom("a", "b", kind); err == nil {
			t.Errorf("kind %q accepted", kind)
		}
	}
	if _, err := NewLinkFrom("a", "a", "parent"); err == nil {
		t.Error("a card is its own parent")
	}
}

// KIN-687 AC1: one parent at most, no cycles.
func TestCheckParent(t *testing.T) {
	t.Parallel()
	parents := map[string]string{"child": "mid", "mid": "root"}
	for _, c := range []struct {
		parent, child string
		want          error
	}{
		{"root", "other", nil},
		{"child", "other", nil},
		{"mid", "child", nil}, // the link that is there: the store says it exists
		{"root", "child", ErrHasParent},
		{"child", "root", ErrParentCycle},
		{"mid", "root", ErrParentCycle},
	} {
		if err := CheckParent(c.parent, c.child, parents); !errors.Is(err, c.want) {
			t.Errorf("%s over %s = %v, want %v", c.parent, c.child, err, c.want)
		}
	}
	// A cycle that slipped in is not followed forever.
	if err := CheckParent("x", "z", map[string]string{"x": "y", "y": "x"}); err != nil {
		t.Errorf("old cycle: %v", err)
	}
}

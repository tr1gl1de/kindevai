package domain

import (
	"fmt"
	"slices"
	"testing"
)

func blocks(pairs ...string) []Link {
	var out []Link
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, Link{From: pairs[i], To: pairs[i+1], Kind: LinkBlocks})
	}
	return out
}

func TestBlockGraph(t *testing.T) {
	t.Parallel()
	// root -> a -> b -> c, short -> b, root -> d; x relates to c.
	links := append(blocks("root", "a", "a", "b", "short", "b", "b", "c", "root", "d"),
		Link{From: "x", To: "c", Kind: LinkRelates})
	g := NewBlockGraph(links)
	for id, want := range map[string][]string{"b": {"b", "a", "root"}, "root": {"root"}, "short": {"short"}, "x": {"x"}} {
		if got := g.Chain(id); !slices.Equal(got, want) {
			t.Errorf("chain of %s: %v, want %v", id, got, want)
		}
	}
	for id, want := range map[string]int{"root": 4, "short": 2, "b": 1, "c": 0, "x": 0} {
		if got := g.HoldsUp(id); got != want {
			t.Errorf("%s holds up %d, want %d", id, got, want)
		}
	}
}

func TestBlockGraphBounds(t *testing.T) {
	t.Parallel()
	cyclic := NewBlockGraph(blocks("a", "b", "b", "a"))
	if c := cyclic.Chain("a"); len(c) > 3 {
		t.Fatalf("cycle followed: %v", c)
	}
	if n := cyclic.HoldsUp("a"); n != 1 {
		t.Fatalf("cycle holds up %d", n)
	}
	var pairs []string
	for i := range MaxHeldUp + 50 {
		pairs = append(pairs, "hub", fmt.Sprint(i))
	}
	if n := NewBlockGraph(blocks(pairs...)).HoldsUp("hub"); n != MaxHeldUp {
		t.Fatalf("hub holds up %d, want the bound %d", n, MaxHeldUp)
	}
}

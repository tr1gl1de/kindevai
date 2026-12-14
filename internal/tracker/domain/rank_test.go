package domain

import (
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func mustBetween(t *testing.T, prev, next Rank) Rank {
	t.Helper()
	r, err := RankBetween(prev, next)
	if err != nil {
		t.Fatalf("between %q and %q: %v", prev, next, err)
	}
	if err := r.Validate(); err != nil {
		t.Fatalf("between %q and %q = %q: %v", prev, next, r, err)
	}
	if (prev != "" && r <= prev) || (next != "" && r >= next) {
		t.Fatalf("between %q and %q = %q is out of order", prev, next, r)
	}
	return r
}

func TestRankBetweenNeighboursAndEdges(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ prev, next Rank }{
		{"", ""}, {"", "i"}, {"i", ""}, {"a", "b"}, {"a", "a01"}, {"a1", "a2"}, {"0001", "0002"},
		{"zzzz", ""}, {"", "0001"}, {"y", "z"}, {"a", "az"},
	} {
		mustBetween(t, c.prev, c.next)
	}
}

func TestRankBetweenRefusesBadInput(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ prev, next Rank }{
		{"b", "a"}, {"a", "a"}, {"A", ""}, {"", "a0"}, {"a-b", ""},
	} {
		if r, err := RankBetween(c.prev, c.next); err == nil {
			t.Errorf("between %q and %q = %q, want an error", c.prev, c.next, r)
		}
	}
}

// Property: any sequence of inserts at random places (first, last, between neighbours) keeps a strictly ordered,
// valid column.
func TestRankRandomInsertsStayOrdered(t *testing.T) {
	t.Parallel()
	rnd := rand.New(rand.NewPCG(7, 240))
	for range 20 {
		var col []Rank
		for range 300 {
			i := rnd.IntN(len(col) + 1)
			var prev, next Rank
			if i > 0 {
				prev = col[i-1]
			}
			if i < len(col) {
				next = col[i]
			}
			col = slices.Insert(col, i, mustBetween(t, prev, next))
		}
		if !slices.IsSorted(col) || len(slices.Compact(slices.Clone(col))) != len(col) {
			t.Fatal("column is not strictly ordered")
		}
	}
}

// Cards added at the end of a column (new cards, an import, the agent's moves) keep short ranks: 10 000 in a row never
// exhaust them, also after a rank an older version left close to the end.
func TestRanksAtTheEndStayShort(t *testing.T) {
	t.Parallel()
	for _, start := range []Rank{"", "i", "zzzzzzi", Rank(strings.Repeat("z", 40)), SpreadRanks(MaxIssuesPerProject)[MaxIssuesPerProject-1]} {
		prev := start
		for range MaxIssuesPerProject {
			r := mustBetween(t, prev, "")
			if (len(start)/appendWidth+2)*appendWidth < len(r) {
				t.Fatalf("after %q: %q is long", start, r)
			}
			prev = r
		}
	}
	if _, err := RankBetween(Rank(strings.Repeat("z", MaxRankLen)), ""); !errors.Is(err, ErrRankExhausted) {
		t.Fatalf("after the last rank: %v", err)
	}
}

// Repeated inserts at one spot grow the rank until it is exhausted; the column is then spread again.
func TestRankExhaustionAndSpread(t *testing.T) {
	t.Parallel()
	prev, next := Rank("a"), Rank("b")
	var err error
	for range 10_000 {
		var r Rank
		if r, err = RankBetween(prev, next); err != nil {
			break
		}
		next = r
	}
	if !errors.Is(err, ErrRankExhausted) {
		t.Fatalf("err = %v, want ErrRankExhausted", err)
	}
	for _, n := range []int{0, 1, 2, 35, 36, 1000, MaxIssuesPerProject} {
		rs := SpreadRanks(n)
		if len(rs) != n || !slices.IsSorted(rs) || len(slices.Compact(slices.Clone(rs))) != n {
			t.Fatalf("spread %d: not %d ordered distinct ranks", n, n)
		}
		for _, r := range rs {
			if err := r.Validate(); err != nil {
				t.Fatalf("spread %d: %q: %v", n, r, err)
			}
		}
		if n > 1 {
			mustBetween(t, rs[0], rs[1])
			mustBetween(t, "", rs[0])
			mustBetween(t, rs[n-1], "")
		}
	}
}

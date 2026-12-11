package domain

import (
	"errors"
	"strings"
)

// Rank orders the cards of a column lexicographically (RFC KB KIN-A-34 §3.4): a base-36 fraction 0.d1d2… written
// with the digits 0-9a-z and no trailing zero, so there is always a rank strictly between two neighbours and a
// move rewrites one row. Repeated inserts at one spot grow the rank; past MaxRankLen the column is spread again
// (SpreadRanks), which is rare.
type Rank string

const (
	rankDigits = "0123456789abcdefghijklmnopqrstuvwxyz"
	rankBase   = len(rankDigits)
	// MaxRankLen bounds a rank (characters; the schema checks the same bound).
	MaxRankLen = 64
)

var (
	// ErrRankExhausted: no rank of at most MaxRankLen fits between the neighbours; spread the column's ranks.
	ErrRankExhausted = errors.New("rank space between the neighbours is exhausted")
	// ErrRankOrder: the "previous" rank is not before the "next" one.
	ErrRankOrder = errors.New("ranks are out of order")
)

// Validate reports a well-formed rank.
func (r Rank) Validate() error {
	if r == "" || len(r) > MaxRankLen || r[len(r)-1] == '0' {
		return invalid("rank", "rank")
	}
	for i := range len(r) {
		if strings.IndexByte(rankDigits, r[i]) < 0 {
			return invalid("rank", "rank")
		}
	}
	return nil
}

// RankBetween returns a rank strictly between prev and next; "" stands for the column's start (prev) or end
// (next).
func RankBetween(prev, next Rank) (Rank, error) {
	for _, r := range []Rank{prev, next} {
		if r != "" {
			if err := r.Validate(); err != nil {
				return "", err
			}
		}
	}
	if prev != "" && next != "" && prev >= next {
		return "", ErrRankOrder
	}
	r := Rank(between(string(prev), string(next)))
	if len(r) > MaxRankLen {
		return "", ErrRankExhausted
	}
	return r, nil
}

func digitAt(s string, i int) int {
	if i >= len(s) {
		return 0
	}
	return strings.IndexByte(rankDigits, s[i])
}

func tail(s string, n int) string {
	if n >= len(s) {
		return ""
	}
	return s[n:]
}

// between is the midpoint of the fractions a < b (b "" = 1); neither has a trailing zero.
func between(a, b string) string {
	if b != "" {
		n := 0
		for n < len(b) && digitAt(a, n) == digitAt(b, n) {
			n++
		}
		if n > 0 {
			return b[:n] + between(tail(a, n), b[n:])
		}
	}
	da, db := digitAt(a, 0), rankBase
	if b != "" {
		db = digitAt(b, 0)
	}
	if db-da > 1 {
		return string(rankDigits[(da+db)/2])
	}
	if len(b) > 1 {
		return b[:1]
	}
	return string(rankDigits[da]) + between(tail(a, 1), "")
}

// SpreadRanks returns n ranks spaced evenly over the whole range, in order: the ranks of a column rebuilt after
// ErrRankExhausted (or of cards created in bulk).
func SpreadRanks(n int) []Rank {
	if n <= 0 {
		return nil
	}
	width, space := 1, rankBase
	for space <= n {
		width, space = width+1, space*rankBase
	}
	out := make([]Rank, n)
	buf := make([]byte, width)
	for i := range n {
		v := (i + 1) * space / (n + 1)
		for j := width - 1; j >= 0; j-- {
			buf[j] = rankDigits[v%rankBase]
			v /= rankBase
		}
		out[i] = Rank(strings.TrimRight(string(buf), "0"))
	}
	return out
}

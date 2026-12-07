package domain

import (
	"errors"
	"testing"
	"time"
)

var t0 = time.Unix(1_800_000_000, 0)

// AC: ≤ 1 open session per runner and ≤ 2 per Owner.
func TestAdmit(t *testing.T) {
	t.Parallel()
	l := DefaultLimits()
	open := []Session{{RunnerID: "r1", UserID: "u1"}, {RunnerID: "r2", UserID: "u2"}}
	cases := []struct {
		name         string
		open         []Session
		runner, user string
		want         error
	}{
		{"free runner", open, "r3", "u1", nil},
		{"runner busy", open, "r1", "u2", ErrRunnerBusy},
		{"user at limit", append(open, Session{RunnerID: "r3", UserID: "u1"}), "r4", "u1", ErrUserBusy},
		{"nothing open", nil, "r1", "u1", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if err := Admit(c.open, c.runner, c.user, l); !errors.Is(err, c.want) {
				t.Fatalf("err %v, want %v", err, c.want)
			}
		})
	}
}

// AC: idle 15 min / max 60 min, with a warning 1 min before.
func TestCheck(t *testing.T) {
	t.Parallel()
	l := DefaultLimits()
	s := Session{OpenedAt: t0, LastInput: t0}
	cases := []struct {
		name      string
		lastInput time.Duration // after open
		now       time.Duration // after open
		warned    time.Time
		end       string
		warn      bool
	}{
		{"fresh", 0, time.Minute, time.Time{}, "", false},
		{"idle warning", 0, 14*time.Minute + time.Second, time.Time{}, "", true},
		{"idle warned once", 0, 14*time.Minute + 30*time.Second, t0.Add(15 * time.Minute), "", false},
		{"idle end", 0, 15 * time.Minute, time.Time{}, ReasonIdle, false},
		{"typing keeps it", 50 * time.Minute, 59*time.Minute + time.Second, time.Time{}, "", true},
		{"max end despite typing", 59 * time.Minute, 60 * time.Minute, time.Time{}, ReasonMax, false},
		{"new idle deadline warns again", 10 * time.Minute, 24*time.Minute + 30*time.Second, t0.Add(15 * time.Minute), "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			s := s
			s.LastInput = t0.Add(c.lastInput)
			v := s.Check(t0.Add(c.now), l, c.warned)
			if v.End != c.end || v.Warn != c.warn {
				t.Fatalf("verdict %+v", v)
			}
		})
	}
}

func TestValidSize(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		cols, rows int
		ok         bool
	}{{80, 24, true}, {0, 24, false}, {80, -1, false}, {1001, 24, false}, {1000, 1000, true}} {
		if ValidSize(c.cols, c.rows) != c.ok {
			t.Errorf("%dx%d", c.cols, c.rows)
		}
	}
}

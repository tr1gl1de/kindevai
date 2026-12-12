package domain

import (
	"errors"
	"fmt"
	"slices"
	"time"
)

// Schedule says when runners may run (KB KIN-A-30 §13, KIN-A-31 §3.10): weekly windows in an IANA time zone. It is
// read on the zone's wall clock, so a window keeps its local times across DST changes: a start in the skipped hour
// opens the window at the jump, and a repeated hour is inside a window that covers it both times. A window whose
// Stop is not after its Start crosses midnight and belongs to the day it starts. nil: always allowed; no windows:
// never.
type Schedule struct {
	Location *time.Location
	Windows  []Window
}

// Window is one weekly window: on Days (indexed by time.Weekday) from Start until Stop, in minutes of the day.
type Window struct {
	Days        [7]bool
	Start, Stop int
}

var weekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"} // time.Weekday order

// ErrWindow: a schedule window is not valid.
var ErrWindow = errors.New("invalid schedule window")

// NewWindow builds a window from the wire form: days mon..sun, "HH:MM" times that differ.
func NewWindow(days []string, start, stop string) (Window, error) {
	var w Window
	if len(days) == 0 {
		return w, fmt.Errorf("%w: no days", ErrWindow)
	}
	for _, d := range days {
		i := slices.Index(weekdays, d)
		if i < 0 {
			return w, fmt.Errorf("%w: day %q", ErrWindow, d)
		}
		w.Days[i] = true
	}
	var err error
	if w.Start, err = clock(start); err != nil {
		return w, err
	}
	if w.Stop, err = clock(stop); err != nil {
		return w, err
	}
	if w.Start == w.Stop {
		return w, fmt.Errorf("%w: start equals stop", ErrWindow)
	}
	return w, nil
}

func clock(s string) (int, error) {
	if len(s) != 5 || s[2] != ':' {
		return 0, fmt.Errorf("%w: time %q", ErrWindow, s)
	}
	d := func(b byte) int { return int(b - '0') }
	for _, k := range []int{0, 1, 3, 4} {
		if s[k] < '0' || s[k] > '9' {
			return 0, fmt.Errorf("%w: time %q", ErrWindow, s)
		}
	}
	h, m := d(s[0])*10+d(s[1]), d(s[3])*10+d(s[4])
	if h > 23 || m > 59 {
		return 0, fmt.Errorf("%w: time %q", ErrWindow, s)
	}
	return h*60 + m, nil
}

// Allows reports whether t is inside a window.
func (s *Schedule) Allows(t time.Time) bool {
	if s == nil {
		return true
	}
	loc := s.Location
	if loc == nil {
		loc = time.UTC
	}
	local := t.In(loc)
	day := local.Weekday()
	prev := (day + 6) % 7
	minute := local.Hour()*60 + local.Minute()
	for _, w := range s.Windows {
		if w.Start < w.Stop {
			if w.Days[day] && minute >= w.Start && minute < w.Stop {
				return true
			}
			continue
		}
		// Crosses midnight: the evening of a listed day, or the morning after one.
		if w.Days[day] && minute >= w.Start || w.Days[prev] && minute < w.Stop {
			return true
		}
	}
	return false
}

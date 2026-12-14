package domain

import (
	"testing"
	"time"
)

func mustSchedule(t *testing.T, tz string, ws ...Window) *Schedule {
	t.Helper()
	loc, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatal(err)
	}
	return &Schedule{Location: loc, Windows: ws}
}

func mustWindow(t *testing.T, days []string, start, stop string) Window {
	t.Helper()
	w, err := NewWindow(days, start, stop)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func at(t *testing.T, tz, s string) time.Time {
	t.Helper()
	loc, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatal(err)
	}
	v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestScheduleNilAllowsAlwaysAndNoWindowsNever(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC)
	var none *Schedule
	if !none.Allows(now) {
		t.Fatal("no schedule must allow")
	}
	if mustSchedule(t, "UTC").Allows(now) {
		t.Fatal("a schedule without windows must never allow")
	}
}

func TestScheduleWeekdayWindow(t *testing.T) {
	t.Parallel()
	// 2026-12-07 is a Monday.
	s := mustSchedule(t, "Europe/Berlin", mustWindow(t, []string{"mon", "tue", "wed", "thu", "fri"}, "09:00", "18:00"))
	for _, c := range []struct {
		when string
		want bool
	}{
		{"2026-12-07 08:59", false},
		{"2026-12-07 09:00", true}, // start inclusive
		{"2026-12-07 17:59", true},
		{"2026-12-07 18:00", false}, // stop exclusive
		{"2026-12-11 12:00", true},  // Friday
		{"2026-12-12 12:00", false}, // Saturday
	} {
		if got := s.Allows(at(t, "Europe/Berlin", c.when)); got != c.want {
			t.Errorf("%s: allows = %v, want %v", c.when, got, c.want)
		}
	}
}

func TestScheduleWindowCrossingMidnightBelongsToTheDayItStarts(t *testing.T) {
	t.Parallel()
	// Friday 22:00 → Saturday 06:00 only.
	s := mustSchedule(t, "UTC", mustWindow(t, []string{"fri"}, "22:00", "06:00"))
	for _, c := range []struct {
		when string
		want bool
	}{
		{"2026-12-11 21:59", false}, // Friday
		{"2026-12-11 22:00", true},
		{"2026-12-11 23:59", true},
		{"2026-12-12 00:00", true}, // Saturday, the night goes on
		{"2026-12-12 05:59", true},
		{"2026-12-12 06:00", false},
		{"2026-12-12 22:30", false}, // Saturday night is not in the window
		{"2026-12-11 03:00", false}, // Friday early morning: Thursday did not start a window
		{"2026-12-13 01:00", false},
	} {
		if got := s.Allows(at(t, "UTC", c.when)); got != c.want {
			t.Errorf("%s: allows = %v, want %v", c.when, got, c.want)
		}
	}
	// Sunday night wraps into Monday.
	s = mustSchedule(t, "UTC", mustWindow(t, []string{"sun"}, "23:00", "01:00"))
	if !s.Allows(at(t, "UTC", "2026-12-14 00:30")) || s.Allows(at(t, "UTC", "2026-12-14 01:00")) {
		t.Fatal("a Sunday window must cover Monday 00:00-01:00")
	}
}

func TestScheduleUsesTheWallClockOfItsTimezone(t *testing.T) {
	t.Parallel()
	s := mustSchedule(t, "Asia/Tokyo", mustWindow(t, []string{"mon"}, "09:00", "10:00"))
	// Monday 09:30 in Tokyo is Monday 00:30 UTC; Sunday 23:30 UTC is Monday 08:30 in Tokyo.
	if !s.Allows(time.Date(2026, 12, 7, 0, 30, 0, 0, time.UTC)) {
		t.Fatal("Monday 09:30 Tokyo must be in the window")
	}
	if s.Allows(time.Date(2026, 12, 6, 23, 30, 0, 0, time.UTC)) {
		t.Fatal("Monday 08:30 Tokyo must be outside")
	}
	// The same instant in another zone answers by that zone's wall clock.
	ny := mustSchedule(t, "America/New_York", mustWindow(t, []string{"sun"}, "19:00", "20:00"))
	if !ny.Allows(time.Date(2026, 12, 7, 0, 30, 0, 0, time.UTC)) {
		t.Fatal("Sunday 19:30 New York must be in the window")
	}
}

func TestScheduleIsDSTSafe(t *testing.T) {
	t.Parallel()
	// Europe/Berlin: 2026-03-29 02:00 → 03:00 (spring forward), 2026-10-25 03:00 → 02:00 (fall back).
	berlin, _ := time.LoadLocation("Europe/Berlin")
	spring := mustSchedule(t, "Europe/Berlin", mustWindow(t, []string{"sun"}, "02:30", "05:00"))
	// 02:30 does not exist that night: the window opens with the jump, at 03:00 local (01:00 UTC).
	if spring.Allows(time.Date(2026, 3, 29, 0, 59, 0, 0, time.UTC)) {
		t.Fatal("01:59 local is before the window")
	}
	if !spring.Allows(time.Date(2026, 3, 29, 1, 0, 0, 0, time.UTC)) {
		t.Fatal("03:00 local (after the skipped hour) must be in the window")
	}
	if spring.Allows(time.Date(2026, 3, 29, 3, 0, 0, 0, time.UTC)) { // 05:00 local
		t.Fatal("05:00 local closes the window")
	}
	// A night window across the change keeps local times: 22:00 → 06:00 local, whatever the offset.
	night := mustSchedule(t, "Europe/Berlin", mustWindow(t, []string{"sat"}, "22:00", "06:00"))
	if !night.Allows(time.Date(2026, 3, 29, 3, 59, 0, 0, time.UTC)) { // 05:59 CEST
		t.Fatal("05:59 local Sunday must be in the window")
	}
	if night.Allows(time.Date(2026, 3, 29, 4, 0, 0, 0, time.UTC)) { // 06:00 CEST
		t.Fatal("06:00 local Sunday closes the window")
	}
	// Fall back: 02:00-03:00 local happens twice; the wall clock is in the window both times.
	fall := mustSchedule(t, "Europe/Berlin", mustWindow(t, []string{"sun"}, "02:00", "03:00"))
	first := time.Date(2026, 10, 25, 0, 30, 0, 0, time.UTC)  // 02:30 CEST
	second := time.Date(2026, 10, 25, 1, 30, 0, 0, time.UTC) // 02:30 CET
	if first.In(berlin).Hour() != 2 || second.In(berlin).Hour() != 2 {
		t.Fatal("test setup: both instants are 02:30 local")
	}
	if !fall.Allows(first) || !fall.Allows(second) {
		t.Fatal("both 02:30 must be in the window")
	}
	if fall.Allows(time.Date(2026, 10, 25, 2, 0, 0, 0, time.UTC)) { // 03:00 CET
		t.Fatal("03:00 local closes the window")
	}
}

func TestNewWindowRejectsInvalidInput(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		days        []string
		start, stop string
	}{
		{nil, "09:00", "10:00"},
		{[]string{"monday"}, "09:00", "10:00"},
		{[]string{"mon"}, "9:00", "10:00"},
		{[]string{"mon"}, "24:00", "10:00"},
		{[]string{"mon"}, "09:60", "10:00"},
		{[]string{"mon"}, "09:00", "09:00"},
	} {
		if _, err := NewWindow(c.days, c.start, c.stop); err == nil {
			t.Errorf("NewWindow(%v, %q, %q) accepted", c.days, c.start, c.stop)
		}
	}
}

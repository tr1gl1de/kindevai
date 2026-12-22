// Package domain is the insights context (KIN-158): a read-only view across the other contexts for the Overview
// dashboard — what the AI delivered in a period compared with the period before. It owns no tables; the facts come
// from the workflow, approvals, alerts and runners contexts through ports.
package domain

import (
	"errors"
	"slices"
	"time"
)

// ErrInvalidPeriod: the period is not one the dashboard offers.
var ErrInvalidPeriod = errors.New("invalid period")

// Period is the dashboard's time range.
type Period string

// The periods the dashboard offers.
const (
	Period7d  Period = "7d"
	Period30d Period = "30d"
)

// ParsePeriod reads a period; empty means 7 days.
func ParsePeriod(s string) (Period, error) {
	switch Period(s) {
	case "", Period7d:
		return Period7d, nil
	case Period30d:
		return Period30d, nil
	}
	return "", ErrInvalidPeriod
}

// Days is the period's length in days.
func (p Period) Days() int {
	if p == Period30d {
		return 30
	}
	return 7
}

const dayLen = 24 * time.Hour

// Window is the current period — the last Days whole UTC days ending with today (so today counts up) — and the
// previous one right before it over the same elapsed time (Days days earlier, up to the same time of day), so a
// trend never compares part of today with a whole day.
type Window struct {
	Period   Period
	Days     int
	PrevFrom time.Time // start of the previous period
	PrevTo   time.Time // end of the previous period: now, Days days earlier
	From     time.Time // start of the current period
	To       time.Time // now
}

// NewWindow is the window of p at now.
func NewWindow(p Period, now time.Time) Window {
	now = now.UTC()
	days := p.Days()
	today := now.Truncate(dayLen)
	from := today.AddDate(0, 0, -(days - 1))
	return Window{Period: p, Days: days, PrevFrom: from.AddDate(0, 0, -days), PrevTo: now.AddDate(0, 0, -days), From: from, To: now}
}

// Current reports whether t falls in the current period.
func (w Window) Current(t time.Time) bool { return !t.Before(w.From) && !t.After(w.To) }

// Previous reports whether t falls in the previous period.
func (w Window) Previous(t time.Time) bool { return !t.Before(w.PrevFrom) && !t.After(w.PrevTo) }

// Merge is a pull request of a task merged into the integration branch.
type Merge struct {
	TaskID, TaskTitle, ProjectID string
	Repository, URL              string
	Number                       int
	TaskCreatedAt, MergedAt      time.Time
}

// Work is a task's settled agent time, counted on the day of the task's last activity.
type Work struct {
	At       time.Time
	Duration time.Duration
}

// Facts are what happened since the previous period started.
type Facts struct {
	Completed []time.Time // when tasks completed
	Merges    []Merge
	Work      []Work
}

// Trend is a count (or nanoseconds) in the current and the previous period.
type Trend struct{ Current, Previous int64 }

// DurationTrend is a duration in the current and the previous period; nil when there is nothing to measure.
type DurationTrend struct{ Current, Previous *time.Duration }

// DayTotal is the agent time of one UTC day.
type DayTotal struct {
	Day   time.Time
	Total time.Duration
}

// Summary is the delivery of the window.
type Summary struct {
	TasksCompleted Trend
	PRsMerged      Trend
	AgentTime      Trend // nanoseconds
	LeadTime       DurationTrend
	AgentTimeByDay []DayTotal // one per day of the current period, oldest first
}

// Summarize computes the window's delivery metrics from the facts; facts outside both periods are ignored.
func Summarize(w Window, f Facts) Summary {
	s := Summary{AgentTimeByDay: make([]DayTotal, w.Days)}
	for i := range s.AgentTimeByDay {
		s.AgentTimeByDay[i].Day = w.From.AddDate(0, 0, i)
	}
	count := func(tr *Trend, t time.Time, n int64) {
		switch {
		case w.Current(t):
			tr.Current += n
		case w.Previous(t):
			tr.Previous += n
		}
	}
	for _, at := range f.Completed {
		count(&s.TasksCompleted, at, 1)
	}
	var lead, prevLead []time.Duration
	for _, m := range f.Merges {
		count(&s.PRsMerged, m.MergedAt, 1)
		d := m.MergedAt.Sub(m.TaskCreatedAt)
		switch {
		case d < 0: // merged "before" the task existed (clock skew, imported task): no lead time to measure
		case w.Current(m.MergedAt):
			lead = append(lead, d)
		case w.Previous(m.MergedAt):
			prevLead = append(prevLead, d)
		}
	}
	s.LeadTime = DurationTrend{Current: Median(lead), Previous: Median(prevLead)}
	for _, x := range f.Work {
		count(&s.AgentTime, x.At, int64(x.Duration))
		if w.Current(x.At) {
			if i := int(x.At.UTC().Sub(w.From) / dayLen); i >= 0 && i < len(s.AgentTimeByDay) {
				s.AgentTimeByDay[i].Total += x.Duration
			}
		}
	}
	return s
}

// Median is the median duration (the mean of the middle two for an even count); nil for none.
func Median(ds []time.Duration) *time.Duration {
	if len(ds) == 0 {
		return nil
	}
	s := slices.Clone(ds)
	slices.Sort(s)
	m := s[len(s)/2]
	if len(s)%2 == 0 {
		m = (s[len(s)/2-1] + m) / 2
	}
	return &m
}

// ActivityKind is what happened in a recent activity entry.
type ActivityKind string

// The kinds of recent activity.
const (
	ActivityPRMerged          ActivityKind = "pr_merged"
	ActivityApprovalRequested ActivityKind = "approval_requested"
	ActivityApprovalDecided   ActivityKind = "approval_decided"
	ActivityTaskFailed        ActivityKind = "task_failed"
)

// Activity is one entry of the recent activity feed.
type Activity struct {
	Kind       ActivityKind
	At         time.Time
	ProjectID  string
	TaskID     string
	TaskTitle  string
	URL        string // the pull request
	Number     int    // the pull request number
	Repository string
	ApprovalID string
	Scope      string // the approval's scope (execute / integrate_dev): one plan may ask for both at once (KIN-179)
	Decision   string // approved / rejected
}

// RecentActivity is the newest n entries of the current period, newest first.
func RecentActivity(w Window, items []Activity, n int) []Activity {
	out := make([]Activity, 0, min(len(items), n))
	for _, a := range items {
		if w.Current(a.At) {
			out = append(out, a)
		}
	}
	slices.SortStableFunc(out, func(a, b Activity) int { return b.At.Compare(a.At) })
	return out[:min(len(out), n)]
}

// The "since your last visit" summary (KIN-584) is bounded: a long absence reads no further back than MaxNewsAge, and
// each list counts at most MaxNews tasks ("50+" beyond that).
const (
	MaxNewsAge = 30 * 24 * time.Hour
	MaxNews    = 50
)

// NewsSince is the moment to read from for a visit that last looked at since, and whether it was cut to MaxNewsAge.
func NewsSince(since, now time.Time) (time.Time, bool) {
	if oldest := now.Add(-MaxNewsAge); since.Before(oldest) {
		return oldest, true
	}
	return since, false
}

// EndedTask is a task that finished or failed.
type EndedTask struct {
	TaskID, TaskTitle, ProjectID string
	At                           time.Time
}

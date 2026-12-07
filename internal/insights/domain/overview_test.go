package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/insights/domain"
)

var now = time.Date(2026, 12, 7, 15, 30, 0, 0, time.UTC)

func day(d int, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }

func TestParsePeriod(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]domain.Period{"": domain.Period7d, "7d": domain.Period7d, "30d": domain.Period30d} {
		got, err := domain.ParsePeriod(in)
		if err != nil || got != want {
			t.Errorf("ParsePeriod(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"1d", "7", "week", "30D"} {
		if _, err := domain.ParsePeriod(bad); !errors.Is(err, domain.ErrInvalidPeriod) {
			t.Errorf("ParsePeriod(%q) err = %v, want ErrInvalidPeriod", bad, err)
		}
	}
}

func TestWindowCoversWholeUTCDaysEndingToday(t *testing.T) {
	t.Parallel()
	w := domain.NewWindow(domain.Period7d, now)
	if want := day(1, 0); !w.From.Equal(want) {
		t.Errorf("From = %v, want %v", w.From, want)
	}
	if want := day(1, 0).AddDate(0, 0, -7); !w.PrevFrom.Equal(want) {
		t.Errorf("PrevFrom = %v, want %v", w.PrevFrom, want)
	}
	if want := now.AddDate(0, 0, -7); !w.PrevTo.Equal(want) {
		t.Errorf("PrevTo = %v, want %v (same elapsed time as the current period)", w.PrevTo, want)
	}
	if !w.To.Equal(now) || w.Days != 7 {
		t.Errorf("To = %v, Days = %d", w.To, w.Days)
	}
	w30 := domain.NewWindow(domain.Period30d, now.In(time.FixedZone("x", 5*3600)))
	if want := time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC); !w30.From.Equal(want) {
		t.Errorf("30d From = %v, want %v", w30.From, want)
	}
}

func TestSummarizeSplitsCurrentAndPreviousPeriods(t *testing.T) {
	t.Parallel()
	w := domain.NewWindow(domain.Period7d, now)
	f := domain.Facts{
		Completed: []time.Time{day(7, 9), day(2, 9), day(1, 0), day(1, 0).AddDate(0, 0, -1)}, // 3 current, 1 previous
		Merges: []domain.Merge{
			{TaskID: "t1", TaskCreatedAt: day(6, 10), MergedAt: day(7, 10)},                                   // 24h
			{TaskID: "t2", TaskCreatedAt: day(5, 10), MergedAt: day(5, 12)},                                   // 2h
			{TaskID: "t3", TaskCreatedAt: day(1, 0), MergedAt: day(1, 6)},                                     // 6h
			{TaskID: "t4", TaskCreatedAt: day(1, 0).AddDate(0, 0, -3), MergedAt: day(1, 0).AddDate(0, 0, -2)}, // previous: 24h
		},
		Work: []domain.Work{
			{At: day(7, 8), Duration: 90 * time.Minute},
			{At: day(7, 9), Duration: 30 * time.Minute},
			{At: day(3, 8), Duration: time.Hour},
			{At: day(1, 0).AddDate(0, 0, -1), Duration: 5 * time.Hour}, // previous period
			{At: day(1, 0).AddDate(0, 0, -8), Duration: 9 * time.Hour}, // before both: ignored
		},
	}
	s := domain.Summarize(w, f)
	if s.TasksCompleted != (domain.Trend{Current: 3, Previous: 1}) {
		t.Errorf("TasksCompleted = %+v", s.TasksCompleted)
	}
	if s.PRsMerged != (domain.Trend{Current: 3, Previous: 1}) {
		t.Errorf("PRsMerged = %+v", s.PRsMerged)
	}
	if s.AgentTime != (domain.Trend{Current: int64(3 * time.Hour), Previous: int64(5 * time.Hour)}) {
		t.Errorf("AgentTime = %+v", s.AgentTime)
	}
	if s.LeadTime.Current == nil || *s.LeadTime.Current != 6*time.Hour {
		t.Errorf("median lead time = %v, want 6h", s.LeadTime.Current)
	}
	if s.LeadTime.Previous == nil || *s.LeadTime.Previous != 24*time.Hour {
		t.Errorf("previous lead time = %v, want 24h", s.LeadTime.Previous)
	}
	if len(s.AgentTimeByDay) != 7 {
		t.Fatalf("AgentTimeByDay has %d days, want 7", len(s.AgentTimeByDay))
	}
	if first := s.AgentTimeByDay[0]; !first.Day.Equal(day(1, 0)) || first.Total != 0 {
		t.Errorf("first day = %+v", first)
	}
	if third := s.AgentTimeByDay[2]; !third.Day.Equal(day(3, 0)) || third.Total != time.Hour {
		t.Errorf("third day = %+v", third)
	}
	if last := s.AgentTimeByDay[6]; !last.Day.Equal(day(7, 0)) || last.Total != 2*time.Hour {
		t.Errorf("last day = %+v", last)
	}
}

// Review fix: today counts only up to now, so the previous period stops at the same time of day — a steady rate
// shows no change instead of a drop.
func TestSteadyRateHasNoTrend(t *testing.T) {
	t.Parallel()
	w := domain.NewWindow(domain.Period7d, now) // 15:30
	var f domain.Facts
	for d := range 14 {
		f.Completed = append(f.Completed, day(7, 12).AddDate(0, 0, -d)) // every day at noon
	}
	f.Completed = append(f.Completed, day(7, 12).AddDate(0, 0, -7).Add(5*time.Hour)) // after "now" 7 days ago
	if s := domain.Summarize(w, f); s.TasksCompleted != (domain.Trend{Current: 7, Previous: 7}) {
		t.Errorf("TasksCompleted = %+v, want 7 vs 7", s.TasksCompleted)
	}
}

func TestNegativeLeadTimesAreLeftOut(t *testing.T) {
	t.Parallel()
	s := domain.Summarize(domain.NewWindow(domain.Period7d, now), domain.Facts{Merges: []domain.Merge{
		{TaskCreatedAt: day(6, 10), MergedAt: day(6, 9)},
		{TaskCreatedAt: day(6, 10), MergedAt: day(6, 14)},
	}})
	if s.PRsMerged.Current != 2 || s.LeadTime.Current == nil || *s.LeadTime.Current != 4*time.Hour {
		t.Errorf("merged %d, lead %v; want 2 and 4h", s.PRsMerged.Current, s.LeadTime.Current)
	}
}

func TestSummarizeWithoutMergesHasNoLeadTime(t *testing.T) {
	t.Parallel()
	s := domain.Summarize(domain.NewWindow(domain.Period30d, now), domain.Facts{})
	if s.LeadTime.Current != nil || s.LeadTime.Previous != nil {
		t.Errorf("lead time = %+v, want none", s.LeadTime)
	}
	if len(s.AgentTimeByDay) != 30 {
		t.Errorf("AgentTimeByDay has %d days, want 30", len(s.AgentTimeByDay))
	}
}

func TestMedian(t *testing.T) {
	t.Parallel()
	h := time.Hour
	cases := []struct {
		in   []time.Duration
		want time.Duration
	}{
		{[]time.Duration{3 * h}, 3 * h},
		{[]time.Duration{4 * h, 1 * h, 2 * h}, 2 * h},
		{[]time.Duration{4 * h, 1 * h, 2 * h, 10 * h}, 3 * h},
	}
	for _, c := range cases {
		if got := domain.Median(c.in); got == nil || *got != c.want {
			t.Errorf("Median(%v) = %v, want %v", c.in, got, c.want)
		}
	}
	if got := domain.Median(nil); got != nil {
		t.Errorf("Median(nil) = %v, want nil", *got)
	}
}

func TestRecentActivityNewestFirstAndBounded(t *testing.T) {
	t.Parallel()
	items := []domain.Activity{
		{Kind: domain.ActivityPRMerged, At: day(3, 0), TaskID: "a"},
		{Kind: domain.ActivityTaskFailed, At: day(6, 0), TaskID: "b"},
		{Kind: domain.ActivityApprovalRequested, At: day(5, 0), TaskID: "c"},
		{Kind: domain.ActivityApprovalDecided, At: day(1, 0).AddDate(0, 0, -1), TaskID: "old"}, // before the period
	}
	got := domain.RecentActivity(domain.NewWindow(domain.Period7d, now), items, 2)
	if len(got) != 2 || got[0].TaskID != "b" || got[1].TaskID != "c" {
		t.Errorf("RecentActivity = %+v, want b, c", got)
	}
}

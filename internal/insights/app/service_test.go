package app_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/insights/app"
	"github.com/tr1gl1de/kindevai/internal/insights/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

var now = time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)

var (
	owner  = auth.Principal{UserID: "o", Login: "owner", Owner: true}
	member = auth.Principal{UserID: "m", Login: "member"}
	nobody = auth.Principal{UserID: "n", Login: "nobody"}
)

type projects map[string][]string

func (p projects) Visible(_ context.Context, pr auth.Principal) ([]string, error) {
	return p[pr.UserID], nil
}

// delivery records the projects it was asked about; every project has the same facts.
type delivery struct {
	asked [][]string
	ended []ended
	err   error
}

// ended is one read of the tasks that ended since a moment.
type ended struct {
	project, state string
	since          time.Time
	limit          int
}

// Ended answers with as many completed tasks as asked for and one failed task.
func (d *delivery) Ended(_ context.Context, ids []string, state string, since time.Time, limit int) ([]domain.EndedTask, error) {
	d.ended = append(d.ended, ended{strings.Join(ids, ","), state, since, limit})
	n := 1
	if state == "COMPLETED" {
		n = limit
	}
	return make([]domain.EndedTask, n), d.err
}

func (d *delivery) Facts(_ context.Context, ids []string, since time.Time) (domain.Facts, error) {
	d.asked = append(d.asked, ids)
	if d.err != nil {
		return domain.Facts{}, d.err
	}
	return domain.Facts{
		Completed: []time.Time{now.Add(-time.Hour), since},
		Merges: []domain.Merge{{TaskID: "t1", TaskTitle: "Add login", ProjectID: "p1", URL: "https://x/pr/4", Number: 4,
			TaskCreatedAt: now.Add(-5 * time.Hour), MergedAt: now.Add(-2 * time.Hour)}},
		Work: []domain.Work{{At: now.Add(-time.Hour), Duration: 3 * time.Hour}},
	}, nil
}

func (d *delivery) TasksByState(_ context.Context, ids []string) (map[string]int, error) {
	return map[string]int{"COMPLETED": 4, "RUNNING": 1, "CREATED": 2}, nil
}

func (d *delivery) Failures(_ context.Context, ids []string, since time.Time, limit int) ([]domain.Activity, error) {
	return []domain.Activity{{Kind: domain.ActivityTaskFailed, At: now.Add(-30 * time.Minute), TaskID: "t9"}}, nil
}

type approvals struct{}

func (approvals) Waiting(context.Context, []string) (int, error) { return 2, nil }
func (approvals) Recent(context.Context, []string, time.Time, int) ([]domain.Activity, error) {
	return []domain.Activity{{Kind: domain.ActivityApprovalRequested, At: now.Add(-3 * time.Hour), ApprovalID: "a1"}}, nil
}

type alerts struct{ platformAsked []bool }

func (a *alerts) CountActive(_ context.Context, ids []string, platform bool) (int, error) {
	a.platformAsked = append(a.platformAsked, platform)
	n := len(ids)
	if platform {
		n += 10
	}
	return n, nil
}

type runners struct{}

func (runners) Counts(context.Context) (app.RunnerCounts, error) {
	return app.RunnerCounts{Online: 2, Total: 3}, nil
}

func service(d *delivery, al *alerts) *app.Service {
	return &app.Service{
		Projects:  projects{"o": {"p1", "p2"}, "m": {"p1"}},
		Delivery:  d,
		Approvals: approvals{},
		Alerts:    al,
		Runners:   runners{},
		Now:       func() time.Time { return now },
	}
}

func TestOverviewForTheOwner(t *testing.T) {
	t.Parallel()
	d, al := &delivery{}, &alerts{}
	v, err := service(d, al).Overview(t.Context(), owner, domain.Period7d)
	if err != nil {
		t.Fatal(err)
	}
	if v.Projects != 2 || v.Runners == nil || *v.Runners != (app.RunnerCounts{Online: 2, Total: 3}) {
		t.Errorf("projects %d, runners %+v", v.Projects, v.Runners)
	}
	if v.OpenAlerts != 12 || !slices.Equal(al.platformAsked, []bool{true}) {
		t.Errorf("open alerts %d (platform asked %v), want project and platform alerts", v.OpenAlerts, al.platformAsked)
	}
	if v.ApprovalsWaiting != 2 {
		t.Errorf("approvals waiting %d", v.ApprovalsWaiting)
	}
	if v.Summary.TasksCompleted != (domain.Trend{Current: 1, Previous: 1}) || v.Summary.PRsMerged.Current != 1 {
		t.Errorf("summary %+v", v.Summary)
	}
	if v.Summary.LeadTime.Current == nil || *v.Summary.LeadTime.Current != 3*time.Hour {
		t.Errorf("lead time %v", v.Summary.LeadTime.Current)
	}
	want := []app.StateCount{{"CREATED", 2}, {"RUNNING", 1}, {"COMPLETED", 4}}
	if !slices.Equal(v.TasksByState, want) {
		t.Errorf("tasks by state %v, want %v", v.TasksByState, want)
	}
	var kinds []domain.ActivityKind
	for _, a := range v.Activity {
		kinds = append(kinds, a.Kind)
	}
	if !slices.Equal(kinds, []domain.ActivityKind{domain.ActivityTaskFailed, domain.ActivityPRMerged, domain.ActivityApprovalRequested}) {
		t.Errorf("activity %v, want newest first", kinds)
	}
}

func TestOverviewIsScopedToTheMembersProjects(t *testing.T) {
	t.Parallel()
	d, al := &delivery{}, &alerts{}
	v, err := service(d, al).Overview(t.Context(), member, domain.Period30d)
	if err != nil {
		t.Fatal(err)
	}
	if v.Runners != nil {
		t.Errorf("runners %+v shown to a member", v.Runners)
	}
	if len(d.asked) == 0 || !slices.Equal(d.asked[0], []string{"p1"}) {
		t.Errorf("delivery asked for %v, want only p1", d.asked)
	}
	if v.OpenAlerts != 1 || !slices.Equal(al.platformAsked, []bool{false}) {
		t.Errorf("open alerts %d (platform asked %v), want project alerts only", v.OpenAlerts, al.platformAsked)
	}
	if v.Window.Days != 30 || len(v.Summary.AgentTimeByDay) != 30 {
		t.Errorf("window %+v", v.Window)
	}
}

func TestOverviewWithoutProjectsIsEmptyAndReadsNothing(t *testing.T) {
	t.Parallel()
	d, al := &delivery{}, &alerts{}
	v, err := service(d, al).Overview(t.Context(), nobody, domain.Period7d)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.asked) != 0 || len(al.platformAsked) != 0 {
		t.Errorf("read delivery %v / alerts %v for a user without projects", d.asked, al.platformAsked)
	}
	if v.Projects != 0 || len(v.TasksByState) != 0 || len(v.Activity) != 0 || len(v.Summary.AgentTimeByDay) != 7 {
		t.Errorf("view %+v", v)
	}
}

func TestOverviewReportsReadErrors(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	_, err := service(&delivery{err: boom}, &alerts{}).Overview(t.Context(), member, domain.Period7d)
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want boom", err)
	}
}

func TestNewsSinceTheLastVisit(t *testing.T) {
	t.Parallel()
	d := &delivery{}
	s := service(d, &alerts{})
	since := now.Add(-2 * time.Hour)
	n, err := s.News(t.Context(), member, &since)
	if err != nil {
		t.Fatal(err)
	}
	if !n.Now.Equal(now) || n.Since == nil || !n.Since.Equal(since) || n.Clamped {
		t.Fatalf("window: %+v", n)
	}
	// Only this person's projects are read, both states since the visit, one more row than is counted.
	want := []ended{{"p1", "COMPLETED", since, domain.MaxNews + 1}, {"p1", "FAILED", since, domain.MaxNews + 1}}
	if !slices.Equal(d.ended, want) {
		t.Fatalf("read %+v, want %+v", d.ended, want)
	}
	if len(n.Finished.Tasks) != domain.MaxNews || !n.Finished.More || len(n.Failed.Tasks) != 1 || n.Failed.More {
		t.Fatalf("finished %d %v, failed %d %v", len(n.Finished.Tasks), n.Finished.More, len(n.Failed.Tasks), n.Failed.More)
	}
}

func TestNewsOfAFirstVisitReadsNothing(t *testing.T) {
	t.Parallel()
	d := &delivery{}
	n, err := service(d, &alerts{}).News(t.Context(), member, nil)
	if err != nil || n.Since != nil || !n.Now.Equal(now) || len(d.ended) != 0 {
		t.Fatalf("%+v %v read %v", n, err, d.ended)
	}
}

func TestNewsAfterALongAbsenceIsBounded(t *testing.T) {
	t.Parallel()
	d := &delivery{}
	long := now.Add(-365 * 24 * time.Hour)
	n, err := service(d, &alerts{}).News(t.Context(), member, &long)
	if err != nil || !n.Clamped || n.Since == nil || !n.Since.Equal(now.Add(-domain.MaxNewsAge)) || !d.ended[0].since.Equal(*n.Since) {
		t.Fatalf("%+v %v", n, err)
	}
}

func TestNewsWithoutProjectsReadsNothing(t *testing.T) {
	t.Parallel()
	d := &delivery{}
	since := now.Add(-time.Hour)
	n, err := service(d, &alerts{}).News(t.Context(), nobody, &since)
	if err != nil || len(d.ended) != 0 || len(n.Finished.Tasks)+len(n.Failed.Tasks) != 0 {
		t.Fatalf("%+v %v", n, err)
	}
}

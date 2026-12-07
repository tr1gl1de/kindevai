// Package app is the insights use case (KIN-158): the Overview dashboard of the projects a user may see. It only
// reads, through the other contexts' ports; it never writes.
package app

import (
	"context"
	"fmt"
	"time"

	"github.com/tr1gl1de/kindevai/internal/insights/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// MaxActivity bounds the recent activity feed.
const MaxActivity = 10

// Projects is the projects context as the dashboard needs it: the ids of the projects p may see (all for the Owner).
type Projects interface {
	Visible(ctx context.Context, p auth.Principal) ([]string, error)
}

// Delivery is the workflow context's read side: tasks, merges, agent time and failures of the given projects.
type Delivery interface {
	// Facts returns what happened in the projects since the given time.
	Facts(ctx context.Context, projectIDs []string, since time.Time) (domain.Facts, error)
	// TasksByState counts the projects' tasks by state (every state, empty ones left out).
	TasksByState(ctx context.Context, projectIDs []string) (map[string]int, error)
	// Failures lists the tasks that failed since the given time, newest first, at most limit.
	Failures(ctx context.Context, projectIDs []string, since time.Time, limit int) ([]domain.Activity, error)
}

// Approvals is the approvals context's read side.
type Approvals interface {
	Waiting(ctx context.Context, projectIDs []string) (int, error)
	// Recent lists the newest approval requests and decisions since the given time, at most limit.
	Recent(ctx context.Context, projectIDs []string, since time.Time, limit int) ([]domain.Activity, error)
}

// Alerts is the alerts context's read side: active (open or acknowledged) alerts of the projects, plus the
// platform alerts when platform is set.
type Alerts interface {
	CountActive(ctx context.Context, projectIDs []string, platform bool) (int, error)
}

// RunnerCounts are the approved runners and how many of them are online.
type RunnerCounts struct{ Online, Total int }

// Runners is the runners context's read side (Owner only).
type Runners interface {
	Counts(ctx context.Context) (RunnerCounts, error)
}

// Service builds the Overview.
type Service struct {
	Projects  Projects
	Delivery  Delivery
	Approvals Approvals
	Alerts    Alerts
	Runners   Runners
	Now       func() time.Time
}

// StateCount is the number of tasks in one state.
type StateCount struct {
	State string
	Count int
}

// View is the Overview of a period.
type View struct {
	Window           domain.Window
	Projects         int
	Summary          domain.Summary
	ApprovalsWaiting int
	OpenAlerts       int
	Runners          *RunnerCounts // nil for a user who is not the Owner
	TasksByState     []StateCount  // in the workflow's order
	Activity         []domain.Activity
}

// States is the order tasks by state are shown in: the life of a task.
var States = []string{"CREATED", "ANALYZING", "READY", "AWAITING_APPROVAL", "RUNNING", "VERIFYING", "BLOCKED",
	"COMPLETED", "FAILED", "CANCELLED"}

// Overview returns the dashboard of the projects p may see for the period.
func (s *Service) Overview(ctx context.Context, p auth.Principal, period domain.Period) (View, error) {
	w := domain.NewWindow(period, s.Now())
	ids, err := s.Projects.Visible(ctx, p)
	if err != nil {
		return View{}, fmt.Errorf("listing projects: %w", err)
	}
	v := View{Window: w, Projects: len(ids), Summary: domain.Summarize(w, domain.Facts{}), TasksByState: []StateCount{},
		Activity: []domain.Activity{}}
	if p.Owner {
		rc, err := s.Runners.Counts(ctx)
		if err != nil {
			return View{}, fmt.Errorf("counting runners: %w", err)
		}
		v.Runners = &rc
		// Platform alerts (runners, Control Plane storage) are the Owner's even without a project.
		if v.OpenAlerts, err = s.Alerts.CountActive(ctx, ids, true); err != nil {
			return View{}, fmt.Errorf("counting alerts: %w", err)
		}
	}
	if len(ids) == 0 {
		return v, nil
	}
	if !p.Owner {
		if v.OpenAlerts, err = s.Alerts.CountActive(ctx, ids, false); err != nil {
			return View{}, fmt.Errorf("counting alerts: %w", err)
		}
	}
	facts, err := s.Delivery.Facts(ctx, ids, w.PrevFrom)
	if err != nil {
		return View{}, fmt.Errorf("reading delivery: %w", err)
	}
	v.Summary = domain.Summarize(w, facts)
	byState, err := s.Delivery.TasksByState(ctx, ids)
	if err != nil {
		return View{}, fmt.Errorf("counting tasks: %w", err)
	}
	for _, st := range States {
		if n := byState[st]; n > 0 {
			v.TasksByState = append(v.TasksByState, StateCount{State: st, Count: n})
		}
	}
	if v.ApprovalsWaiting, err = s.Approvals.Waiting(ctx, ids); err != nil {
		return View{}, fmt.Errorf("counting approvals: %w", err)
	}
	failures, err := s.Delivery.Failures(ctx, ids, w.From, MaxActivity)
	if err != nil {
		return View{}, fmt.Errorf("listing failures: %w", err)
	}
	approvals, err := s.Approvals.Recent(ctx, ids, w.From, MaxActivity)
	if err != nil {
		return View{}, fmt.Errorf("listing approvals: %w", err)
	}
	items := append(failures, approvals...)
	for _, m := range facts.Merges {
		items = append(items, domain.Activity{Kind: domain.ActivityPRMerged, At: m.MergedAt, ProjectID: m.ProjectID,
			TaskID: m.TaskID, TaskTitle: m.TaskTitle, URL: m.URL, Number: m.Number, Repository: m.Repository})
	}
	v.Activity = domain.RecentActivity(w, items, MaxActivity)
	return v, nil
}

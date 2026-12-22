package main

import (
	"context"
	"log/slog"
	"time"

	alertsdb "github.com/tr1gl1de/kindevai/internal/alerts/adapters/sqlite"
	approvalsdb "github.com/tr1gl1de/kindevai/internal/approvals/adapters/sqlite"
	approvals "github.com/tr1gl1de/kindevai/internal/approvals/domain"
	insightshttp "github.com/tr1gl1de/kindevai/internal/insights/adapters/httpapi"
	insightsapp "github.com/tr1gl1de/kindevai/internal/insights/app"
	insights "github.com/tr1gl1de/kindevai/internal/insights/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	"github.com/tr1gl1de/kindevai/internal/server"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
)

// newInsights wires the Overview dashboard (KIN-158): GET /api/overview reads the workflow, approvals, alerts and
// runners contexts for the projects the caller may see. now is the dashboard's clock (demoClockFor).
func newInsights(inst *bootstrap.Installation, tel *runnersapp.Telemetry, logger *slog.Logger, now func() time.Time) server.Module {
	svc := &insightsapp.Service{
		Projects:  insightProjects{&projectsapp.Service{Repo: projectsdb.New(inst.DB)}},
		Delivery:  insightDelivery{workflowdb.New(inst.DB)},
		Approvals: insightApprovals{approvalsdb.New(inst.DB)},
		Alerts:    alertsdb.New(inst.DB),
		Runners:   insightRunners{repo: runnersdb.New(inst.DB), tel: tel},
		Now:       now,
	}
	return &insightshttp.Handler{Service: svc, Logger: logger}
}

type insightProjects struct{ svc *projectsapp.Service }

func (c insightProjects) Visible(ctx context.Context, p auth.Principal) ([]string, error) {
	ps, err := c.svc.List(ctx, projects.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner})
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ps))
	for _, v := range ps {
		out = append(out, v.Project.ID)
	}
	return out, nil
}

type insightDelivery struct{ repo *workflowdb.Repository }

func (c insightDelivery) Facts(ctx context.Context, ids []string, since time.Time) (insights.Facts, error) {
	d, err := c.repo.Delivery(ctx, ids, since)
	if err != nil {
		return insights.Facts{}, err
	}
	f := insights.Facts{Completed: d.Completed}
	for _, m := range d.Merges {
		f.Merges = append(f.Merges, insights.Merge{TaskID: m.TaskID, TaskTitle: m.TaskTitle, ProjectID: m.ProjectID,
			Repository: m.Repository, URL: m.URL, Number: m.Number, TaskCreatedAt: m.TaskCreatedAt, MergedAt: m.MergedAt})
	}
	for _, w := range d.Work {
		f.Work = append(f.Work, insights.Work{At: w.At, Duration: w.Duration})
	}
	return f, nil
}

func (c insightDelivery) TasksByState(ctx context.Context, ids []string) (map[string]int, error) {
	return c.repo.TasksByState(ctx, ids)
}

func (c insightDelivery) Failures(ctx context.Context, ids []string, since time.Time, limit int) ([]insights.Activity, error) {
	fs, err := c.repo.FailedSince(ctx, ids, since, limit)
	if err != nil {
		return nil, err
	}
	out := make([]insights.Activity, 0, len(fs))
	for _, f := range fs {
		out = append(out, insights.Activity{Kind: insights.ActivityTaskFailed, At: f.At, ProjectID: f.ProjectID,
			TaskID: f.TaskID, TaskTitle: f.TaskTitle})
	}
	return out, nil
}

func (c insightDelivery) Ended(ctx context.Context, ids []string, state string, since time.Time, limit int) ([]insights.EndedTask, error) {
	ts, err := c.repo.EndedSince(ctx, ids, state, since, limit)
	if err != nil {
		return nil, err
	}
	out := make([]insights.EndedTask, 0, len(ts))
	for _, t := range ts {
		out = append(out, insights.EndedTask{TaskID: t.TaskID, TaskTitle: t.TaskTitle, ProjectID: t.ProjectID, At: t.At})
	}
	return out, nil
}

type insightApprovals struct{ repo *approvalsdb.Repository }

func (c insightApprovals) Waiting(ctx context.Context, ids []string) (int, error) {
	return c.repo.CountPending(ctx, ids)
}

func (c insightApprovals) Recent(ctx context.Context, ids []string, since time.Time, limit int) ([]insights.Activity, error) {
	as, err := c.repo.RecentActivity(ctx, ids, since, limit)
	if err != nil {
		return nil, err
	}
	out := make([]insights.Activity, 0, len(as))
	for _, a := range as {
		x := insights.Activity{ProjectID: a.ProjectID, TaskID: a.TaskID, TaskTitle: a.TaskTitle, ApprovalID: a.ID,
			Scope: string(a.Scope)}
		switch {
		case a.State == approvals.StatePending:
			x.Kind, x.At = insights.ActivityApprovalRequested, a.RequestedAt
		case (a.State == approvals.StateApproved || a.State == approvals.StateRejected) && a.DecidedAt != nil:
			x.Kind, x.At, x.Decision = insights.ActivityApprovalDecided, *a.DecidedAt, string(a.State)
		default: // superseded (the repository leaves them out)
			continue
		}
		out = append(out, x)
	}
	return out, nil
}

type insightRunners struct {
	repo *runnersdb.Repository
	tel  *runnersapp.Telemetry
}

// Counts: approved runners, and those of them online now (as the runner list shows them).
func (c insightRunners) Counts(ctx context.Context) (insightsapp.RunnerCounts, error) {
	rs, err := c.repo.Runners(ctx)
	if err != nil {
		return insightsapp.RunnerCounts{}, err
	}
	presence, err := c.tel.Presence(ctx)
	if err != nil {
		return insightsapp.RunnerCounts{}, err
	}
	var out insightsapp.RunnerCounts
	for _, r := range rs {
		if r.Status != runners.StatusApproved {
			continue
		}
		out.Total++
		if presence[r.ID].Availability == runners.AvailabilityOnline {
			out.Online++
		}
	}
	return out, nil
}

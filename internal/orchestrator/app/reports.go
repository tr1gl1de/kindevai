package app

import (
	"context"
	"errors"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// Reports in the chat (KIN-704): a message about a report shows how the report stands now, and a report can be stopped
// from the chat it was asked in.

// Reports are the projects' reports (KIN-701). Both answer domain.ErrNotFound for a report that is not there or not the
// person's to see.
type Reports interface {
	Report(ctx context.Context, p auth.Principal, id string) (domain.ReportStatus, error)
	// Stop ends a queued or running report; domain.ErrReportOver when it has ended.
	Stop(ctx context.Context, p auth.Principal, id string) error
}

// withReports adds to the messages about reports how those stand. Call it after withhold, which takes the report away
// from whoever may no longer see its project. A report that cannot be read never keeps the chat from being shown.
func (s *Service) withReports(ctx context.Context, p auth.Principal, list []domain.Message) {
	if s.Reports == nil {
		return
	}
	seen := map[string]*domain.ReportStatus{} // nil: not there any more, or not known
	for i := range list {
		ref := list[i].Notice.Params.Report
		if ref == nil {
			continue
		}
		st, known := seen[ref.ID]
		if !known {
			got, err := s.Reports.Report(ctx, p, ref.ID)
			if err == nil {
				st = &got
			} else if !errors.Is(err, domain.ErrNotFound) && s.Logger != nil {
				s.Logger.Warn("how a report stands is not known", "report", ref.ID, "err", err)
			}
			seen[ref.ID] = st
		}
		list[i].Report = st
	}
}

// StopReport ends a report of a project the chat covers. domain.ErrNotFound: no such report for p here;
// domain.ErrReportOver: it has ended.
func (s *Service) StopReport(ctx context.Context, p auth.Principal, chat, id string) (domain.ReportStatus, error) {
	refs, err := s.reach(ctx, p, chat)
	if err != nil {
		return domain.ReportStatus{}, err
	}
	if s.Reports == nil {
		return domain.ReportStatus{}, domain.ErrNotFound
	}
	st, err := s.Reports.Report(ctx, p, id)
	if err != nil {
		return domain.ReportStatus{}, err
	}
	if !within([]string{st.ProjectID}, refs) {
		return domain.ReportStatus{}, domain.ErrNotFound
	}
	if err := s.Reports.Stop(ctx, p, id); err != nil {
		return domain.ReportStatus{}, err
	}
	return s.Reports.Report(ctx, p, id)
}

// ownReport lets a report start without a card when the author's own words plainly ask for it, and makes it theirs: the
// brief is their message, never the model's text. An external agent's request counts too (KIN-702 holds only what
// changes something). allow counts it against the chat's hourly limit.
func ownReport(a *domain.Action, words string, gate *domain.Gate, allow func() bool) bool {
	title, ok := domain.ReportAsked(words, a.Title)
	title, brief := cleanTitle(title), domain.ReportBrief(words)
	if !ok || title == "" || brief == "" || a.Choice || !gate.AllowReport() || !allow() {
		return false
	}
	a.Title, a.Text = title, brief
	return true
}

// allowReport counts one report that starts on its own against the chat's hourly limit.
func (st *projectState) allowReport(now time.Time) bool {
	next, ok := hourly(st.reportsAt, now, domain.MaxReportsPerHour)
	st.reportsAt = next
	return ok
}

// hourly adds now to the times of the last hour unless there are limit of them. It returns a new list: the committed
// state shares the old one with a draft.
func hourly(at []time.Time, now time.Time, limit int) ([]time.Time, bool) {
	var kept []time.Time
	for _, t := range at {
		if now.Sub(t) < time.Hour {
			kept = append(kept, t)
		}
	}
	if len(kept) >= limit {
		return kept, false
	}
	return append(kept, now), true
}

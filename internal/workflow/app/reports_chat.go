package app

import (
	"context"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// ReportPoster tells the chat that asked for a report (KIN-704) that it was queued, is done or failed: r.State says
// which. Contract: the adapter finds the chat by r.RequestKey, writes with the transaction in ctx and posts once per
// report, state and version. Title and Reason are untrusted. The post is best effort: an error is logged and never stops
// the report.
type ReportPoster interface {
	PostReport(ctx context.Context, r domain.Report, files []domain.Artifact) error
}

func (s *Service) postReport(ctx context.Context, r domain.Report) {
	if s.ReportChat == nil || r.RequestKey == "" {
		return
	}
	var files []domain.Artifact
	var err error
	if !r.State.Active() && r.Fence > 0 {
		files, err = s.Artifacts.AttemptArtifacts(ctx, r.StepID(), r.Fence)
	}
	if err == nil {
		err = s.ReportChat.PostReport(ctx, r, files)
	}
	if err != nil && s.Logger != nil {
		s.Logger.Warn("project chat not told of a report", "report", r.ID, "state", string(r.State), "err", err)
	}
}

// ReportStatus is Report without its files: how it stands and, while it is queued, why it waits.
func (s *Service) ReportStatus(ctx context.Context, p auth.Principal, id string) (domain.Report, domain.ReportWait, error) {
	if err := s.reportsOn(); err != nil {
		return domain.Report{}, "", err
	}
	r, err := s.Reports.Report(ctx, id)
	if err != nil {
		return domain.Report{}, "", err
	}
	if err := s.mayReadProjectFiles(ctx, p, r.ProjectID); err != nil {
		return domain.Report{}, "", err
	}
	if r.State != domain.ReportQueued {
		return r, "", nil
	}
	_, _, wait, err := s.routeReport(ctx, r.ProjectID)
	return r, wait, err
}

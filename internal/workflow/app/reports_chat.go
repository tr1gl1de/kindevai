package app

import (
	"context"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// ReportPoster tells the chat that asked for a report (KIN-704) that it was queued, is done or failed: r.State says
// which. Contract: the adapter finds the chat by r.RequestKey, writes with the transaction in ctx and posts once per
// report, state and version, however often it is asked. Title and Reason are untrusted.
type ReportPoster interface {
	PostReport(ctx context.Context, r domain.Report, files []domain.Artifact) error
}

// reportPostWindow is how long after its end a report is still told to the chat.
const reportPostWindow = 24 * time.Hour

// ReportChat tells chats of their reports. It remembers the ended reports whose chat could not be told, in memory only:
// the first pass of a process tells the chats of every report that ended within the window, and what they know already is
// not posted twice.
type ReportChat struct {
	Poster ReportPoster

	mu     sync.Mutex
	swept  bool
	failed map[string]bool
}

func (p *ReportChat) fail(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failed == nil {
		p.failed = map[string]bool{}
	}
	p.failed[id] = true
}

// postReport tells the chat in the transaction that changed the report. A failure never stops the change, or a report
// whose chat cannot be told would hold its place for good; an ended one is told by a later pass (retryReportPosts).
func (s *Service) postReport(ctx context.Context, r domain.Report) {
	if s.ReportChat == nil || r.RequestKey == "" {
		return
	}
	if err := s.tellReport(ctx, r); err != nil {
		if !r.State.Active() {
			s.ReportChat.fail(r.ID)
		}
		s.warnReport("project chat not told of a report", r, err)
	}
}

func (s *Service) tellReport(ctx context.Context, r domain.Report) error {
	var files []domain.Artifact
	if !r.State.Active() {
		v, err := s.reportView(ctx, r)
		if err != nil {
			return err
		}
		files = v.Files
	}
	return s.ReportChat.Poster.PostReport(ctx, r, files)
}

func (s *Service) warnReport(msg string, r domain.Report, err error) {
	if s.Logger != nil {
		s.Logger.Warn(msg, "report", r.ID, "state", string(r.State), "err", err)
	}
}

// retryReportPosts is the scheduler's pass over the ended reports whose chats may not know it.
func (s *Service) retryReportPosts(ctx context.Context) error {
	if s.ReportChat == nil || s.reportsOn() != nil {
		return nil
	}
	p := s.ReportChat
	p.mu.Lock()
	swept, before := p.swept, p.failed
	p.swept, p.failed = true, nil // before the read: what fails from here on is kept for the next pass
	p.mu.Unlock()
	if swept && len(before) == 0 {
		return nil
	}
	ended, err := s.Reports.AskedReportsEnded(ctx, s.now().Add(-reportPostWindow), maxReportsPerPass)
	if err != nil {
		p.mu.Lock()
		p.swept = swept
		p.mu.Unlock()
		for id := range before {
			p.fail(id)
		}
		return err
	}
	// Those that left the window are given up.
	for _, r := range ended {
		if swept && !before[r.ID] {
			continue
		}
		if err := s.Tx.InTx(ctx, func(ctx context.Context) error { return s.tellReport(ctx, r) }); err != nil {
			p.fail(r.ID)
			s.warnReport("project chat still not told of a report", r, err)
		}
	}
	return nil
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
	if err != nil { // the state is known, only the reason of the wait is not
		s.warnReport("why a report waits is not known", r, err)
		return r, "", nil
	}
	return r, wait, nil
}

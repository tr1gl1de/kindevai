package app

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/plaintext"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Reports (KIN-701): a report is asked for, waits in the database for a runner and runs there as a chat turn does,
// read-only, in the scheduler's last pass: one run for each repository of the project, one after another (KIN-707, the
// parts). Its documents are kept with it while it runs (save_document) and become the
// project's files (KIN-699) in the transaction that ends it. Everything a runner sends is taken only while the report is
// RUNNING under the fencing token of its assignment, so nothing of a stopped or repeated run arrives late.

// ReportRepository stores reports and what their runs saved so far.
type ReportRepository interface {
	// CreateReport inserts a report at version 1; domain.ErrConflict for a request key the project has already.
	CreateReport(ctx context.Context, r *domain.Report) error
	Report(ctx context.Context, id string) (domain.Report, error)
	ReportByRequestKey(ctx context.Context, projectID, key string) (domain.Report, error)
	// SaveReport stores a changed report; domain.ErrConflict when it changed since it was read.
	SaveReport(ctx context.Context, r *domain.Report) error
	// ProjectReports returns the project's newest limit reports, newest first.
	ProjectReports(ctx context.Context, projectID string, limit int) ([]domain.Report, error)
	// ActiveReports returns at most limit queued or running reports of every project, the longest waiting first.
	ActiveReports(ctx context.Context, limit int) ([]domain.Report, error)
	// RunningReports counts the running reports per runner.
	RunningReports(ctx context.Context) (map[string]int, error)
	ReportDocuments(ctx context.Context, reportID string) ([]domain.ReportDocument, error)
	PutReportDocument(ctx context.Context, reportID string, d domain.ReportDocument) error
	DeleteReportDocuments(ctx context.Context, reportID string) error
	DeletePartDocuments(ctx context.Context, reportID, repository string) error
	// AskedReportsEnded returns the reports with a request key that were done or failed since then, the newest limit.
	AskedReportsEnded(ctx context.Context, since time.Time, limit int) ([]domain.Report, error)
}

// Audit event kinds of reports.
const (
	KindReportCreated  = "report.created"
	KindReportRetried  = "report.retried"
	KindReportStopped  = "report.stopped"
	KindReportFinished = "report.finished"
	KindReportFailed   = "report.failed"
)

const (
	reportStepKey     = "report"
	maxReportsPerPass = 200
	maxReportList     = 50
	// reportWorkspaceFailure starts a runner's reason when it could not prepare the checkout.
	reportWorkspaceFailure = "workspace: "
)

// ErrReportsUnavailable: reports are not configured in this process.
var ErrReportsUnavailable = errors.New("workflow: reports not configured")

// NewReport is a report asked for. RequestKey makes asking again answer with the first one.
type NewReport struct{ ProjectID, Title, Brief, RequestKey string }

// ReportView is a report with its files and, while it is queued, why it waits ("": it starts in a moment).
type ReportView struct {
	domain.Report
	Wait  domain.ReportWait
	Files []domain.Artifact
}

func (s *Service) reportsOn() error {
	if s.Reports == nil || s.Discussion == nil {
		return ErrReportsUnavailable
	}
	return s.artifactsOn()
}

// CreateReport queues a report. Who may use the project's chat asks for one; for others the project does not exist
// (domain.ErrNotFound). replayed: RequestKey had made this report already.
func (s *Service) CreateReport(ctx context.Context, p auth.Principal, n NewReport) (r domain.Report, replayed bool, err error) {
	if err := s.reportsOn(); err != nil {
		return r, false, err
	}
	if n.RequestKey != "" {
		if err := validRequestKey(n.RequestKey); err != nil {
			return r, false, err
		}
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.mayReadProjectFiles(ctx, p, n.ProjectID); err != nil {
			return err
		}
		if n.RequestKey != "" {
			old, err := s.Reports.ReportByRequestKey(ctx, n.ProjectID, n.RequestKey)
			if err == nil {
				r, replayed = old, true
				return nil
			}
			if !errors.Is(err, domain.ErrNotFound) {
				return err
			}
		}
		if r, err = domain.NewReport(s.NewID(), n.ProjectID, p.UserID, n.Title, n.Brief, n.RequestKey, s.now()); err != nil {
			return err
		}
		repos, err := s.repositories(ctx, n.ProjectID)
		if err != nil {
			return err
		}
		if len(repos) == 0 {
			return &domain.ValidationError{Field: "repository", Code: "required"}
		}
		if err := s.reportFits(ctx, n.ProjectID); err != nil {
			return err
		}
		if err := s.Reports.CreateReport(ctx, &r); err != nil {
			return err
		}
		s.postReport(ctx, r)
		return s.reportAudit(ctx, auditapp.UserActor(p), r, KindReportCreated, nil)
	})
	if err != nil {
		return domain.Report{}, false, err
	}
	return r, replayed, nil
}

// reportFits refuses one more active report of the project (*domain.LimitError).
func (s *Service) reportFits(ctx context.Context, projectID string) error {
	active, err := s.Reports.ActiveReports(ctx, maxReportsPerPass)
	if err != nil {
		return err
	}
	n := 0
	for _, r := range active {
		if r.ProjectID == projectID {
			n++
		}
	}
	if n >= domain.MaxActiveReports || len(active) >= maxReportsPerPass {
		return &domain.LimitError{Code: domain.LimitActiveReports, Limit: domain.MaxActiveReports}
	}
	return nil
}

// changeReport applies fn to a report p may change.
func (s *Service) changeReport(ctx context.Context, p auth.Principal, id string, fn func(ctx context.Context, r *domain.Report) error) (domain.Report, error) {
	var out domain.Report
	if err := s.reportsOn(); err != nil {
		return out, err
	}
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		r, err := s.Reports.Report(ctx, id)
		if err != nil {
			return err
		}
		if err := s.mayReadProjectFiles(ctx, p, r.ProjectID); err != nil {
			return err
		}
		if err := fn(ctx, &r); err != nil {
			return err
		}
		out = r
		return nil
	})
	return out, err
}

// StopReport ends a queued or running report and its CLI. What the run saved is dropped, what it still sends is stale.
// A report that has ended is domain.ErrInvalidTransition.
func (s *Service) StopReport(ctx context.Context, p auth.Principal, id string) (domain.Report, error) {
	return s.changeReport(ctx, p, id, func(ctx context.Context, r *domain.Report) error {
		was := *r
		if err := r.Stop(s.now()); err != nil {
			return err
		}
		if err := s.endReport(ctx, r); err != nil {
			return err
		}
		if err := s.reportAudit(ctx, auditapp.UserActor(p), *r, KindReportStopped, nil); err != nil {
			return err
		}
		return s.cancelReportRun(ctx, was)
	})
}

// RetryReport queues a failed or stopped report again; a new run writes it from the start.
func (s *Service) RetryReport(ctx context.Context, p auth.Principal, id string) (domain.Report, error) {
	return s.changeReport(ctx, p, id, func(ctx context.Context, r *domain.Report) error {
		if err := r.Retry(s.now()); err != nil {
			return err
		}
		if err := s.reportFits(ctx, r.ProjectID); err != nil {
			return err
		}
		if err := s.Reports.SaveReport(ctx, r); err != nil {
			return err
		}
		return s.reportAudit(ctx, auditapp.UserActor(p), *r, KindReportRetried, nil)
	})
}

// Report returns a report with its files.
func (s *Service) Report(ctx context.Context, p auth.Principal, id string) (ReportView, error) {
	if err := s.reportsOn(); err != nil {
		return ReportView{}, err
	}
	r, err := s.Reports.Report(ctx, id)
	if err != nil {
		return ReportView{}, err
	}
	if err := s.mayReadProjectFiles(ctx, p, r.ProjectID); err != nil {
		return ReportView{}, err
	}
	return s.reportView(ctx, r)
}

// ProjectReports lists the project's newest reports, newest first.
func (s *Service) ProjectReports(ctx context.Context, p auth.Principal, projectID string) ([]ReportView, error) {
	if err := s.reportsOn(); err != nil {
		return nil, err
	}
	if err := s.mayReadProjectFiles(ctx, p, projectID); err != nil {
		return nil, err
	}
	rs, err := s.Reports.ProjectReports(ctx, projectID, maxReportList)
	if err != nil {
		return nil, err
	}
	out := make([]ReportView, 0, len(rs))
	for _, r := range rs {
		v, err := s.reportView(ctx, r)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (s *Service) reportView(ctx context.Context, r domain.Report) (ReportView, error) {
	v := ReportView{Report: r}
	var err error
	switch {
	case r.State == domain.ReportQueued:
		_, _, v.Wait, err = s.routeReport(ctx, r.ProjectID)
	case r.Fence > 0:
		v.Files, err = s.Artifacts.AttemptArtifacts(ctx, r.StepID(), r.Fence)
	}
	return v, err
}

// heldSlots counts what each runner holds of its parallel limit: the steps, and the running reports.
func (s *Service) heldSlots(ctx context.Context) (map[string]int, error) {
	held, err := s.Repo.HeldSteps(ctx)
	if err != nil || s.Reports == nil {
		return held, err
	}
	running, err := s.Reports.RunningReports(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(held)+len(running))
	for id, n := range held {
		out[id] = n
	}
	for id, n := range running {
		out[id] += n
	}
	return out, nil
}

// routeReport picks the runner and CLI of a report: the chat's CLI chain, without the CLIs that cannot read files in a
// read-only run, over the project's online runners that run chat turns. wait says why there is none.
func (s *Service) routeReport(ctx context.Context, projectID string) (Candidate, domain.AgentChoice, domain.ReportWait, error) {
	none := func(w domain.ChatWait) (Candidate, domain.AgentChoice, domain.ReportWait, error) {
		return Candidate{}, domain.AgentChoice{}, domain.ReportWait(w), nil
	}
	if s.Runners == nil {
		return none(domain.ChatWaitNoRunner)
	}
	if s.Agents == nil {
		return none(domain.ChatWaitNoAgent)
	}
	route, err := s.Agents.Route(ctx, projectID, RoleTaskChat, "")
	if err != nil {
		return Candidate{}, domain.AgentChoice{}, "", fmt.Errorf("routing a report: %w", err)
	}
	if len(route.Chain) == 0 {
		return none(domain.ChatWaitNoAgent)
	}
	chain := slices.DeleteFunc(slices.Clone(route.Chain), func(c domain.AgentChoice) bool { return !domain.ReadsInChat(c.Agent) })
	if len(chain) == 0 {
		return Candidate{}, domain.AgentChoice{}, domain.ReportWaitNoReader, nil
	}
	all, err := s.Runners.Candidates(ctx, projectID)
	if err != nil {
		return Candidate{}, domain.AgentChoice{}, "", fmt.Errorf("runners of project %s: %w", projectID, err)
	}
	cands := chatCandidates(all)
	if len(cands) == 0 {
		return none(domain.ChatWaitNoRunner)
	}
	held, err := s.chatHeld(ctx)
	if err != nil {
		return Candidate{}, domain.AgentChoice{}, "", err
	}
	c, choice, why, ok := domain.PickRoute(cands, nil, held, chain, route.Cooling, route.NearLimit)
	if !ok {
		return none(domain.ChatWaitFor(len(cands), true, why))
	}
	return c, choice, "", nil
}

// scheduleReports is the scheduler's report pass: it gives up overdue reports and hands queued ones to runners.
func (s *Service) scheduleReports(ctx context.Context) error {
	if s.reportsOn() != nil || s.Dispatcher == nil {
		return nil
	}
	active, err := s.Reports.ActiveReports(ctx, maxReportsPerPass)
	if err != nil {
		return err
	}
	var errs []error
	for _, r := range active {
		if err := s.scheduleReport(ctx, r.ID); err != nil && !errors.Is(err, domain.ErrConflict) {
			errs = append(errs, fmt.Errorf("report %s: %w", r.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (s *Service) scheduleReport(ctx context.Context, id string) error {
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		r, err := s.Reports.Report(ctx, id)
		if err != nil {
			return err
		}
		lim, err := s.Discussion.DiscussionLimits(ctx)
		if err != nil {
			return err
		}
		now := s.now()
		switch {
		case r.Overdue(now):
			was := r
			if err := s.failPart(ctx, &r, domain.ReportErrTimeout, "the run did not end in time", true, now); err != nil {
				return err
			}
			return s.cancelReportRun(ctx, was)
		case r.State != domain.ReportQueued:
			return nil
		}
		repos, err := s.repositories(ctx, r.ProjectID)
		if err != nil {
			return err
		}
		if len(repos) == 0 {
			return s.failRest(ctx, &r, domain.ReportErrRepository, "the project has no repository any more", now)
		}
		r.Plan(repos)
		repo := r.Part().Repository
		if !slices.ContainsFunc(repos, func(o domain.RepositoryInfo) bool { return o.Name == repo }) {
			return s.failPart(ctx, &r, domain.ReportErrRepository, "the repository is not in the project any more", false, now)
		}
		timeout, tokens, used := r.Share(lim.ReportTimeout, lim.ReportTokens)
		switch used {
		case domain.ReportErrTimeout:
			return s.failRest(ctx, &r, used, "the report used up its "+lim.ReportTimeout.String(), now)
		case domain.ReportErrBudget:
			return s.failRest(ctx, &r, used, "the report used up its "+strconv.Itoa(lim.ReportTokens)+" tokens", now)
		}
		cand, choice, wait, err := s.routeReport(ctx, r.ProjectID)
		if err != nil {
			return err
		}
		if wait == "" {
			return s.startReport(ctx, r, repos, cand, choice, timeout, tokens, now)
		}
		if r.Expired(now, lim.ChatQueueTimeout) {
			return s.failRest(ctx, &r, domain.ReportErrNotTaken, "no runner took the report within "+lim.ChatQueueTimeout.String()+
				" ("+reportWaitWords(wait)+")", now)
		}
		return nil
	})
}

// startReport hands a queued report to the runner: its next part, within that part's share of the limits.
func (s *Service) startReport(ctx context.Context, r domain.Report, repos []domain.RepositoryInfo, cand Candidate, choice domain.AgentChoice,
	timeout time.Duration, tokens int64, now time.Time) error {
	if err := r.Start(cand.ID, choice.Agent, choice.Model, timeout, now); err != nil {
		return err
	}
	if err := s.Reports.SaveReport(ctx, &r); err != nil {
		return err
	}
	repo := r.Part().Repository
	// What an earlier run left is not this one's. Of a report from before the parts it is kept under no repository.
	for _, of := range []string{repo, ""} {
		if err := s.Reports.DeletePartDocuments(ctx, r.ID, of); err != nil {
			return err
		}
	}
	shown := r
	shown.Title, shown.Brief = redact.Text(r.Title), redact.Lines(r.Brief)
	return s.Dispatcher.Assign(ctx, cand.ID, Assignment{StepID: r.StepID(), StepKey: reportStepKey, Fence: r.Fence,
		ExecutionID: r.StepID(), ProjectID: r.ProjectID, Report: true, Repository: repo, Agent: choice.Agent, Model: choice.Model,
		Role: RoleChat, Prompt: domain.ReportPrompt(shown, repos, repo), Timeout: timeout, MaxTokens: tokens})
}

func reportWaitWords(w domain.ReportWait) string {
	if w == domain.ReportWaitNoReader {
		return "no enabled AI CLI reads files in a read-only run"
	}
	return chatWaitWords(domain.ChatWait(w))
}

// endReport saves the report and drops what its runs saved so far.
func (s *Service) endReport(ctx context.Context, r *domain.Report) error {
	if err := s.Reports.SaveReport(ctx, r); err != nil {
		return err
	}
	return s.Reports.DeleteReportDocuments(ctx, r.ID)
}

// failPart ends the current part without a result; the report goes on with the next one or ends. keep: the documents the run
// had saved still become files. The caller stops a process that may still be there (cancelReportRun).
func (s *Service) failPart(ctx context.Context, r *domain.Report, code domain.ReportError, why string, keep bool, now time.Time) error {
	if p := r.Part(); p != nil && !keep {
		if err := s.Reports.DeletePartDocuments(ctx, r.ID, p.Repository); err != nil {
			return err
		}
	}
	more, err := r.EndPart(code, redact.Lines(why), now)
	if err != nil {
		return err
	}
	if more {
		return s.Reports.SaveReport(ctx, r)
	}
	return s.closeReport(ctx, r, false, now)
}

// failRest ends a report that starts no run any more: every part that has not ended fails.
func (s *Service) failRest(ctx context.Context, r *domain.Report, code domain.ReportError, why string, now time.Time) error {
	if len(r.Parts) == 0 {
		return s.failStored(ctx, r, code, why, 0, now)
	}
	for more := true; more; {
		var err error
		if more, err = r.EndPart(code, redact.Lines(why), now); err != nil {
			return err
		}
	}
	return s.closeReport(ctx, r, false, now)
}

// closeReport ends a report whose parts have ended, with what they saved as its files. resend: the runner sends its event
// again when they cannot be written; otherwise the report ends all the same, or it would hold its place for good.
func (s *Service) closeReport(ctx context.Context, r *domain.Report, resend bool, now time.Time) error {
	docs, err := s.reportDocuments(ctx, r.ID)
	if err != nil {
		return err
	}
	files, err := reportFiles(*r, docs)
	if err != nil {
		return err
	}
	code, why := r.Outcome()
	n, err := s.storeReport(ctx, *r, files)
	if err != nil {
		var refused *domain.ArtifactError
		known := errors.As(err, &refused)
		if resend && !known || known && refused.Code == domain.ArtifactUploadBusy { // busy passes with those uploads
			return err
		}
		lost := "its files could not be stored"
		if known {
			lost = refused.Error()
		} else if s.Logger != nil {
			s.Logger.Error("storing a report's files", "report", r.ID, "err", err)
		}
		if why != "" {
			lost = why + "; " + lost
		}
		return s.failStored(ctx, r, domain.ReportErrStorage, lost, n, now)
	}
	if code != "" {
		return s.failStored(ctx, r, code, why, n, now)
	}
	if err := r.Finish(now); err != nil {
		return err
	}
	if err := s.endReport(ctx, r); err != nil {
		return err
	}
	s.postReport(ctx, *r)
	return s.reportAudit(ctx, auditapp.System(), *r, KindReportFinished, reportDetails(*r, n))
}

// reportFile is a file a report ends in.
type reportFile struct {
	name string
	data []byte
}

// reportFiles are the documents themselves for one repository. For several they are an archive with a directory for each and
// a table of contents, which is a file of its own too, so that it can be read without unpacking; none when nothing was saved.
func reportFiles(r domain.Report, docs []domain.ReportDocument) ([]reportFile, error) {
	var out []reportFile
	if len(r.Parts) < 2 {
		for _, d := range docs {
			out = append(out, reportFile{d.Name, []byte(d.Content)})
		}
		return out, nil
	}
	if len(docs) == 0 {
		return nil, nil
	}
	r.Title = redact.Text(r.Title)
	stem := domain.ReportFileStem(r.Title)
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	add := func(name, content string) error {
		w, err := z.Create(name)
		if err == nil {
			_, err = io.WriteString(w, content)
		}
		return err
	}
	err := add("index.md", domain.ReportIndex(r, docs, ""))
	for _, d := range docs {
		if err == nil {
			err = add(domain.ReportDocumentPath(d), d.Content)
		}
	}
	if err == nil {
		err = z.Close()
	}
	if err != nil {
		return nil, fmt.Errorf("packing report %s: %w", r.ID, err)
	}
	return []reportFile{{stem + ".zip", buf.Bytes()}, {stem + ".md", []byte(domain.ReportIndex(r, docs, stem+".zip"))}}, nil
}

// failStored ends a report as failed, with files of it stored.
func (s *Service) failStored(ctx context.Context, r *domain.Report, code domain.ReportError, why string, files int, now time.Time) error {
	if err := r.Fail(code, redact.Lines(why), now); err != nil {
		return err
	}
	if err := s.endReport(ctx, r); err != nil {
		return err
	}
	s.postReport(ctx, *r)
	d := reportDetails(*r, files)
	d["error"], d["reason"] = string(r.Error), r.Reason
	return s.reportAudit(ctx, auditapp.System(), *r, KindReportFailed, d)
}

// cancelReportRun tells the runner to stop the process of a run that has just been ended; r is the report before that.
func (s *Service) cancelReportRun(ctx context.Context, r domain.Report) error {
	if s.Dispatcher == nil || r.State != domain.ReportRunning {
		return nil
	}
	return s.Dispatcher.Cancel(ctx, r.RunnerID, r.StepID(), r.Fence, CancelReasonCancelled)
}

func (s *Service) reportAudit(ctx context.Context, by auditapp.Actor, r domain.Report, kind string, d map[string]string) error {
	if d == nil {
		d = map[string]string{}
	}
	d["report"], d["title"] = r.ID, redact.Text(r.Title)
	return s.record(ctx, auditapp.Entry{Actor: by, Kind: kind, ProjectID: r.ProjectID, Subject: "report:" + r.ID, Details: d})
}

func reportDetails(r domain.Report, files int) map[string]string {
	_, agent := r.LastRun()
	d := map[string]string{"agent": agent, "files": strconv.Itoa(files)}
	if ms := r.Worked().Milliseconds(); ms > 0 {
		d["workMs"] = strconv.FormatInt(ms, 10)
	}
	if len(r.Parts) > 1 {
		d["repositories"], d["repositoriesFailed"] = strconv.Itoa(len(r.Parts)), strconv.Itoa(r.FailedParts())
	}
	if u := r.Usage; u != (domain.AgentUsage{}) {
		d["inputTokens"], d["outputTokens"] = strconv.FormatInt(u.InputTokens, 10), strconv.FormatInt(u.OutputTokens, 10)
		d["costUsd"] = strconv.FormatFloat(u.CostUSD, 'f', 4, 64)
	}
	return d
}

// reportDocuments are the saved documents, masked again as a whole: a secret may have come in two chunks.
func (s *Service) reportDocuments(ctx context.Context, id string) ([]domain.ReportDocument, error) {
	docs, err := s.Reports.ReportDocuments(ctx, id)
	for i := range docs {
		docs[i].Content = redact.Outbound(docs[i].Content)
	}
	return docs, err
}

// storeReport makes files of the project and says how many it stored. They belong to the report's latest run.
func (s *Service) storeReport(ctx context.Context, r domain.Report, files []reportFile) (int, error) {
	runner, _ := r.LastRun()
	at := ArtifactAttempt{Runner: runner, Step: r.StepID(), Fence: r.Fence}
	current := func(ctx context.Context) error { // the last part may have ended without a run, so no attempt is asked for
		now, err := s.Reports.Report(ctx, r.ID)
		if err == nil && (!now.State.Active() || now.Fence != r.Fence) {
			err = domain.ErrStaleFence
		}
		return err
	}
	for i, f := range files {
		if _, err := s.StoreProjectFile(ctx, ProjectFile{ProjectID: r.ProjectID, Attempt: at, Name: f.name, Data: f.data, Current: current}); err != nil {
			return i, err
		}
	}
	return len(files), nil
}

// updateReportAttempt applies fn to the report of a step while the runner's attempt under fence is its current one;
// otherwise the attempt is stale (domain.ErrStaleFence: the runner is told to stop it) and nothing changes.
func (s *Service) updateReportAttempt(ctx context.Context, stepID, runnerID string, fence int64,
	fn func(ctx context.Context, r *domain.Report, now time.Time) error) error {
	id, ok := domain.ReportID(stepID)
	if !ok || s.Reports == nil {
		return domain.ErrNotFound
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		r, err := s.Reports.Report(ctx, id)
		if err != nil {
			return err
		}
		if !r.Holds(runnerID, fence) {
			return fmt.Errorf("report %s is %s on %q with token %d: %w", r.ID, r.State, r.RunnerID, r.Fence, domain.ErrStaleFence)
		}
		return fn(ctx, &r, s.now())
	})
}

// CheckReportAttempt verifies that the runner's attempt is the report's current one.
func (s *Service) CheckReportAttempt(ctx context.Context, stepID, runnerID string, fence int64) error {
	return s.updateReportAttempt(ctx, stepID, runnerID, fence, func(context.Context, *domain.Report, time.Time) error { return nil })
}

// StartReportAttempt takes the start of a run. One without a checkout of its repository would describe an empty directory:
// the part fails and the run is stopped.
func (s *Service) StartReportAttempt(ctx context.Context, stepID, runnerID string, fence int64) error {
	return s.updateReportAttempt(ctx, stepID, runnerID, fence, func(ctx context.Context, r *domain.Report, now time.Time) error {
		if s.ReportCheckout == nil {
			return nil
		}
		if ok, err := s.ReportCheckout(ctx, runnerID, stepID, fence); ok || err != nil {
			return err
		}
		was := *r
		if err := s.failPart(ctx, r, domain.ReportErrCheckout, "the runner got no checkout of the repository; check the GitHub App's access to it",
			false, now); err != nil {
			return err
		}
		return s.cancelReportRun(ctx, was)
	})
}

// ReportOfAttempt is the report the runner's current attempt writes (domain.ErrStaleFence, domain.ErrNotFound).
func (s *Service) ReportOfAttempt(ctx context.Context, stepID, runnerID string, fence int64) (domain.Report, error) {
	var out domain.Report
	err := s.updateReportAttempt(ctx, stepID, runnerID, fence, func(_ context.Context, r *domain.Report, _ time.Time) error {
		out = *r
		return nil
	})
	return out, err
}

// SaveReportDocument writes content to a document of the running report, or adds it to its end, masked. It is stored as
// a project file when the run ends. *domain.DocumentError and *domain.ArtifactError (the storage is full) say what to do. A refusal
// stays with the report until a later save makes up for it, and one for want of room to the end: a run that could not save
// its work is not done.
func (s *Service) SaveReportDocument(ctx context.Context, stepID, runnerID string, fence int64, name, content string, add bool) (domain.ReportDocument, error) {
	var out domain.ReportDocument
	var refusal error
	err := s.updateReportAttempt(ctx, stepID, runnerID, fence, func(ctx context.Context, r *domain.Report, _ time.Time) error {
		docs, err := s.Reports.ReportDocuments(ctx, r.ID)
		if err != nil {
			return err
		}
		if len(content) <= domain.MaxDocumentChunk { // a longer one is refused below
			content = redact.Outbound(plaintext.Clean(content))
		}
		repo := ""
		if p := r.Part(); p != nil {
			repo = p.Repository
		}
		if out, err = domain.SaveDocument(docs, repo, r.DocumentRoom(docs), redact.Text(name), content, add); err == nil {
			err = s.reportQuota(ctx, docs, out)
		}
		var document *domain.DocumentError
		var storage *domain.ArtifactError
		if errors.As(err, &document) || errors.As(err, &storage) {
			refusal = err
			return s.noteRefusal(ctx, r, err.Error())
		}
		if err != nil {
			return err
		}
		if r.Refused != storageFull {
			if err := s.noteRefusal(ctx, r, ""); err != nil {
				return err
			}
		}
		return s.Reports.PutReportDocument(ctx, r.ID, out)
	})
	if err == nil {
		err = refusal
	}
	if err != nil {
		return domain.ReportDocument{}, err
	}
	return out, nil
}

// storageFull is the refusal no later save makes up for.
var storageFull = (&domain.ArtifactError{Code: domain.ArtifactQuotaExceeded}).Error()

func (s *Service) noteRefusal(ctx context.Context, r *domain.Report, why string) error {
	if r.Refused == why || r.Refused == storageFull {
		return nil
	}
	r.Refused = why
	return s.Reports.SaveReport(ctx, r)
}

// reportQuota refuses a document the artifact storage would have no room for at the end.
func (s *Service) reportQuota(ctx context.Context, docs []domain.ReportDocument, d domain.ReportDocument) error {
	quota := s.artifactLimits().Quota
	if quota <= 0 {
		return nil
	}
	if err := s.artifactsOn(); err != nil {
		return err
	}
	used, _, err := s.Artifacts.ArtifactUsage(ctx)
	if err != nil {
		return err
	}
	used += int64(len(d.Content))
	for _, o := range docs {
		if o.Name != d.Name || o.Repository != d.Repository {
			used += int64(len(o.Content))
		}
	}
	if used > quota {
		return &domain.ArtifactError{Code: domain.ArtifactQuotaExceeded, Limit: quota}
	}
	return nil
}

// RecordReportUsage adds what a run that is about to fail spent; a finished one brings it with its end.
func (s *Service) RecordReportUsage(ctx context.Context, stepID, runnerID string, fence int64, rep domain.AgentReport) error {
	return s.updateReportAttempt(ctx, stepID, runnerID, fence, func(ctx context.Context, r *domain.Report, _ time.Time) error {
		if rep.Usage == (domain.AgentUsage{}) {
			return nil
		}
		r.Spend(rep.Usage)
		return s.Reports.SaveReport(ctx, r)
	})
}

// CompleteReportAttempt ends the part with the documents its run saved, or with its final answer as report.md when it saved
// none. The report goes on with the next part, or ends with its files.
func (s *Service) CompleteReportAttempt(ctx context.Context, stepID, runnerID string, fence int64, rep domain.AgentReport) error {
	return s.updateReportAttempt(ctx, stepID, runnerID, fence, func(ctx context.Context, r *domain.Report, now time.Time) error {
		r.Spend(rep.Usage)
		if rep.Model != "" {
			r.Model = rep.Model
		}
		if r.Refused != "" {
			return s.failPart(ctx, r, domain.ReportErrStorage, "a document was not saved: "+r.Refused, true, now)
		}
		docs, err := s.Reports.ReportDocuments(ctx, r.ID)
		if err != nil {
			return err
		}
		if p := r.Part(); p != nil && !slices.ContainsFunc(docs, func(d domain.ReportDocument) bool { return d.Repository == p.Repository }) {
			text := strings.TrimSpace(redact.Outbound(plaintext.Clean(rep.Result)))
			if text == "" {
				return s.failPart(ctx, r, domain.ReportErrEmpty, "the AI saved no document and gave no answer", false, now)
			}
			if err := s.Reports.PutReportDocument(ctx, r.ID, domain.ReportDocument{Repository: p.Repository, Name: domain.DefaultReportName,
				Content: text + "\n"}); err != nil {
				return err
			}
		}
		more, err := r.EndPart("", "", now)
		if err != nil {
			return err
		}
		if more {
			return s.Reports.SaveReport(ctx, r)
		}
		return s.closeReport(ctx, r, true, now)
	})
}

// FailReportAttempt ends an attempt the runner could not finish. A CLI at its usage limit cools down in routing and the
// report goes back to the queue, as it does when the runner could not verify its network sandbox (nothing ran); any
// other failure FAILS the part, with the documents saved so far kept.
func (s *Service) FailReportAttempt(ctx context.Context, stepID, runnerID string, fence int64, f ChatFailure) error {
	return s.updateReportAttempt(ctx, stepID, runnerID, fence, func(ctx context.Context, r *domain.Report, now time.Time) error {
		lim, err := s.Discussion.DiscussionLimits(ctx)
		if err != nil {
			return err
		}
		switch f.Code {
		case ChatFailureCLILimit, ChatFailureNetwork:
			if f.Code == ChatFailureCLILimit && s.CLILimits != nil {
				if _, err := s.CLILimits.CLILimitHit(ctx, runnerID, r.Agent, f.Cause, f.ResetsAt, f.Reason); err != nil {
					return err
				}
			}
			if err := s.requeueReport(ctx, r, f.Code == ChatFailureCLILimit, now); err != nil {
				return err
			}
			if f.Code == ChatFailureNetwork && r.Expired(now, lim.ChatQueueTimeout) {
				return s.failRest(ctx, r, domain.ReportErrNotTaken, "no runner could verify its network sandbox", now)
			}
			return nil
		case ChatFailureTimeout:
			return s.failPart(ctx, r, domain.ReportErrTimeout, "not finished within "+reportCap(*r).String(), true, now)
		case ChatFailureBudget:
			return s.failPart(ctx, r, domain.ReportErrBudget, "it passed its token budget", true, now)
		}
		why := strings.TrimSpace(f.Reason)
		if why == "" {
			why = "the CLI failed"
		}
		code := domain.ReportErrCLI
		if strings.HasPrefix(why, reportWorkspaceFailure) { // the CLI never ran: no access, no such branch, a full disk
			code = domain.ReportErrCheckout
		}
		return s.failPart(ctx, r, code, why, true, now)
	})
}

// reportCap is the time the running part was given.
func reportCap(r domain.Report) time.Duration {
	if r.StartedAt == nil || r.DeadlineAt == nil {
		return 0
	}
	return r.DeadlineAt.Sub(*r.StartedAt) - domain.ChatAnswerGrace
}

// requeueReport keeps what the run saved: the next run of the part drops it, and if there is none it becomes files.
func (s *Service) requeueReport(ctx context.Context, r *domain.Report, ran bool, now time.Time) error {
	if err := r.Requeue(ran, now); err != nil {
		return err
	}
	return s.Reports.SaveReport(ctx, r)
}

// ReportChangedFiles stops a run whose CLI changed files: it must only read. Nothing of its part is kept.
func (s *Service) ReportChangedFiles(ctx context.Context, stepID, runnerID string, fence int64, files []string) error {
	return s.updateReportAttempt(ctx, stepID, runnerID, fence, func(ctx context.Context, r *domain.Report, now time.Time) error {
		was := *r
		if err := s.failPart(ctx, r, domain.ReportErrChangedFiles, fmt.Sprintf("the CLI changed %d file(s); it may only read", len(files)),
			false, now); err != nil {
			return err
		}
		return s.cancelReportRun(ctx, was)
	})
}

// releaseReports queues the running reports match picks again and stops their processes (cancelReason "": the runner
// never connects again).
func (s *Service) releaseReports(ctx context.Context, cancelReason string, match func(domain.Report) bool) (int, error) {
	if s.Reports == nil {
		return 0, nil
	}
	n := 0
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		active, err := s.Reports.ActiveReports(ctx, maxReportsPerPass)
		if err != nil {
			return err
		}
		for _, r := range active {
			if r.State != domain.ReportRunning || !match(r) {
				continue
			}
			runner, fence := r.RunnerID, r.Fence
			if err := s.requeueReport(ctx, &r, true, s.now()); err != nil {
				return err
			}
			n++
			if cancelReason != "" && s.Dispatcher != nil {
				if err := s.Dispatcher.Cancel(ctx, runner, r.StepID(), fence, cancelReason); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return n, err
}

// reconcileReports applies a runner's reconciliation to its report attempts, as reconcileChats does to chat turns: a
// process the report no longer has is stopped, and the part whose run the runner lost fails.
func (s *Service) reconcileReports(ctx context.Context, runnerID string, reports []AttemptReport) error {
	if s.Reports == nil {
		return nil
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		known := map[string]bool{}
		for _, a := range reports {
			id, _ := domain.ReportID(a.StepID)
			r, err := s.Reports.Report(ctx, id)
			if err != nil && !errors.Is(err, domain.ErrNotFound) {
				return err
			}
			switch current := err == nil && r.Holds(runnerID, a.Fence); {
			case current:
				known[id] = known[id] || a.Running || a.Result
			case a.Running && s.Dispatcher != nil:
				if err := s.Dispatcher.Cancel(ctx, runnerID, a.StepID, a.Fence, CancelReasonStale); err != nil {
					return err
				}
			}
		}
		active, err := s.Reports.ActiveReports(ctx, maxReportsPerPass)
		if err != nil {
			return err
		}
		now := s.now()
		for _, r := range active {
			// An assignment this young may still be on its way to the runner.
			if r.State != domain.ReportRunning || r.RunnerID != runnerID || known[r.ID] || r.StartedAt == nil ||
				now.Sub(*r.StartedAt) < domain.ChatLostAfter {
				continue
			}
			if err := s.failPart(ctx, &r, domain.ReportErrRunnerLost, "the runner restarted and lost the run", true, now); err != nil {
				return err
			}
		}
		return nil
	})
}

// finishedReportStep tells when a report's run ended, as finishedChatStep.
func (s *Service) finishedReportStep(ctx context.Context, stepID string) (time.Time, bool, error) {
	if s.Reports == nil {
		return time.Time{}, true, nil
	}
	id, _ := domain.ReportID(stepID)
	r, err := s.Reports.Report(ctx, id)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		return time.Time{}, true, nil
	case err != nil || r.State.Active():
		return time.Time{}, false, err
	}
	return *r.EndedAt, true, nil
}

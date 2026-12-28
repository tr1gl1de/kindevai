package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	operations "github.com/tr1gl1de/kindevai/internal/operations/app"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/redact"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Reports asked for in a chat (KIN-704): the chat's action makes a report under the action's id, and by that id the
// report's messages find the way back into the chat.

func wireOrchestratorReports(svc *orchapp.Service, wf *workflowapp.Service) {
	svc.Reports = orchestratorReports{wf}
	wf.ReportChat = &workflowapp.ReportChat{Poster: orchestratorReportPoster{svc}}
}

// orchestratorReports are the workflow's reports for the chat.
type orchestratorReports struct{ wf *workflowapp.Service }

func (o orchestratorReports) Report(ctx context.Context, p auth.Principal, id string) (orchdomain.ReportStatus, error) {
	r, wait, err := o.wf.ReportStatus(ctx, p, id)
	if err != nil {
		return orchdomain.ReportStatus{}, reportError(err)
	}
	out := orchdomain.ReportStatus{ID: r.ID, ProjectID: r.ProjectID, State: string(r.State), Error: string(r.Error)}
	if r.State == workflow.ReportQueued {
		out.Error = string(wait)
	}
	return out, nil
}

func (o orchestratorReports) Stop(ctx context.Context, p auth.Principal, id string) error {
	_, err := o.wf.StopReport(ctx, p, id)
	return reportError(err)
}

func reportError(err error) error {
	switch {
	case errors.Is(err, workflow.ErrNotFound), errors.Is(err, workflowapp.ErrReportsUnavailable):
		return orchdomain.ErrNotFound
	case errors.Is(err, workflow.ErrInvalidTransition):
		return orchdomain.ErrReportOver
	}
	return err
}

// startReport runs create_report. The action's id is the report's request key, so a repeat finds the first try's report.
func (e orchestratorExecutor) startReport(ctx context.Context, actionID, projectID string, actor auth.Principal, a orchdomain.Action) error {
	_, _, err := e.wf.CreateReport(ctx, actor, workflowapp.NewReport{ProjectID: projectID, Title: a.Title, Brief: a.Text, RequestKey: actionID})
	var limit *workflow.LimitError
	var invalid *workflow.ValidationError
	switch {
	case errors.As(err, &limit):
		return &orchdomain.ExecError{Reason: orchdomain.ReasonReportLimit, Err: err}
	case errors.As(err, &invalid) && invalid.Field == "repository":
		return &orchdomain.ExecError{Reason: orchdomain.ReasonNoRepository, Err: err}
	}
	return err
}

// orchestratorReportPoster posts what became of a report into the chat it was asked in (workflow.ReportPoster).
type orchestratorReportPoster struct{ svc *orchapp.Service }

func (o orchestratorReportPoster) PostReport(ctx context.Context, r workflow.Report, files []workflow.Artifact) error {
	rec, err := o.svc.Repo.Action(ctx, r.RequestKey)
	if errors.Is(err, orchdomain.ErrNotFound) || err == nil && (rec.Type != string(orchdomain.ActionCreateReport) || rec.ProjectID != r.ProjectID) {
		return nil // not asked for in a chat
	}
	if err != nil {
		return err
	}
	ref := orchdomain.ReportRef{ID: r.ID, ProjectID: r.ProjectID}
	names := make([]string, 0, len(files))
	for _, f := range files {
		ref.Files = append(ref.Files, orchdomain.ReportFile{ID: f.ID, Name: f.Name, Size: f.Size, Kind: string(f.Kind), ContentType: f.ContentType})
		names = append(names, orchdomain.Line(f.Name))
	}
	title, detail := orchdomain.Line(redact.Text(r.Title)), ""
	var code orchdomain.NoticeCode
	var text string // in English, for clients that do not know the code, and for the next runs of the chat
	switch r.State {
	case workflow.ReportQueued:
		code, text = orchdomain.NoticeReportStarted, fmt.Sprintf("The report %q was asked for: its files come here when it is ready.", title)
	case workflow.ReportDone:
		code, text = orchdomain.NoticeReportDone, fmt.Sprintf("The report %q is ready: %s.", title, strings.Join(names, ", "))
		if detail = redact.Text(r.FailedReasons()); detail != "" { // KIN-707: some of its repositories
			text += fmt.Sprintf(" Not covered in full: %s.", orchdomain.Line(detail))
		}
	case workflow.ReportFailed:
		detail = redact.Text(r.Reason)
		code, text = orchdomain.NoticeReportFailed, fmt.Sprintf("The report %q failed: %s.", title, orchdomain.Line(detail))
		if len(names) > 0 {
			text += " What it had written: " + strings.Join(names, ", ") + "."
		}
	default:
		return nil
	}
	return o.svc.PostSystem(ctx, rec.Chat(), fmt.Sprintf("report/%s/%s/%d", r.ID, r.State, r.Version), text,
		orchdomain.ReportNotice(code, ref, title, detail), r.ProjectID)
}

// createReportTool is create_report for the chats' runs. It is private: an external agent asks the chat in words. The
// run's gate decides and does it (orchestratorToolSubject), so the operation itself never does anything.
func createReportTool() operations.Extension {
	return operations.Extension{
		Operation: operations.Operation{Name: orchdomain.CreateReportTool, Action: true, Private: true,
			Description: "Ask for a report: an AI program reads the project's whole repository for many minutes, changes nothing, and " +
				"writes Markdown files, which come into the chat to download. For what is too large for your reply, when the owner asks for it.",
			InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` +
				`"projectId":{"type":"string","description":"the project's id"},` +
				`"title":{"type":"string","description":"a short title, in the owner's words"},` +
				`"brief":{"type":"string","description":"what to study and what to write, in the owner's words"}},` +
				`"required":["projectId","title","brief"]}`)},
		Do: func(context.Context, operations.Subject, json.RawMessage, *operations.Call) (any, error) {
			return nil, operations.ErrNotFound
		}}
}

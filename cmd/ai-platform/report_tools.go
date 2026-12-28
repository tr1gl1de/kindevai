package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"

	mcphttp "github.com/tr1gl1de/kindevai/internal/mcpserver/adapters/httpapi"
	operations "github.com/tr1gl1de/kindevai/internal/operations/app"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/runnerfiles"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The one tool of a project's report run (KIN-701, KB KIN-A-36): save_document hands Markdown to the Control Plane, which
// keeps it with the report and stores it as a project file at the end. The run gets no right to write on the runner. Its
// token names the runner, the attempt and the fence, is signed with the installation's key (a restart of the panel does
// not end a run of an hour) and is checked against the report's state on every call.

// reportTokenPrefix tells a report run's token from a person's; redact masks the "kmcp_" family.
const reportTokenPrefix = "kmcp_report_" //nolint:gosec // a prefix, not a credential

const saveDocument = "save_document"

// reportRun is Subject.Run of a report's token.
type reportRun struct{ grant runnerfiles.Grant }

func reportToolRules(projectID string) string {
	return fmt.Sprintf("\n\nSave the report with the panel tool %s (projectId %q): a Markdown document by name, at most %d KB in one "+
		"call. Write a long one in parts: the first call without append, the next ones with append true. Save as you go, so "+
		"that nothing is lost if you run out of time. When every document is saved, finish with one or two sentences.\n",
		saveDocument, projectID, workflow.MaxDocumentChunk>>10)
}

// wireReportTools gives the tool to report runs on runners that handle panel tools and reach the panel. Without it the
// run's final answer is the report.
func wireReportTools(signer *runnerfiles.Signer, ch *runnersapp.Channel, advertised func(ctx context.Context, runnerID string) ([]string, error),
	reaches panelReachable, reportOf func(ctx context.Context, step, runnerID string, fence int64) (workflow.Report, error),
	publicURL string, logger *slog.Logger) {
	base := taskLinkBase(publicURL)
	panel, err := url.Parse(base + mcphttp.Path)
	if base == "" || err != nil {
		return
	}
	prev := ch.Prepare
	ch.Prepare = func(ctx context.Context, runnerID string, q runners.QueuedCommand) (json.RawMessage, error) {
		body := q.Body
		if prev != nil {
			b, err := prev(ctx, runnerID, q)
			if err != nil {
				return nil, err
			}
			body = b
		}
		if q.Kind != protocol.CommandAssign {
			return body, nil
		}
		var a protocol.Assign
		if err := json.Unmarshal(body, &a); err != nil {
			return nil, fmt.Errorf("decoding %s: %w", q.Kind, err)
		}
		if !report(a.Step) || a.Role != protocol.RoleChat || !protocol.CLIAdapter(a.Adapter) || a.Tools != nil {
			return body, nil
		}
		without := func(why string, err error) (json.RawMessage, error) {
			logger.Warn("report sent without its tool: "+why, "runner", runnerID, "step", a.Step, "err", err)
			return body, nil
		}
		cmds, err := advertised(ctx, runnerID)
		if err != nil {
			return without("the runner's commands are unknown", err)
		}
		if !protocol.SupportsCommand(cmds, protocol.CapabilityTools) {
			return body, nil
		}
		r, err := reportOf(ctx, a.Step, runnerID, a.Fence)
		if errors.Is(err, workflow.ErrStaleFence) || errors.Is(err, workflow.ErrNotFound) { // over: the command is stale anyway
			return body, nil
		}
		if err != nil {
			return without("the report cannot be read", err)
		}
		if ok, err := reaches(ctx, runnerID, r.ProjectID, a.Role, panel); err != nil || !ok {
			return without("the run does not reach the panel", err)
		}
		rules := reportToolRules(r.ProjectID)
		if len(a.Prompt)+len(rules) > protocol.MaxPromptBytes {
			return without("the prompt is too long", nil)
		}
		a.Prompt += rules
		a.Tools = &protocol.PanelTools{URL: panel.String(), Token: reportTokenPrefix + signer.SignReport(runnerID, a.Step, a.Fence),
			Names: []string{saveDocument}}
		return json.Marshal(a)
	}
}

// reportCheckout tells whether a report's run reported the checkout of its repository before it started (KIN-707). Without
// a source for the checkout (the App lost its access, GitHub does not answer) the assignment goes out without a base, and
// the runner starts the CLI in an empty directory.
func reportCheckout(ch *runnersapp.Channel) func(ctx context.Context, runnerID, step string, fence int64) (bool, error) {
	return func(ctx context.Context, runnerID, step string, fence int64) (bool, error) {
		w, err := ch.Repo.WorkspaceReports(ctx, runnerID, step, fence)
		return w.Prepared, err
	}
}

// reportToolSubject resolves such a token for the MCP server: the person who asked for the report, as they are now,
// narrowed to its project and to save_document.
func reportToolSubject(signer *runnerfiles.Signer, wf *workflowapp.Service, actors orchapp.ActorResolver) func(context.Context, string) (operations.Subject, error) {
	return func(ctx context.Context, token string) (operations.Subject, error) {
		g, err := signer.VerifyReport(strings.TrimPrefix(token, reportTokenPrefix))
		if err != nil {
			return operations.Subject{}, mcphttp.ErrUnauthorized
		}
		r, err := wf.ReportOfAttempt(ctx, g.Step, g.Runner, g.Fence)
		if errors.Is(err, workflow.ErrStaleFence) || errors.Is(err, workflow.ErrNotFound) {
			return operations.Subject{}, mcphttp.ErrUnauthorized
		}
		if err != nil {
			return operations.Subject{}, err
		}
		actor, err := actors.Principal(ctx, r.CreatedBy)
		if err != nil { // the account is gone or disabled
			return operations.Subject{}, mcphttp.ErrUnauthorized
		}
		return operations.Subject{Principal: actor, CanAct: true, ProjectIDs: []string{r.ProjectID}, Run: reportRun{g},
			Origin: operations.Origin{Via: "report", Ref: "report:" + r.ID, Name: "report"},
			Only:   func(name string) bool { return name == saveDocument }}, nil
	}
}

// saveDocumentTool is the operation itself: private, so no person's token and no other run is offered it.
func saveDocumentTool(wf *workflowapp.Service) operations.Extension {
	return operations.Extension{
		Operation: operations.Operation{Name: saveDocument, Action: true, Private: true,
			Description: "Save a Markdown document of this report. It becomes a file of the project when the run ends.",
			InputSchema: json.RawMessage(`{"type":"object","additionalProperties":false,"properties":{` +
				`"projectId":{"type":"string","description":"the report's project id"},` +
				`"name":{"type":"string","description":"file name ending in .md, without a path"},` +
				fmt.Sprintf(`"content":{"type":"string","description":"Markdown, at most %d bytes in one call"},`, workflow.MaxDocumentChunk) +
				`"append":{"type":"boolean","description":"true: add to the end of the document; false: replace it"}},` +
				`"required":["projectId","name","content"]}`)},
		Do: func(ctx context.Context, c operations.Subject, args json.RawMessage, _ *operations.Call) (any, error) {
			run, ok := c.Run.(reportRun)
			if !ok {
				return nil, operations.ErrNotFound
			}
			var a struct {
				Name    string `json:"name"`
				Content string `json:"content"`
				Append  bool   `json:"append"`
			}
			if err := json.Unmarshal(args, &a); err != nil {
				return nil, operations.Refuse("an argument has the wrong type")
			}
			d, err := wf.SaveReportDocument(ctx, run.grant.Step, run.grant.Runner, run.grant.Fence, a.Name, a.Content, a.Append)
			var document *workflow.DocumentError
			var storage *workflow.ArtifactError
			switch {
			case errors.As(err, &document):
				return nil, operations.Refuse(document.Error())
			case errors.As(err, &storage):
				return nil, operations.Refuse(storage.Error())
			case errors.Is(err, workflow.ErrStaleFence):
				return nil, operations.Refuse("this run is over")
			case err != nil:
				return nil, err
			}
			return map[string]any{"name": d.Name, "bytes": len(d.Content)}, nil
		}}
}

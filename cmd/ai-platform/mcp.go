package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	identityhttp "github.com/tr1gl1de/kindevai/internal/identity/adapters/httpapi"
	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/identity/app"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	mcphttp "github.com/tr1gl1de/kindevai/internal/mcpserver/adapters/httpapi"
	artifactops "github.com/tr1gl1de/kindevai/internal/operations/adapters/artifacts"
	"github.com/tr1gl1de/kindevai/internal/operations/adapters/panel"
	trackerops "github.com/tr1gl1de/kindevai/internal/operations/adapters/tracker"
	operations "github.com/tr1gl1de/kindevai/internal/operations/app"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/server"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
)

// mcpProjects names the projects a token may be limited to.
type mcpProjects struct{ svc *projectsapp.Service }

func (c mcpProjects) Visible(ctx context.Context, p auth.Principal) ([]app.ProjectRef, error) {
	vs, err := c.svc.List(ctx, projects.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner})
	if err != nil {
		return nil, err
	}
	out := make([]app.ProjectRef, 0, len(vs))
	for _, v := range vs {
		out = append(out, app.ProjectRef{ID: v.Project.ID, Name: string(v.Project.Name)})
	}
	return out, nil
}

// mcpAudit records tool calls: who, with which token, which tool; never the arguments.
type mcpAudit struct{ svc *auditapp.Service }

func (a mcpAudit) RecordCall(ctx context.Context, c operations.Call) error {
	details := map[string]string{"tool": c.Operation, "client": c.Subject.Origin.Name, "outcome": c.Outcome}
	if c.TaskID != "" {
		details["task"] = c.TaskID
	}
	return a.svc.Record(context.WithoutCancel(ctx), auditapp.Entry{Actor: auditapp.UserActor(c.Subject.Principal),
		Kind: operations.KindMCPToolCalled, ProjectID: c.ProjectID, Subject: "mcp:" + c.Subject.Origin.Ref, Details: details})
}

// panelExtensions are the catalogue's operations of other contexts (KIN-651): the tracker's, and the start of an agent on
// one of its tasks. Call it after newYouTrackBoards.
func panelExtensions(trk *trackerModule, integ *integrationsModule) []operations.Extension {
	t := orchestratorTracker{trk: trk, integ: integ}
	start := func(ctx context.Context, actor auth.Principal, projectID, key, requestKey string) (trackerops.Started, error) {
		out, err := orchestratorTrackerExecutor{tracker: t}.start(ctx, requestKey, projectID, actor, key)
		if err != nil {
			return trackerops.Started{}, startRefusal(err)
		}
		return trackerops.Started{TaskID: out.TaskID, Note: out.Text}, nil
	}
	return append(trackerops.Extensions(trk.TaskReads.Operations()), trackerops.StartExtension(start), createReportTool())
}

// startRefusal words what a start on the board or the planner refuses; the tracker's own errors pass to the adapter.
func startRefusal(err error) error {
	var limit *trackerapp.StartLimitError
	var blocked *trackerapp.BlockedError
	var invalid *tracker.ValidationError
	switch {
	case errors.As(err, &limit):
		return operations.Refuse("too many starts, try again later")
	case errors.As(err, &blocked):
		return operations.Refuse("blocked by " + strings.Join(blocked.Keys, ", "))
	case errors.As(err, &invalid):
		return operations.Refuse("invalid " + invalid.Field + ": " + invalid.Code)
	case errors.Is(err, trackerapp.ErrRunForbidden), errors.Is(err, tracker.ErrForbidden):
		return operations.Refuse("you may not do this")
	case errors.Is(err, trackerapp.ErrMemberStartsOff):
		return operations.Refuse("the Owner has not let this project's members start agents")
	case errors.Is(err, trackerapp.ErrAgentUnavailable):
		return operations.Refuse("the agent is not available")
	case errors.Is(err, tracker.ErrNotFound):
		return operations.ErrNotFound
	}
	return panel.Refusal(err)
}

// newMCP wires the MCP server and the tokens' API (KIN-644). It hooks token revocation into the account use cases.
func newMCP(inst *bootstrap.Installation, id *identityModule, audit *auditModule, projectsSvc *projectsapp.Service,
	workflow *workflowapp.Service, extensions []operations.Extension, stepUp func(func(*http.Request) string, http.Handler) http.Handler, paused func() bool,
	publicURL string, logger *slog.Logger, runSubject func(context.Context, string) (operations.Subject, error)) []server.Module {
	repo := identitydb.NewMCPTokenRepository(inst.DB)
	tokens := &app.MCPTokenService{Tokens: repo, Users: id.Users, Projects: mcpProjects{projectsSvc},
		Tx: db.Transactor{DB: inst.DB}, Audit: audit.Service, Now: time.Now, Rand: rand.Reader}
	id.Accounts.Service.MCPTokens = repo
	id.Recovery.Service.MCPTokens = repo
	id.Sessions.Service.MCPTokens = repo

	var origins []string
	for _, u := range strings.Split(publicURL, ",") {
		if o := taskLinkBase(u); o != "" {
			origins = append(origins, strings.ToLower(o))
		}
	}
	files := artifactops.New(workflow) // KIN-706
	send := &workflowhttp.Handler{Service: workflow, Logger: logger}
	api := &identityhttp.MCPTokensHandler{Service: tokens, StepUp: stepUp, Logger: logger,
		ServerURL: func(r *http.Request) string {
			if o := taskLinkBase(publicURL); o != "" {
				return o + mcphttp.Path
			}
			scheme := "http"
			if httpx.ExternalHTTPS(r) {
				scheme = "https"
			}
			return scheme + "://" + r.Host + mcphttp.Path
		}}
	endpoint := mcphttp.New(mcphttp.Handler{
		Operations: &operations.Service{Logger: logger, Panel: &panel.Panel{ProjectsService: projectsSvc, Workflow: workflow},
			Audit: mcpAudit{audit.Service}, Paused: paused, Extensions: append(extensions, files.Extensions()...)},
		Files: mcpFiles(files, send),
		Authenticate: func(ctx context.Context, value string) (operations.Subject, error) {
			// A run's own token (KIN-654) is no person's token: it is not stored, listed or counted with them.
			// Nor is a task attempt's or a task chat turn's (KIN-655), or a report's (KIN-701).
			if strings.HasPrefix(value, orchapp.RunTokenPrefix) || strings.HasPrefix(value, workflowapp.AgentTokenPrefix) ||
				strings.HasPrefix(value, reportTokenPrefix) {
				return runSubject(ctx, value)
			}
			t, p, err := tokens.Authenticate(ctx, value)
			if errors.Is(err, app.ErrMCPTokenInvalid) {
				return operations.Subject{}, mcphttp.ErrUnauthorized
			}
			if err != nil {
				return operations.Subject{}, err
			}
			return operations.Subject{Principal: p, CanAct: t.Mode == identity.MCPAct, AllProjects: t.AllProjects,
				ProjectIDs: t.ProjectIDs, Origin: operations.Origin{Via: "MCP", Ref: t.ID, Name: t.Name}}, nil
		},
		Origins: origins, Version: version, Logger: logger}, time.Now)
	return []server.Module{api, endpoint}
}

// mcpFiles sends the files of read_artifact over HTTP (KIN-706) with the headers of the panel's downloads, text masked.
func mcpFiles(files *artifactops.Artifacts, send *workflowhttp.Handler) *mcphttp.Files {
	return &mcphttp.Files{Operation: artifactops.Read,
		Open: func(ctx context.Context, c operations.Subject, id string, call *operations.Call) (http.Handler, error) {
			d, err := files.Download(ctx, c, id, call)
			if err != nil {
				return nil, err
			}
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { send.SendAttachment(w, r, d) }), nil
		}}
}

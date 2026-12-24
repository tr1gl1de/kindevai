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
	"github.com/tr1gl1de/kindevai/internal/operations/adapters/panel"
	operations "github.com/tr1gl1de/kindevai/internal/operations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/server"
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

// newMCP wires the MCP server and the tokens' API (KIN-644). It hooks token revocation into the account use cases.
func newMCP(inst *bootstrap.Installation, id *identityModule, audit *auditModule, projectsSvc *projectsapp.Service,
	workflow *workflowapp.Service, stepUp func(func(*http.Request) string, http.Handler) http.Handler, paused func() bool,
	publicURL string, logger *slog.Logger) []server.Module {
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
			Audit: mcpAudit{audit.Service}, Paused: paused},
		Authenticate: func(ctx context.Context, value string) (operations.Subject, error) {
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

package main

import (
	"context"
	"crypto/rand"
	"log/slog"
	"time"

	approvalshttp "github.com/tr1gl1de/kindevai/internal/approvals/adapters/httpapi"
	approvalsdb "github.com/tr1gl1de/kindevai/internal/approvals/adapters/sqlite"
	approvalswf "github.com/tr1gl1de/kindevai/internal/approvals/adapters/workflow"
	approvalsapp "github.com/tr1gl1de/kindevai/internal/approvals/app"
	identitydb "github.com/tr1gl1de/kindevai/internal/identity/adapters/sqlite"
	integrationshttp "github.com/tr1gl1de/kindevai/internal/integrations/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	projectshttp "github.com/tr1gl1de/kindevai/internal/projects/adapters/httpapi"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/server"
	trackerdb "github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
	workflownotify "github.com/tr1gl1de/kindevai/internal/workflow/adapters/notify"
	workflowdb "github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// approvalsModule is the workflow context (minimal task API, KIN-23; full UI KIN-25) wired with the approvals context: the
// workflow takes every plan's effective risk from the approvals Policy Evaluator and reports accepted revisions
// and closed tasks to it in the same transaction; the Approval Center decides through the workflow's app API.
type approvalsModule struct {
	Workflow  *workflowapp.Service
	Approvals *approvalsapp.Service
	Gate      workflowapp.IntegrateGate // the merge gate (KIN-37)
	HTTP      *approvalshttp.Handler
	Tasks     server.Module // minimal task API (KIN-23)
}

func newApprovals(inst *bootstrap.Installation, msg *messagingModule, audit *auditModule, integ *integrationsModule,
	logger *slog.Logger) *approvalsModule {
	tx := db.Transactor{DB: inst.DB}
	projectsSvc := &projectsapp.Service{Repo: projectsdb.New(inst.DB), Users: userDirectory{identitydb.NewUserRepository(inst.DB)}}
	apv := &approvalsapp.Service{
		Repo:     approvalsdb.New(inst.DB),
		Projects: approvalProjects{projectsSvc},
		Autonomy: approvalsdb.New(inst.DB),      // KIN-291
		Starters: approvalProjects{projectsSvc}, // KIN-384
		Facts:    autonomyFacts{repos: integ.Service, tracker: trackerdb.New(inst.DB)},
		Tx:       tx,
		Audit:    audit.Service,
		Outbox:   msg.Outbox,
		Now:      time.Now,
		NewID:    rand.Text,
	}
	hooks := approvalswf.Hooks{Svc: apv}
	wf := &workflowapp.Service{
		Logger:   logger, // KIN-487
		Repo:     workflowdb.New(inst.DB),
		Projects: workflowRepositories{projects: projectsSvc, repos: integ.Service}, // KIN-28 registry validates plans
		// KIN-35: the registry's test command of a repository for the review loop's implementer attempts
		TestCommands: workflowRepositories{projects: projectsSvc, repos: integ.Service},
		Catalog:      workflowRepositories{projects: projectsSvc, repos: integ.Service},
		Access:       taskAccess{projectsSvc},
		Policy:       hooks,
		Events:       hooks,
		Starts:       hooks,                                       // KIN-291 the project's agent autonomy is read again when a task starts
		Outbox:       msg.Outbox,                                  // KIN-60 BLOCKED alerts
		Notifier:     workflownotify.Notifier{Outbox: msg.Outbox}, // task lifecycle → Telegram (KIN-62, KIN-144)
		Viewers:      &workflowapp.Viewers{},                      // KIN-144: plan chat readers get no answer notice
		Audit:        audit.Service,                               // plan discussion (KIN-43)
		Decisions:    workflowdb.New(inst.DB),                     // KIN-480 the agents' decision requests
		Permissions:  hooks,                                       // KIN-479 the Owner's CLI permission bypass switch
		AutoDecide:   hooks,                                       // KIN-482 take the agent's recommendation by the Owner's switch
		SDKInstall:   projectsSvc,                                 // the project's switch "runners install a missing SDK"
		Tx:           tx,
		Now:          time.Now,
		NewID:        rand.Text,
	}
	apv.Workflow = approvalswf.Port{Svc: wf}
	return &approvalsModule{Workflow: wf, Approvals: apv, Gate: hooks,
		HTTP: &approvalshttp.Handler{Service: apv, Logger: logger}, Tasks: &workflowhttp.Handler{Service: wf, Logger: logger,
			// KIN-420: a reader polls a chat turn's live answer about once a second; a few tabs fit, a loop does not.
			LiveLimiter: ratelimit.New(ratelimit.Config{Burst: 10, Every: 500 * time.Millisecond, MaxKeys: 10_000}, time.Now)}}
}

// taskAccess gives the task API (KIN-23) the projects visible to a user, with their role.
type taskAccess struct{ svc *projectsapp.Service }

func (c taskAccess) Visible(ctx context.Context, p auth.Principal) (map[string]string, error) {
	ps, err := c.svc.List(ctx, projects.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner})
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(ps))
	for _, v := range ps {
		out[v.Project.ID] = v.MyRole
	}
	return out, nil
}

// Starter is the projects context's one rule for starting agents (KIN-384).
func (c taskAccess) Starter(ctx context.Context, projectID, userID string) (workflowapp.Starter, error) {
	who, err := c.svc.Starter(ctx, projectID, userID)
	return workflowapp.Starter(who), err
}

// Starter is taskAccess.Starter for the approvals context.
func (c approvalProjects) Starter(ctx context.Context, projectID, userID string) (approvalsapp.StarterRef, error) {
	who, err := c.svc.Starter(ctx, projectID, userID)
	return approvalsapp.StarterRef{Login: who.Login, Manager: who.Manager, MayStart: who.MayStart}, err
}

// approvalProjects gives the approvals context the projects visible to a user, with their role.
type approvalProjects struct{ svc *projectsapp.Service }

func (c approvalProjects) Visible(ctx context.Context, p auth.Principal) ([]approvalsapp.ProjectRef, error) {
	ps, err := c.svc.List(ctx, projects.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner})
	if err != nil {
		return nil, err
	}
	out := make([]approvalsapp.ProjectRef, 0, len(ps))
	for _, v := range ps {
		out = append(out, approvalsapp.ProjectRef{ID: v.Project.ID, Name: string(v.Project.Name), Role: v.MyRole})
	}
	return out, nil
}

// wireProjectStepUp guards letting members start agents (KIN-384), member changes, the YouTrack webhook secret and
// merging without CI (KIN-441).
func wireProjectStepUp(modules []server.Module, stepUp projectshttp.StepUpFunc) {
	for _, m := range modules {
		switch h := m.(type) {
		case *projectshttp.Handler:
			h.StepUp = stepUp
		case *integrationshttp.IntakeHandler:
			h.StepUp = integrationshttp.StepUpFunc(stepUp)
		case *workflowhttp.Handler: // KIN-441 merge without CI
			h.StepUp = workflowhttp.StepUpFunc(stepUp)
		}
	}
}

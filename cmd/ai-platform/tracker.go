package main

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"time"

	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/server"
	trackerhttp "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
	trackerdb "github.com/tr1gl1de/kindevai/internal/tracker/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/tracker/adapters/workflowfiles"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/attachfs"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// trackerModule is the local tracker (epic KIN-237, KIN-241). Service.Workflow and Service.Runs are set by the
// workflow wiring (wireTrackerWorkflow, KIN-242).
type trackerModule struct {
	Service   *trackerapp.Service
	API       *trackerhttp.Handler
	HTTP      server.Module
	Projects  trackerProjects
	Runs      *trackerapp.Runs           // set by wireTrackerWorkflow
	TaskReads *integrationsapp.TaskReads // set by newYouTrackBoards (KIN-647)
	// YouTrackRuns starts the agent on a YouTrack task; set by newYouTrackBoards (KIN-650).
	YouTrackRuns *integrationsapp.IssueRuns
}

// A user creates at most 60 cards a minute (RFC KB KIN-A-34 §11) and makes 120 changes of any kind (KIN-253).
var (
	cardCreateLimit = ratelimit.Config{Burst: 60, Every: time.Second, MaxKeys: 10_000}
	cardWriteLimit  = ratelimit.Config{Burst: 120, Every: time.Minute / 120, MaxKeys: 10_000}
)

func newTracker(inst *bootstrap.Installation, id *identityModule, audit *auditModule, logger *slog.Logger) *trackerModule {
	projectsSvc := &projectsapp.Service{Repo: projectsdb.New(inst.DB), Users: userDirectory{id.Users},
		Tx: db.Transactor{DB: inst.DB}, Audit: audit.Service, Now: time.Now, NewID: rand.Text}
	tp := trackerProjects{svc: projectsSvc, youtrack: integrationsdb.New(inst.DB), users: userDirectory{id.Users}}
	svc := &trackerapp.Service{Repo: trackerdb.New(inst.DB), Access: tp, Projects: tp, People: tp,
		Tx: db.Transactor{DB: inst.DB}, Audit: audit.Service, Now: time.Now, NewID: rand.Text}
	api := &trackerhttp.Handler{Service: svc, Logger: logger, CreateLimiter: ratelimit.New(cardCreateLimit, time.Now),
		WriteLimiter: ratelimit.New(cardWriteLimit, time.Now)}
	return &trackerModule{Service: svc, API: api, HTTP: api, Projects: tp}
}

// wireCardAttachments turns on card attachments (KIN-250): rows in the tracker, files under
// <data>/artifacts/card-attachments received through the workflow (the plan chat's limits, slots and quota), and the
// workflow's view of them (the card's task's planner, the leak guard, the quota). Call after wireAttachments.
func wireCardAttachments(trk *trackerapp.Service, wf *workflowapp.Service, inst *bootstrap.Installation) {
	store := workflowfiles.Store{Files: attachfs.Store{Root: inst.Dir.Join(workflowfiles.Dir)}}
	trk.AttachmentRows, trk.Files = trackerdb.New(inst.DB), store
	trk.Intake = workflowfiles.Intake{Workflow: wf, Store: store}
	wf.CardFiles = workflowfiles.CardFiles{Tracker: trk}
}

// trackerProjects gives the tracker the projects and identity contexts' app APIs, translating their errors.
type trackerProjects struct {
	svc      *projectsapp.Service
	youtrack *integrationsdb.Repository
	users    userDirectory
}

func (p trackerProjects) Access(ctx context.Context, a projects.Actor, projectID string) (projects.Access, error) {
	acc, err := p.svc.Access(ctx, a, projectID)
	if errors.Is(err, projects.ErrNotFound) {
		return projects.Access{}, tracker.ErrNotFound
	}
	return acc, err
}

func (p trackerProjects) Project(ctx context.Context, id string) (trackerapp.ProjectInfo, error) {
	pr, err := p.svc.Lookup(ctx, id)
	if errors.Is(err, projects.ErrNotFound) {
		return trackerapp.ProjectInfo{}, tracker.ErrNotFound
	}
	if err != nil {
		return trackerapp.ProjectInfo{}, err
	}
	sn, err := p.youtrack.ProjectYouTrack(ctx, id)
	if err != nil {
		return trackerapp.ProjectInfo{}, err
	}
	return trackerapp.ProjectInfo{Slug: string(pr.Slug), YouTrack: sn != ""}, nil
}

func (p trackerProjects) Names(ctx context.Context, ids []string) (map[string]string, error) {
	us, err := p.users.ByIDs(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(us))
	for id, u := range us {
		out[id] = u.Login
	}
	return out, nil
}

func (p trackerProjects) CanAssign(ctx context.Context, projectID, userID string) (bool, error) {
	return p.svc.CanView(ctx, projectID, userID)
}

// CanManageTracker reports an enabled account that is the Owner or an admin of the project (KIN-252 import steps).
func (p trackerProjects) CanManageTracker(ctx context.Context, projectID, userID string) (bool, error) {
	return p.svc.CanManageAI(ctx, projectID, userID)
}

// integrationTrackers gives the integrations context the tracker's app API (KIN-248).
type integrationTrackers struct{ svc *trackerapp.Service }

func (t integrationTrackers) UsesYouTrack(ctx context.Context, projectID string) (bool, error) {
	return t.svc.UsesYouTrack(ctx, projectID)
}

func (t integrationTrackers) UseYouTrack(ctx context.Context, p auth.Principal, projectID string) error {
	err := t.svc.UseYouTrack(ctx, projects.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner}, projectID)
	if errors.Is(err, tracker.ErrActiveTasks) {
		return integrations.ErrActiveTasks
	}
	return err
}

func (t integrationTrackers) CheckUseYouTrack(ctx context.Context, p auth.Principal, projectID string) error {
	err := t.svc.CheckUseYouTrack(ctx, projects.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner}, projectID)
	if errors.Is(err, tracker.ErrActiveTasks) {
		return integrations.ErrActiveTasks
	}
	return err
}

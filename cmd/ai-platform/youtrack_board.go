package main

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"time"

	integrationshttp "github.com/tr1gl1de/kindevai/internal/integrations/adapters/httpapi"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	routing "github.com/tr1gl1de/kindevai/internal/routing/domain"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	"github.com/tr1gl1de/kindevai/internal/server"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// newYouTrackBoards serves the projects' YouTrack issues (KIN-378) and registers the reader of an issue's page. Call it
// after wireBlockers, before msg.start.
func newYouTrackBoards(inst *bootstrap.Installation, msg *messagingModule, integ *integrationsModule, trk *trackerModule,
	wf *workflowapp.Service, intake *intakeModule, clis *runnersapp.CLIStatuses, logger *slog.Logger) server.Module {
	store := integrationsdb.New(inst.DB)
	// Per person, for what makes the panel ask YouTrack: opening issues and refreshing.
	reads := ratelimit.New(ratelimit.Config{Burst: 20, Every: 3 * time.Second, MaxKeys: 10_000}, time.Now)
	details := &integrationsapp.IssueDetails{Integrations: integ.Service, Store: store, Source: &youtrack.Client{}, Allow: reads.Allow}
	msg.Outbox.Handle(integrationsapp.TopicYouTrackDetails, details.HandleDetails)
	boards := &integrationsapp.Boards{Integrations: integ.Service, Store: store, Viewers: trk.Projects.svc, Details: details,
		Work: issueWork{tasks: wf, blockers: trk.Service.Blockers}}
	wf.Relations = taskRelations{local: trk.Service, boards: boards} // KIN-688
	trk.TaskReads = newTaskReads(msg, integ, trk, boards)            // KIN-647
	// KIN-381: cards people move, through the write-back of the tasks (wireWriteBack comes first).
	var moves *integrationsapp.IssueMoves
	if sync := issueSyncOf(wf); sync != nil {
		moves = &integrationsapp.IssueMoves{Boards: boards, Store: store, Movers: trk.Projects.svc, Writer: sync, Source: &youtrack.Client{}}
		sync.Moves = moves
	}
	wireTaskWrites(inst, msg, integ, trk, boards, moves, issueSyncOf(wf)) // KIN-649
	trk.YouTrackRuns = &integrationsapp.IssueRuns{Boards: boards, Intake: intake.Intake, Tasks: issueStarter{wf: wf, trk: trk, clis: clis}}
	return &integrationshttp.BoardHandler{Logger: logger, Moves: moves,
		MoveLimiter: ratelimit.New(ratelimit.Config{Burst: 60, Every: time.Second, MaxKeys: 10_000}, time.Now), Boards: boards, ReadLimiter: reads,
		RunLimiter: ratelimit.New(ratelimit.Config{Burst: 20, Every: 3 * time.Second, MaxKeys: 10_000}, time.Now),
		Runs:       trk.YouTrackRuns}
}

// issueSyncOf finds the YouTrack write-back behind the routing by provider; nil when it is off.
func issueSyncOf(wf *workflowapp.Service) *integrationsapp.IssueSync {
	s := wf.IssueSync
	if r, ok := s.(trackerRouter); ok {
		s = r.youtrack
	}
	if w, ok := s.(workflowIssueSync); ok {
		return w.s
	}
	return nil
}

// issueStarter starts the agent for a YouTrack issue through the workflow context (KIN-379).
type issueStarter struct {
	wf   *workflowapp.Service
	trk  *trackerModule
	clis *runnersapp.CLIStatuses // nil: what the machines say about their CLIs is unknown
}

func (s issueStarter) StartIssue(ctx context.Context, r integrationsapp.IssueStart) (integrationsapp.IssueStarted, error) {
	out, err := s.wf.StartForYouTrackIssue(ctx, workflowapp.YouTrackIssueRun{ProjectID: r.ProjectID, IssueID: r.IssueID, Title: r.Title,
		Repository: r.Repository, Agent: r.Agent, Plan: r.Plan, Principal: r.Actor, RequestKey: r.RequestKey})
	var limit *workflow.LimitError
	if errors.As(err, &limit) {
		return integrationsapp.IssueStarted{}, integrationsapp.ErrStartLimit
	}
	if errors.Is(err, workflowapp.ErrPlannerUnavailable) {
		return integrationsapp.IssueStarted{}, integrationsapp.ErrPlannerUnavailable
	}
	// What the Owner asked to be asked about stays so when the issue runs again, as on the built-in board.
	if err == nil && out.Replaced != "" && s.trk.Runs != nil && s.trk.Runs.CarryHold != nil {
		err = s.trk.Runs.CarryHold(ctx, out.Replaced, out.TaskID)
	}
	if err != nil {
		return integrationsapp.IssueStarted{}, err
	}
	return integrationsapp.IssueStarted{TaskID: out.TaskID, Created: out.Created, Planned: out.Planned, Active: out.Active, Waits: out.Waits,
		Replaced: out.Replaced, Again: out.Again}, nil
}

func (s issueStarter) AgentOffers(ctx context.Context, projectID string) ([]integrationsapp.AgentOffer, error) {
	list, err := s.wf.AgentOffers(ctx, projectID, routing.Agents, s.signedOut)
	if err != nil {
		return nil, err
	}
	out := make([]integrationsapp.AgentOffer, 0, len(list))
	for _, o := range list {
		out = append(out, integrationsapp.AgentOffer{Agent: o.Agent, Available: o.Available, Reason: o.Reason})
	}
	return out, nil
}

func (s issueStarter) signedOut(runnerID, agent string) bool {
	if s.clis == nil {
		return false
	}
	st, ok := s.clis.Latest(runnerID)
	return ok && slices.ContainsFunc(st.Status.CLIs, func(c protocol.CLIState) bool { return c.Name == agent && c.Login == protocol.LoginSignedOut })
}

// issueWork tells the integrations context what the agents do with a project's YouTrack issues.
type issueWork struct {
	tasks interface {
		YouTrackIssueTasks(ctx context.Context, projectID string) (map[string]workflowapp.LocalIssueTask, error)
	}
	blockers *trackerapp.Blockers
}

func (w issueWork) IssueWork(ctx context.Context, projectID string) (map[string]integrationsapp.IssueWork, error) {
	tasks, err := w.tasks.YouTrackIssueTasks(ctx, projectID)
	if err != nil || len(tasks) == 0 {
		return nil, err
	}
	held, err := w.blockers.OnIssues(ctx, projectID)
	if err != nil {
		return nil, err
	}
	out := make(map[string]integrationsapp.IssueWork, len(tasks))
	for id, t := range tasks {
		x := integrationsapp.IssueWork{Task: integrationsapp.IssueTask{ID: t.TaskID, State: string(t.State), BlockReason: string(t.BlockReason)}}
		for _, b := range held[id] {
			if b.TaskID == t.TaskID {
				x.Blockers = append(x.Blockers, integrationsapp.IssueBlocker{Kind: string(b.Kind), Action: string(b.Action), WhoKind: b.Who.Kind,
					WhoID: b.Who.ID, WhoLabel: b.Who.Label, Since: b.Since})
			}
		}
		out[id] = x
	}
	return out, nil
}

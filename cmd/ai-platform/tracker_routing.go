package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/server"
	trackerhttp "github.com/tr1gl1de/kindevai/internal/tracker/adapters/httpapi"
	trackerwf "github.com/tr1gl1de/kindevai/internal/tracker/adapters/workflow"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// trackerRouter routes the workflow's write-back and planner context by the task's issue provider (KIN-242, RFC KB
// KIN-A-34 §3.2): a YouTrack issue goes to the integrations context (outbox writes, the context read from YouTrack)
// unless its project now uses the local tracker; a local card goes to the tracker context in the caller's
// transaction, only while its project uses the local tracker. A project without tracker settings keeps the
// YouTrack behaviour (settings are created lazily, KIN-241).
type trackerRouter struct {
	youtrack        workflowapp.IssueSync          // nil: the YouTrack write-back is off
	youtrackContext workflowapp.IssueContextSource // nil: the planner reads no YouTrack context
	local           *trackerapp.AgentSync          // nil: local cards are not written back
}

var (
	_ workflowapp.IssueSync          = trackerRouter{}
	_ workflowapp.IssueContextSource = trackerRouter{}
)

// provider is the project's tracker provider; "" when it has no settings (yet).
func (r trackerRouter) provider(ctx context.Context, projectID string) (tracker.Provider, error) {
	if r.local == nil {
		return "", nil
	}
	st, err := r.local.Repo.Settings(ctx, projectID)
	if errors.Is(err, tracker.ErrNotFound) {
		return "", nil
	}
	return st.Provider, err
}

// route picks the write-back for the issue: the YouTrack one, the local one (local true), or none.
func (r trackerRouter) route(ctx context.Context, projectID string, issue workflow.IssueRef) (yt bool, local bool, err error) {
	p, err := r.provider(ctx, projectID)
	switch {
	case err != nil && issue.Provider == workflow.IssueProviderYouTrack:
		p = "" // a tracker read error never stops the YouTrack write-back (its behaviour stays as before)
	case err != nil:
		return false, false, err
	}
	switch issue.Provider {
	case workflow.IssueProviderYouTrack:
		return r.youtrack != nil && p != tracker.ProviderLocal, false, nil
	case workflow.IssueProviderLocal:
		return false, r.local != nil && p == tracker.ProviderLocal, nil
	}
	return false, false, nil
}

func (r trackerRouter) Comment(ctx context.Context, key, taskID, projectID string, issue workflow.IssueRef, text string) error {
	yt, local, err := r.route(ctx, projectID, issue)
	switch {
	case err != nil:
		return err
	case yt:
		return r.youtrack.Comment(ctx, key, taskID, projectID, issue, text)
	case local:
		return r.local.Comment(ctx, projectID, issue.Key, taskID, text)
	}
	return nil
}

func (r trackerRouter) State(ctx context.Context, key, taskID, projectID string, issue workflow.IssueRef, taskState string) error {
	yt, local, err := r.route(ctx, projectID, issue)
	switch {
	case err != nil:
		return err
	case yt:
		return r.youtrack.State(ctx, key, taskID, projectID, issue, taskState)
	case local:
		return r.local.TaskState(ctx, projectID, issue.Key, taskState)
	}
	return nil
}

// Article writes a documentation section: to the YouTrack Knowledge Base, or, for a local card (no Knowledge
// Base), as an agent comment naming the article and section.
func (r trackerRouter) Article(ctx context.Context, key, taskID, projectID string, issue workflow.IssueRef, articleID,
	section, content string) error {
	yt, local, err := r.route(ctx, projectID, issue)
	switch {
	case err != nil:
		return err
	case yt:
		return r.youtrack.Article(ctx, key, taskID, projectID, issue, articleID, section, content)
	case local:
		text := fmt.Sprintf("Documentation for %s — %s:\n\n%s", strings.TrimSpace(articleID), strings.TrimSpace(section),
			content)
		return r.local.Comment(ctx, projectID, issue.Key, taskID, text)
	}
	return nil
}

// OwnArticles limits what goes to the YouTrack Knowledge Base; a local card's "article" is only a comment on it.
func (r trackerRouter) OwnArticles(ctx context.Context, projectID string, issue workflow.IssueRef,
	ids []string) ([]string, error) {
	yt, _, err := r.route(ctx, projectID, issue)
	if err != nil || !yt {
		return ids, err
	}
	return r.youtrack.OwnArticles(ctx, projectID, issue, ids)
}

// Publication is the YouTrack write-back's state (local writes are in the task's transaction: nothing pending).
func (r trackerRouter) Publication(ctx context.Context, taskID string) (workflowapp.Publication, error) {
	if r.youtrack == nil {
		return workflowapp.Publication{}, nil
	}
	return r.youtrack.Publication(ctx, taskID)
}

// IssueContext reads the planner's context: from YouTrack (the outbox handler) or from the local card.
func (r trackerRouter) IssueContext(ctx context.Context, projectID string, issue workflow.IssueRef) (workflow.PlanningContext, error) {
	switch issue.Provider {
	case workflow.IssueProviderYouTrack:
		if r.youtrackContext == nil {
			return workflow.PlanningContext{}, fmt.Errorf("%w: YouTrack is not connected", workflowapp.ErrContextUnavailable)
		}
		return r.youtrackContext.IssueContext(ctx, projectID, issue)
	case workflow.IssueProviderLocal:
		if _, local, err := r.route(ctx, projectID, issue); err != nil || !local {
			return workflow.PlanningContext{}, errors.Join(err, workflowapp.ErrContextUnavailable)
		}
		text, err := r.local.Context(ctx, projectID, issue.Key)
		if errors.Is(err, tracker.ErrNotFound) {
			return workflow.PlanningContext{}, fmt.Errorf("%w: the card is gone", workflowapp.ErrContextUnavailable)
		}
		return workflow.PlanningContext{IssueText: text}, err
	}
	return workflow.PlanningContext{}, workflowapp.ErrContextUnavailable
}

// wireTrackerWorkflow joins the tracker and the workflow (KIN-242): cards show and start their workflow task (Run
// with agent, the auto-run column, cancel on a confirmed move), the provider switch sees the active tasks, and the
// workflow writes back to local cards. Call it after wireWriteBack, wirePlanner and wireDemoWriteBack. It returns
// the Run with agent route.
func wireTrackerWorkflow(trk *trackerModule, wf *workflowapp.Service, logger *slog.Logger) server.Module {
	adapter := trackerwf.Adapter{WF: wf, Cancel: func(ctx context.Context, p auth.Principal, taskID, reason string) error {
		_, err := wf.CancelTaskAs(ctx, p, taskID, reason)
		return err
	}}
	svc := trk.Service
	runs := &trackerapp.Runs{Repo: svc.Repo, Access: svc.Access, Audit: svc.Audit, Workflow: adapter, Tx: svc.Tx}
	svc.Workflow, svc.Runs, trk.Runs = adapter, runs, runs
	wf.Cards = trackerwf.Cards{Tracker: svc} // KIN-296: Tasks -> New task
	svc.Repositories = wf.Projects           // KIN-325: a card may name the repository to start in
	wireTrackerRouting(wf, &trackerapp.AgentSync{Repo: svc.Repo, NewID: svc.NewID, Now: svc.Now})
	return &trackerhttp.RunHandler{Runs: runs, Logger: logger}
}

// wireTrackerRouting routes the workflow's write-back and planner context by provider. Call it after
// wireWriteBack, wirePlanner and wireDemoWriteBack (they set the YouTrack sides it wraps). local nil: local cards
// get no write-back (the tracker is not wired).
func wireTrackerRouting(wf *workflowapp.Service, local *trackerapp.AgentSync) {
	r := trackerRouter{youtrack: wf.IssueSync, youtrackContext: wf.IssueContext, local: local}
	if r.youtrack != nil || local != nil {
		wf.IssueSync = r
	}
	if r.youtrackContext != nil || local != nil {
		wf.IssueContext = r
	}
}

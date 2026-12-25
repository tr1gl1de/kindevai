package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	orchapp "github.com/tr1gl1de/kindevai/internal/orchestrator/app"
	orchdomain "github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// The orchestrator and the project's tracker (KIN-650): the reads and writes are the agents' operations of KIN-647 and
// KIN-649, called as the person who wrote and reaching the chat's project alone; a start is the board's own "run with
// agent". Nothing here is called inside a transaction (orchestrator/app/tracker.go).

// How long a start waits for a task just created to reach the panel's copy of YouTrack.
const (
	orchestratorCopyWait  = 30 * time.Second
	orchestratorCopyEvery = 2 * time.Second
)

// orchestratorBoardPages bounds the tasks a run knows of the tracker: the newest changed ones.
const orchestratorBoardPages = 4

// wireOrchestratorTracker gives the orchestrator the tracker. Call it after wireTrackerWorkflow and newYouTrackBoards.
func wireOrchestratorTracker(runs *orchapp.Runs, svc *orchapp.Service, trk *trackerModule, integ *integrationsModule) {
	t := orchestratorTracker{trk: trk, integ: integ}
	runs.Tracker = t
	svc.Issues = t
	svc.Executor = orchestratorTrackerExecutor{tracker: t, rest: svc.Executor}
}

type orchestratorTracker struct {
	trk   *trackerModule
	integ *integrationsModule
}

// call runs one of the tracker's operations within the chat's reach: this project.
func orchestratorCall[T any](ctx context.Context, t orchestratorTracker, actor auth.Principal, projectID, name string, args map[string]any) (T, error) {
	var none T
	ops := t.trk.TaskReads.Operations()
	i := slices.IndexFunc(ops, func(o integrationsapp.Operation) bool { return o.Name == name })
	if i < 0 {
		return none, fmt.Errorf("orchestrator: no operation %q", name)
	}
	args["projectId"] = projectID
	raw, err := json.Marshal(args)
	if err != nil {
		return none, err
	}
	out, err := ops[i].Call(ctx, actor, func(id string) bool { return id == projectID }, raw)
	if err != nil {
		return none, err
	}
	v, ok := out.(T)
	if !ok {
		return none, fmt.Errorf("orchestrator: %s answered %T", name, out)
	}
	return v, nil
}

func trackerTask(b integrationsapp.TaskBrief) orchdomain.TrackerTask {
	t := orchdomain.TrackerTask{Key: b.Key, Title: b.Title, Stage: b.Stage, Priority: b.Priority, Assignee: b.Assignee,
		Resolved: b.Resolved, Restricted: b.Restricted}
	if b.Agent != nil {
		t.Agent, t.WaitsFor = b.Agent.State, b.Agent.WaitsFor
	}
	// The chat is shared: what only some people see is named by its key alone.
	if t.Restricted {
		t.Title, t.Assignee, t.WaitsFor = "", "", nil
	}
	return t
}

// Board implements orchapp.Tracker.
func (t orchestratorTracker) Board(ctx context.Context, actor auth.Principal, projectID string) (orchdomain.TrackerBoard, error) {
	return t.board(ctx, actor, projectID, orchestratorBoardPages)
}

// Glance implements orchapp.Glancer: one page, so that a main chat over many projects stays within the bound on reads.
func (t orchestratorTracker) Glance(ctx context.Context, actor auth.Principal, projectID string) (orchdomain.TrackerBoard, error) {
	return t.board(ctx, actor, projectID, 1)
}

func (t orchestratorTracker) board(ctx context.Context, actor auth.Principal, projectID string, pages int) (orchdomain.TrackerBoard, error) {
	var out orchdomain.TrackerBoard
	for range pages {
		list, err := orchestratorCall[integrationsapp.TaskList](ctx, t, actor, projectID, "tracker_list", map[string]any{"offset": len(out.Tasks)})
		if err != nil {
			return out, err
		}
		out.Stages, out.Closing, out.Total, out.Truncated = list.Stages, list.Closing, list.Total, list.Truncated
		for _, b := range list.Tasks {
			out.Tasks = append(out.Tasks, trackerTask(b))
		}
		if len(list.Tasks) == 0 || len(out.Tasks) >= list.Total {
			break
		}
	}
	out.Truncated = out.Truncated || len(out.Tasks) < out.Total
	return out, nil
}

// Task implements orchapp.Tracker: restricted comments, and every text of a restricted task, stay out.
func (t orchestratorTracker) Task(ctx context.Context, actor auth.Principal, projectID, key string) (orchdomain.TrackerTask, error) {
	v, err := orchestratorCall[integrationsapp.TaskView](ctx, t, actor, projectID, "tracker_task", map[string]any{"key": key})
	if err != nil {
		return orchdomain.TrackerTask{}, err
	}
	return runTask(v), nil
}

func runTask(v integrationsapp.TaskView) orchdomain.TrackerTask {
	out := trackerTask(v.TaskBrief)
	if out.Restricted {
		return out
	}
	out.Description, out.CommentsOmitted = v.Description, v.CommentsOmitted
	withheld := 0
	for _, c := range v.Comments {
		if c.Restricted {
			withheld++
			continue
		}
		out.Comments = append(out.Comments, orchdomain.TrackerComment{Author: c.Author, Text: c.Text})
	}
	if withheld > 0 {
		out.Comments = append(out.Comments, orchdomain.TrackerComment{Author: "platform",
			Text: fmt.Sprintf("%d comments only some people see are not given here; they are in the tracker.", withheld)})
	}
	if v.Reading {
		out.Problem = "the tracker has not answered yet, ask again"
	}
	return out
}

// Describe implements orchapp.Issues: titles as this person may see them, and the YouTrack page.
func (t orchestratorTracker) Describe(ctx context.Context, actor auth.Principal, projectID string, keys []string) (map[string]orchdomain.IssueRef, error) {
	found, err := t.trk.TaskReads.Briefs(ctx, actor, projectID, keys)
	if err != nil || len(found) == 0 {
		return nil, err
	}
	base := ""
	if yt, err := t.youTrack(ctx, actor, projectID); err != nil {
		return nil, err
	} else if yt {
		c, err := t.integ.Service.Store.YouTrack(ctx)
		if err != nil {
			return nil, err
		}
		base = strings.TrimRight(c.BaseURL, "/")
	}
	out := map[string]orchdomain.IssueRef{}
	for key, b := range found {
		ref := orchdomain.IssueRef{Key: b.Key, Title: b.Title}
		if base != "" {
			ref.URL = base + "/issue/" + b.Key
		}
		out[key] = ref
	}
	return out, nil
}

func (t orchestratorTracker) youTrack(ctx context.Context, actor auth.Principal, projectID string) (bool, error) {
	st, err := t.trk.Service.Settings(ctx, trackerActor(actor), projectID)
	if err != nil {
		return false, err
	}
	return st.Settings.Provider != tracker.ProviderLocal, nil
}

// orchestratorTrackerExecutor runs the tracker's actions and leaves the others to rest.
type orchestratorTrackerExecutor struct {
	tracker orchestratorTracker
	rest    orchapp.Executor
}

func (e orchestratorTrackerExecutor) Execute(ctx context.Context, actionID, projectID string, actor auth.Principal,
	a orchdomain.Action) (orchdomain.Outcome, error) {
	if !a.Type.Tracker() {
		return e.rest.Execute(ctx, actionID, projectID, actor, a)
	}
	// A person who confirmed the card was shown the text, so a quote of something restricted is theirs to make.
	if orchapp.Confirmed(ctx) {
		ctx = integrationsapp.ConfirmRestrictedCopy(ctx)
	}
	if a.Type == orchdomain.ActionStartTask {
		out, err := e.start(ctx, actionID, projectID, actor, a.Key)
		if err != nil {
			return trackerRefusal(out, err)
		}
		return out, nil
	}
	name, args := "tracker_set_stage", map[string]any{"key": a.Key, "stage": a.Stage}
	switch a.Type {
	case orchdomain.ActionCreateIssue:
		name, args = "tracker_create", map[string]any{"title": a.Title, "description": a.Text, "requestKey": actionID}
	case orchdomain.ActionCommentIssue:
		name, args = "tracker_comment", map[string]any{"key": a.Key, "text": a.Text, "requestKey": actionID}
	}
	res, err := orchestratorCall[integrationsapp.TaskWriteResult](ctx, e.tracker, actor, projectID, name, args)
	if err != nil {
		return trackerRefusal(orchdomain.Outcome{}, err)
	}
	switch res.Status {
	case integrations.AgentRefused:
		text := strings.TrimSpace("the tracker refused it: " + res.Reason + " " + res.Detail)
		return orchdomain.Outcome{Text: text}, &orchdomain.ExecError{Reason: orchdomain.ReasonExecuteFailed,
			Err: fmt.Errorf("%w: %s", orchdomain.ErrRefused, res.Reason)}
	case integrations.AgentQueued:
		// A move is not repeated later (it could undo a person's own), so it is not left to the recovery.
		if a.Type == orchdomain.ActionSetStage {
			return orchdomain.Outcome{Text: "the tracker has not confirmed it yet"}, nil
		}
		return orchdomain.Outcome{}, orchdomain.ErrQueued
	}
	if a.Type == orchdomain.ActionCreateIssue {
		return orchdomain.Outcome{Text: res.Key}, nil
	}
	return orchdomain.Outcome{}, nil
}

// start runs the agent on a task of the project, as its card's button does.
func (e orchestratorTrackerExecutor) start(ctx context.Context, actionID, projectID string, actor auth.Principal, key string) (orchdomain.Outcome, error) {
	var none orchdomain.Outcome
	t := e.tracker
	// The task as this person sees it: a key of another project or one they cannot see ends here.
	v, err := orchestratorCall[integrationsapp.TaskView](ctx, t, actor, projectID, "tracker_task", map[string]any{"key": key})
	for until := time.Now().Add(orchestratorCopyWait); orchapp.JustCreated(ctx) && errors.Is(err, integrations.ErrIssueNotFound) &&
		time.Now().Before(until); {
		select {
		case <-ctx.Done():
			return none, ctx.Err()
		case <-time.After(orchestratorCopyEvery):
		}
		v, err = orchestratorCall[integrationsapp.TaskView](ctx, t, actor, projectID, "tracker_task", map[string]any{"key": key})
	}
	if err != nil {
		return none, err
	}
	working := orchdomain.Outcome{Text: "the agent works on this task already"}
	if v.Agent != nil {
		working.TaskID = v.Agent.TaskID
	}
	yt, err := t.youTrack(ctx, actor, projectID)
	if err != nil {
		return none, err
	}
	if !yt {
		res, err := t.trk.Runs.Run(ctx, trackerActor(actor), v.Key, false, "")
		if errors.Is(err, trackerapp.ErrRunActive) {
			return working, nil
		}
		return orchdomain.Outcome{TaskID: res.TaskID}, err
	}
	if t.trk.YouTrackRuns == nil {
		return none, integrationsapp.ErrPlannerUnavailable
	}
	res, err := t.trk.YouTrackRuns.Run(ctx, actor, projectID, v.Key, "", "", actionID)
	switch {
	case err != nil:
		return none, err
	case res.Waits:
		return orchdomain.Outcome{TaskID: res.TaskID, Text: "the task waits for a project admin to plan it"}, nil
	case res.Active:
		return orchdomain.Outcome{TaskID: res.TaskID, Text: working.Text}, nil
	}
	return orchdomain.Outcome{TaskID: res.TaskID}, nil
}

// trackerRefusal words a refusal for the card: a reason code, and for what has none a short line of the platform's.
func trackerRefusal(out orchdomain.Outcome, err error) (orchdomain.Outcome, error) {
	var invalid *integrations.ValidationError
	var limit *trackerapp.StartLimitError
	var blocked *trackerapp.BlockedError
	reason := orchdomain.ReasonExecuteFailed
	switch {
	case errors.Is(err, integrations.ErrOtherProject):
		reason = orchdomain.ReasonOtherProject
	case errors.Is(err, integrations.ErrIssueNotFound):
		reason = orchdomain.ReasonForeignTask
	case errors.Is(err, integrations.ErrForbidden), errors.Is(err, integrations.ErrNotFound), errors.Is(err, trackerapp.ErrRunForbidden):
		reason = orchdomain.ReasonForbidden
	case errors.Is(err, integrationsapp.ErrWritesLimited), errors.Is(err, integrationsapp.ErrReadsLimited),
		errors.Is(err, integrationsapp.ErrStartLimit), errors.As(err, &limit):
		reason = orchdomain.ReasonRateLimited
	case errors.As(err, &invalid):
		out.Text = invalid.Field + ": " + invalid.Code
	case errors.As(err, &blocked):
		out.Text = "blocked by " + strings.Join(blocked.Keys, ", ")
	case errors.Is(err, integrationsapp.ErrWritesOff), errors.Is(err, integrationsapp.ErrBoardClosed),
		errors.Is(err, integrationsapp.ErrPlannerUnavailable), errors.Is(err, integrations.ErrNotBound),
		errors.Is(err, integrations.ErrLocalTracker), errors.Is(err, trackerapp.ErrAgentUnavailable):
		out.Text = err.Error()
	default:
		return out, err // a failure, not a refusal
	}
	return out, &orchdomain.ExecError{Reason: reason, Err: fmt.Errorf("%w: %w", orchdomain.ErrRefused, err)}
}

// Package panel gives the operations the panel: the projects and workflow application services, as the web UI uses them.
package panel

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"github.com/tr1gl1de/kindevai/internal/operations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// channelMCP names MCP in the record of a decision answer.
const channelMCP = "mcp"

// Panel implements app.Panel.
type Panel struct {
	ProjectsService *projectsapp.Service
	Workflow        *workflowapp.Service
}

// Projects implements app.Panel.
func (a *Panel) Projects(ctx context.Context, p auth.Principal) ([]app.Project, error) {
	vs, err := a.ProjectsService.List(ctx, projects.Actor{UserID: p.UserID, Login: p.Login, Owner: p.Owner})
	if err != nil {
		return nil, refusal(err)
	}
	out := make([]app.Project, 0, len(vs))
	for _, v := range vs {
		out = append(out, app.Project{ID: v.Project.ID, Name: string(v.Project.Name), Role: v.MyRole})
	}
	return out, nil
}

// Tasks implements app.Panel.
func (a *Panel) Tasks(ctx context.Context, p auth.Principal, projectID string, states []string, cursor string, limit int) ([]app.Task, string, error) {
	q := workflowapp.TaskQuery{ProjectID: projectID, Cursor: cursor}
	for _, s := range states {
		q.States = append(q.States, domain.TaskState(s))
	}
	l, err := a.Workflow.ListTasks(ctx, p, q)
	if err != nil {
		return nil, "", refusal(err)
	}
	next := l.Next
	if len(l.Tasks) > limit {
		l.Tasks = l.Tasks[:limit]
		last := l.Tasks[limit-1].Task
		next = workflowapp.TaskCursor{CreatedAt: last.CreatedAt, ID: last.ID}.String()
	}
	out := make([]app.Task, 0, len(l.Tasks))
	for _, it := range l.Tasks {
		out = append(out, task(it.Task))
	}
	return out, next, nil
}

// Grouped implements app.Panel by the task list's own groups.
func (a *Panel) Grouped(ctx context.Context, p auth.Principal, projectID, group string, limit int) ([]app.Task, bool, error) {
	l, err := a.Workflow.ListTasks(ctx, p, workflowapp.TaskQuery{ProjectID: projectID, Group: domain.OwnerState(group)})
	if err != nil {
		return nil, false, refusal(err)
	}
	more := l.Truncated || len(l.Tasks) > limit
	out := []app.Task{}
	for _, it := range l.Tasks[:min(len(l.Tasks), limit)] {
		out = append(out, task(it.Task))
	}
	return out, more, nil
}

// Raise implements app.Panel.
func (a *Panel) Raise(ctx context.Context, p auth.Principal, taskID string) error {
	_, err := a.Workflow.RaiseTaskAs(ctx, p, taskID)
	return refusal(err)
}

// Pin implements app.Panel.
func (a *Panel) Pin(ctx context.Context, p auth.Principal, taskID string) error {
	_, err := a.Workflow.PinTaskAs(ctx, p, taskID)
	return refusal(err)
}

// Unpin implements app.Panel.
func (a *Panel) Unpin(ctx context.Context, p auth.Principal, taskID string) error {
	_, err := a.Workflow.UnpinTaskAs(ctx, p, taskID)
	return refusal(err)
}

// ProjectOf implements app.Panel.
func (a *Panel) ProjectOf(ctx context.Context, taskID string) (string, error) {
	t, err := a.Workflow.Task(ctx, taskID)
	if err != nil {
		return "", refusal(err)
	}
	return t.ProjectID, nil
}

// Task implements app.Panel.
func (a *Panel) Task(ctx context.Context, p auth.Principal, taskID string) (app.TaskDetail, error) {
	d, err := a.Workflow.TaskDetail(ctx, p, taskID)
	if err != nil {
		return app.TaskDetail{}, refusal(err)
	}
	out := app.TaskDetail{Task: task(d.Task), Description: d.Description, Steps: []app.Step{}, WaitingFor: []string{},
		Questions: []app.Question{}, PullRequests: []app.PullRequest{}}
	var risk domain.Risk
	if d.Revision != nil {
		risk = d.Revision.Risk()
		out.PlanRisk = string(risk)
	}
	if e := d.Execution; e != nil {
		out.RunState = string(e.State)
		for _, s := range e.Steps {
			out.Steps = append(out.Steps, app.Step{Key: s.Key, Title: s.Title, State: string(s.State),
				WaitReason: string(s.WaitReason), Reason: s.Reason})
		}
	}
	for _, g := range d.ChangeSet {
		if g.PRURL != "" {
			out.PullRequests = append(out.PullRequests, app.PullRequest{Repository: g.Repository, URL: g.PRURL,
				Number: g.PRNumber, State: string(g.State), CI: string(g.CI)})
		}
	}
	ds, err := a.Workflow.TaskDecisions(ctx, p, taskID)
	if err != nil && !errors.Is(err, workflowapp.ErrDecisionsUnavailable) {
		return app.TaskDetail{}, refusal(err)
	}
	for _, q := range ds.Decisions {
		if q.State != domain.DecisionOpen {
			continue
		}
		v := app.Question{ID: q.ID, Question: q.Request.Question, Recommended: q.Request.Recommended, Options: []app.Option{},
			Answerable: ds.CanAnswer && !q.Planning() && q.Request.AnswerableInChat(risk)}
		for _, o := range q.Request.Options {
			v.Options = append(v.Options, app.Option{ID: o.ID, Label: o.Label})
		}
		out.Questions = append(out.Questions, v)
	}
	if d.Task.State == domain.TaskAwaitingApproval {
		out.WaitingFor = append(out.WaitingFor, "a person's approval of the plan, in the panel")
	}
	if len(out.Questions) > 0 {
		out.WaitingFor = append(out.WaitingFor, "an answer to the agent's question")
	}
	switch talk, err := a.Workflow.TaskTalk(ctx, p, taskID); {
	case err == nil:
		if slices.ContainsFunc(talk.Modes, func(m workflowapp.TalkMode) bool { return m.Because == domain.TalkMergeWaits }) {
			out.WaitingFor = append(out.WaitingFor, "a person's decision on the merge, in the panel")
		}
	case !errors.Is(err, workflowapp.ErrTaskChatUnavailable):
		return app.TaskDetail{}, refusal(err)
	}
	if d.Task.State == domain.TaskBlocked {
		out.WaitingFor = append(out.WaitingFor, "the task is blocked: "+string(d.Task.BlockReason))
	}
	if d.Task.Paused {
		out.WaitingFor = append(out.WaitingFor, "the task is paused")
	}
	return out, nil
}

// Messages implements app.Panel: questions and answers, the plan discussion and notes to the agent, in one thread.
func (a *Panel) Messages(ctx context.Context, p auth.Principal, taskID string, limit int) ([]app.Message, bool, error) {
	out := []app.Message{}
	earlier := false
	from := func(r domain.MessageRole) string {
		switch r {
		case domain.RoleUser:
			return "user"
		case domain.RoleAssistant:
			return "agent"
		}
		return "system"
	}
	chat, err := a.Workflow.TaskChat(ctx, p, taskID)
	switch {
	case err == nil:
		earlier = chat.Earlier
		for _, e := range chat.Messages {
			kind := "answer"
			if e.Message.Role == domain.RoleUser {
				kind = "question"
			}
			out = append(out, app.Message{Kind: kind, From: from(e.Message.Role), Text: e.Message.Text, CreatedAt: e.Message.CreatedAt})
		}
	case !errors.Is(err, workflowapp.ErrTaskChatUnavailable):
		return nil, false, refusal(err)
	}
	plan, err := a.Workflow.ReadPlanDiscussion(ctx, p, taskID)
	switch {
	case err == nil:
		earlier = earlier || plan.Earlier
		for _, m := range plan.Messages {
			if m.Text != "" {
				out = append(out, app.Message{Kind: "plan", From: from(m.Role), Text: m.Text, CreatedAt: m.CreatedAt})
			}
		}
	case !errors.Is(err, workflowapp.ErrDiscussionUnavailable):
		return nil, false, refusal(err)
	}
	notes, err := a.Workflow.TaskAgentNotes(ctx, p, taskID)
	switch {
	case err == nil:
		for _, n := range notes.Notes {
			out = append(out, app.Message{Kind: "note", From: "user", Text: n.Note.Text, CreatedAt: n.Note.CreatedAt})
		}
	case !errors.Is(err, workflowapp.ErrAgentNotesUnavailable):
		return nil, false, refusal(err)
	}
	slices.SortStableFunc(out, func(x, y app.Message) int { return x.CreatedAt.Compare(y.CreatedAt) })
	if len(out) > limit {
		out, earlier = out[len(out)-limit:], true
	}
	return out, earlier, nil
}

// CreateTask implements app.Panel.
func (a *Panel) CreateTask(ctx context.Context, p auth.Principal, t app.NewTask) (app.Task, error) {
	got, err := a.Workflow.CreateTaskAs(ctx, p, workflowapp.ManualTask{ProjectID: t.ProjectID, Title: t.Title,
		Description: t.Description, Repository: t.Repository, RequestKey: t.RequestKey})
	if err != nil {
		return app.Task{}, refusal(err)
	}
	return task(got), nil
}

// Send implements app.Panel: what the task takes now, never an interrupt (stopping needs a person's confirmation in
// the panel, or stop_task).
func (a *Panel) Send(ctx context.Context, p auth.Principal, taskID, kind, text, requestKey string) (string, error) {
	as := domain.TalkKind(kind)
	if kind == "" {
		talk, err := a.Workflow.TaskTalk(ctx, p, taskID)
		if err != nil {
			return "", refusal(err)
		}
		as = talk.Kind
		if as == domain.TalkInterrupt {
			as = domain.TalkQuestion
			if slices.ContainsFunc(talk.Modes, func(m workflowapp.TalkMode) bool { return m.Kind == domain.TalkNote && m.Because == "" }) {
				as = domain.TalkNote
			}
		}
		if as == domain.TalkNone {
			return "", app.Refuse("this task takes no messages from you")
		}
	}
	said, err := a.Workflow.SayInTalk(ctx, p, taskID, as, text, requestKey)
	if err != nil {
		return "", refusal(err)
	}
	return string(said.Kind), nil
}

// Answer implements app.Panel through the rule of answers given outside the app: a choice of an L0/L1 plan only.
func (a *Panel) Answer(ctx context.Context, p auth.Principal, taskID, questionID, option string) error {
	ds, err := a.Workflow.TaskDecisions(ctx, p, taskID)
	if err != nil {
		return refusal(err)
	}
	i := slices.IndexFunc(ds.Decisions, func(d domain.Decision) bool { return d.ID == questionID })
	if i < 0 {
		return app.ErrNotFound
	}
	n := slices.IndexFunc(ds.Decisions[i].Request.Options, func(o domain.DecisionOption) bool { return o.ID == option })
	if n < 0 {
		return app.Refuse("the question does not offer this option")
	}
	_, _, err = a.Workflow.AnswerDecisionInChat(ctx, p, questionID, n, channelMCP, func(id string) bool { return id == option })
	return refusal(err)
}

// Stop implements app.Panel.
func (a *Panel) Stop(ctx context.Context, p auth.Principal, taskID string) error {
	_, err := a.Workflow.PauseTaskAs(ctx, p, taskID)
	return refusal(err)
}

// Continue implements app.Panel.
func (a *Panel) Continue(ctx context.Context, p auth.Principal, taskID string) error {
	_, err := a.Workflow.LiftPauseAs(ctx, p, taskID)
	return refusal(err)
}

func task(t domain.Task) app.Task {
	return app.Task{ID: t.ID, ProjectID: t.ProjectID, Title: t.Title, State: string(t.State), Reason: t.Reason.Detail,
		Paused: t.Paused, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
}

// Refusal words a workflow error as the operations do, for those defined outside this package.
func Refusal(err error) error { return refusal(err) }

// refusal words the errors a client may be told about; anything else stays internal.
func refusal(err error) error {
	var ve *domain.ValidationError
	var limit *domain.LimitError
	var moved *domain.TalkMoved
	switch {
	case err == nil:
		return nil
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, projects.ErrNotFound):
		return app.ErrNotFound
	case errors.Is(err, workflowapp.ErrMemberStartsOff):
		return app.Refuse("the Owner has not let this project's members start agents")
	case errors.Is(err, workflowapp.ErrNotYourTask):
		return app.Refuse("members work on the tasks they created")
	case errors.Is(err, workflowapp.ErrAnswerInApp):
		return app.Refuse("this question is answered in the panel")
	case errors.Is(err, workflowapp.ErrForbidden), errors.Is(err, projects.ErrForbidden):
		return app.Refuse("you may not do this")
	case errors.As(err, &moved):
		return app.Refuse("the task does not take this kind of message now; it would take: " + string(moved.Now))
	case errors.As(err, &limit):
		return app.Refuse("limit reached (" + limit.Code + "), retry in " + strconv.Itoa(int(limit.RetryAfter.Seconds())) + " s")
	case errors.As(err, &ve):
		return app.Refuse("invalid " + ve.Field + ": " + ve.Code)
	case errors.Is(err, domain.ErrInvalidTransition), errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrStaleRevision):
		return app.Refuse("the task's state does not allow this")
	case errors.Is(err, domain.ErrDecisionClosed), errors.Is(err, domain.ErrDecisionOption):
		return app.Refuse("the question is closed or does not offer this option")
	case errors.Is(err, workflowapp.ErrRequestKeyUsed):
		return app.Refuse("this requestKey was used for another message")
	case errors.Is(err, workflowapp.ErrBoardFull):
		return app.Refuse("the project has too many cards")
	}
	return err
}

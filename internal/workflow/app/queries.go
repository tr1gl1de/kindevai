package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// ErrForbidden: the caller may not see or change this project's tasks.
var ErrForbidden = errors.New("forbidden")

// Project roles as the projects context reports them.
const (
	RoleOwner        = "owner"
	RoleProjectAdmin = "project_admin"
)

// Access is the projects context's API as the task API needs it: the projects p may see, with p's role there
// (RoleOwner for the platform Owner).
type Access interface {
	Visible(ctx context.Context, p auth.Principal) (map[string]string, error)
	// Starter is an account's standing as somebody who starts agents in the project (KIN-384): the projects context's one
	// rule. The zero value is an account without a place there.
	Starter(ctx context.Context, projectID, userID string) (Starter, error)
}

// MaxTaskList bounds one task list response.
const MaxTaskList = 200

func (s *Service) visible(ctx context.Context, p auth.Principal) (map[string]string, error) {
	if s.Access == nil {
		return nil, errors.New("workflow: access not configured")
	}
	return s.Access.Visible(ctx, p)
}

// mayManage: the Owner or the project's admin.
func (s *Service) mayManage(ctx context.Context, p auth.Principal, projectID string) error {
	v, err := s.visible(ctx, p)
	if err != nil {
		return err
	}
	switch role, ok := v[projectID]; {
	case !ok:
		return domain.ErrNotFound
	case p.Owner || role == RoleOwner || role == RoleProjectAdmin:
		return nil
	}
	return ErrForbidden
}

// TaskQuery filters the task list: one project (empty: every visible one) and states (empty: all).
type TaskQuery struct {
	ProjectID string
	States    []domain.TaskState
}

// TaskListItem is a task in the list with its time.
type TaskListItem struct {
	Task domain.Task
	Time TaskTime
}

// TaskList is the task list: at most MaxTaskList tasks, newest first, and the agent time of every task the query
// selects (also beyond the limit). Truncated: the query selects more tasks than are listed.
type TaskList struct {
	Tasks     []TaskListItem
	Total     domain.AgentTime
	Truncated bool
}

// ListTasks returns the tasks p may see, newest first, with their agent time and the total for the query.
func (s *Service) ListTasks(ctx context.Context, p auth.Principal, q TaskQuery) (TaskList, error) {
	for _, st := range q.States {
		if !st.Valid() {
			return TaskList{}, &domain.ValidationError{Field: "state", Code: "state_unknown"}
		}
	}
	v, err := s.visible(ctx, p)
	if err != nil {
		return TaskList{}, err
	}
	f := TaskFilter{States: q.States}
	for id := range v {
		if q.ProjectID == "" || id == q.ProjectID {
			f.ProjectIDs = append(f.ProjectIDs, id)
		}
	}
	out := TaskList{Tasks: []TaskListItem{}, Total: domain.AgentTime{Status: domain.WorkNone}}
	if len(f.ProjectIDs) == 0 {
		return out, nil
	}
	slices.Sort(f.ProjectIDs)
	ts, err := s.Repo.ListTasks(ctx, f, MaxTaskList+1)
	if err != nil {
		return TaskList{}, err
	}
	if len(ts) > MaxTaskList {
		ts, out.Truncated = ts[:MaxTaskList], true
	}
	ids := make([]string, 0, len(ts))
	for _, t := range ts {
		ids = append(ids, t.ID)
	}
	times, total, err := s.taskTimes(ctx, f, ids)
	if err != nil {
		return TaskList{}, err
	}
	for _, t := range ts {
		out.Tasks = append(out.Tasks, TaskListItem{Task: t, Time: times[t.ID]})
	}
	out.Total = total
	return out, nil
}

// TaskDetail is a task with its current plan revision and latest execution (nil when there is none).
type TaskDetail struct {
	Task      domain.Task
	Revision  *domain.PlanRevision
	Execution *domain.Execution
	Planning  *domain.PlanningRun // the latest planner run (KIN-34); nil when the task was never planned by AI
	CanManage bool
	// CanWork: p may start the agent on the task, answer the planner, cancel, retry and resume it (KIN-384): the managers,
	// and the member who created it. WhyNot says what is in the way of a member.
	CanWork bool
	// CanStop (KIN-551): p may pause and resume the task: the managers, and the member who created it, also after the
	// Owner stopped members' starts (as mayStop decides).
	CanStop bool
	WhyNot  WorkRefusal
	// StartedBy is the login of whoever started the agent last, or created the task before any start.
	StartedBy string
	// CanMergeWithoutCI: p may approve a merge without CI checks (KIN-113: the platform Owner only).
	CanMergeWithoutCI bool
	// AgentOnRetry: the steps whose refused conflict a retry hands to the agent at once (KIN-528).
	AgentOnRetry map[string]bool
	Time         TaskTime // over all the task's executions
	// ChangeSet is the task's published branches and their pull requests (KIN-36), oldest first.
	ChangeSet []domain.GitArtifact
	// Publication is the task's YouTrack write-back (KIN-38; nil without an issue or a write-back), Docs the
	// documentation decision of its latest completed run (nil when none).
	Publication *Publication
	Docs        *domain.DocsDecision
	// Artifacts are the files the task's attempts returned (KIN-131), newest first.
	Artifacts []domain.Artifact
	// Description and Files are what the person gave with the task (KIN-368). A card's task has no Files here (they are on
	// the card) and the text its plan was made from, the card's of today before that; an issue in YouTrack is not shown: not everyone may read it there.
	Description string
	Files       []domain.Attachment
	CanAddFiles bool
}

// TaskDetail returns a task p may see (domain.ErrNotFound otherwise).
func (s *Service) TaskDetail(ctx context.Context, p auth.Principal, id string) (TaskDetail, error) {
	t, err := s.Repo.Task(ctx, id)
	if err != nil {
		return TaskDetail{}, err
	}
	v, err := s.visible(ctx, p)
	if err != nil {
		return TaskDetail{}, err
	}
	role, ok := v[t.ProjectID]
	if !ok {
		return TaskDetail{}, domain.ErrNotFound
	}
	if t.Paused, err = s.Repo.TaskPaused(ctx, t.ID); err != nil {
		return TaskDetail{}, err
	}
	if t.Pinned, err = s.Repo.TaskPinned(ctx, t.ID); err != nil {
		return TaskDetail{}, err
	}
	d := TaskDetail{Task: t, CanManage: p.Owner || role == RoleOwner || role == RoleProjectAdmin,
		CanMergeWithoutCI: p.Owner}
	if d.WhyNot, err = s.workRefusal(ctx, p, role, t); err != nil {
		return TaskDetail{}, err
	}
	d.CanWork = d.WhyNot == ""
	d.CanStop = d.CanManage || (t.CreatedBy != "" && t.CreatedBy == p.UserID)
	if t.PlanRevision > 0 {
		rev, err := s.Repo.Revision(ctx, t.ID, t.PlanRevision)
		if err != nil {
			return TaskDetail{}, err
		}
		d.Revision = &rev
	}
	e, err := s.Repo.LatestExecution(ctx, t.ID)
	switch {
	case err == nil:
		d.Execution = &e
	case !errors.Is(err, domain.ErrNotFound):
		return TaskDetail{}, err
	}
	if s.Planning != nil {
		run, err := s.Planning.LatestPlanRun(ctx, t.ID)
		switch {
		case err == nil:
			d.Planning = &run
		case !errors.Is(err, domain.ErrNotFound):
			return TaskDetail{}, err
		}
	}
	starter := t.CreatedBy
	if d.Planning != nil && d.Planning.CreatedBy != "" {
		starter = d.Planning.CreatedBy
	}
	if starter != "" {
		who, err := s.Access.Starter(ctx, t.ProjectID, starter)
		if err != nil {
			return TaskDetail{}, err
		}
		d.StartedBy = who.Login
	}
	times, _, err := s.taskTimes(ctx, TaskFilter{TaskIDs: []string{t.ID}}, []string{t.ID})
	if err != nil {
		return TaskDetail{}, err
	}
	d.Time = times[t.ID]
	if d.ChangeSet, err = s.TaskChangeSet(ctx, t.ID); err != nil {
		return TaskDetail{}, err
	}
	if d.AgentOnRetry, err = s.agentOnRetry(ctx, t, d.Execution, d.ChangeSet); err != nil {
		return TaskDetail{}, err
	}
	if s.IssueSync != nil && t.Issue().Provider == domain.IssueProviderYouTrack {
		pub, err := s.IssueSync.Publication(ctx, t.ID)
		if err != nil {
			return TaskDetail{}, err
		}
		d.Publication = &pub
	}
	if s.Docs != nil {
		docs, err := s.Docs.LatestDocs(ctx, t.ID)
		switch {
		case err == nil:
			d.Docs = &docs
		case !errors.Is(err, domain.ErrNotFound):
			return TaskDetail{}, err
		}
	}
	if d.Artifacts, err = s.taskArtifacts(ctx, t.ID); err != nil {
		return TaskDetail{}, err
	}
	if d.Description, err = s.Repo.TaskDescription(ctx, t.ID); err != nil {
		return TaskDetail{}, err
	}
	switch {
	case t.LocalIssueID == "":
	case d.Planning != nil:
		d.Description = d.Planning.Context.IssueText
		// With a plan, the text its steps are told (planRequest), not that of a later planner run that failed.
		switch run, err := s.Planning.LatestPlannedRun(ctx, t.ID); {
		case err == nil:
			d.Description = run.Context.IssueText
		case !errors.Is(err, domain.ErrNotFound):
			return TaskDetail{}, err
		}
	default: // not planned yet: the card as it is now
		d.Description = s.localIssueContext(ctx, t.ProjectID, t.Issue()).IssueText
	}
	if s.attachmentsOn() == nil && t.LocalIssueID == "" {
		if d.Files, err = s.Attachments.TaskFiles(ctx, t.ID); err != nil {
			return TaskDetail{}, err
		}
		d.CanAddFiles = d.CanWork && t.State == domain.TaskCreated
	}
	return d, nil
}

// TaskCards gives a manual task its card on the project's built-in board (KIN-296). It joins the caller's transaction
// and returns the card's id and key, or "" for a project whose tasks come from another tracker.
type TaskCards interface {
	CardForTask(ctx context.Context, p auth.Principal, t ManualTask) (issueID, issueKey string, err error)
}

// ErrBoardFull: the project's board takes no more cards (HTTP 409).
var ErrBoardFull = errors.New("the project's board is full")

// ManualTask is a task a person creates. Repository is where planning starts ("": the project's main one, KIN-325);
// Description is what they want (KIN-368, untrusted Markdown).
type ManualTask struct {
	ProjectID, Title, Description, Repository string
	// RequestKey is the form submission's key (KIN-397): a retry with it gets the task the first try created.
	RequestKey string
}

// CreateTaskAs creates a manual task in a project p may start agents in, with its card when the project uses the built-in
// board: the description is then the card's. Nothing starts by itself.
func (s *Service) CreateTaskAs(ctx context.Context, p auth.Principal, in ManualTask) (domain.Task, error) {
	if err := s.mayStart(ctx, p, in.ProjectID); err != nil {
		return domain.Task{}, err
	}
	var err error
	if in.Repository, err = s.chosenRepository(ctx, in.ProjectID, in.Repository); err != nil {
		return domain.Task{}, err
	}
	if in.Description, err = domain.TaskDescription(in.Description); err != nil {
		return domain.Task{}, err
	}
	if err := validRequestKey(in.RequestKey); err != nil {
		return domain.Task{}, err
	}
	var t domain.Task
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		var found bool
		if t, found, err = s.earlier(ctx, in.ProjectID, p.UserID, in.RequestKey); err != nil || found {
			return err
		}
		if t, err = s.newTask(ctx, in.ProjectID, in.Title, "", p.UserID); err != nil {
			return err
		}
		t.Repository, t.Description, t.RequestKey = in.Repository, in.Description, in.RequestKey
		if s.Cards != nil {
			card := in
			card.Title = t.Title
			if t.LocalIssueID, t.LocalIssueKey, err = s.Cards.CardForTask(ctx, p, card); err != nil {
				return fmt.Errorf("card of the task: %w", err)
			}
			if t.LocalIssueID != "" {
				t.Description = ""
			}
		}
		return s.Repo.CreateTask(ctx, &t)
	})
	if err != nil {
		return domain.Task{}, err
	}
	return t, nil
}

// CancelTaskAs cancels a task p manages or created (its running attempts get execution.cancel).
func (s *Service) CancelTaskAs(ctx context.Context, p auth.Principal, taskID, reason string) (domain.Task, error) {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return domain.Task{}, err
	}
	if err := s.mayStop(ctx, p, t); err != nil {
		return domain.Task{}, err
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		if t, err = s.CancelTask(ctx, taskID, reason); err != nil {
			return err
		}
		return s.record(ctx, auditapp.Entry{Actor: auditapp.UserActor(p), Kind: KindTaskCancelled, ProjectID: t.ProjectID,
			Subject: auditSubjectTaskPrefix + t.ID})
	})
	return t, err
}

// RetryTask plans a FAILED task again (the managers, or the member who created it): its current plan becomes the next revision, which
// the Policy Evaluator checks again (L2/L3 need a new approval), and the scheduler runs it like any new plan.
func (s *Service) RetryTask(ctx context.Context, p auth.Principal, taskID string) (domain.Task, error) {
	t, err := s.Repo.Task(ctx, taskID)
	if err != nil {
		return domain.Task{}, err
	}
	if err := s.mayWork(ctx, p, t); err != nil {
		return domain.Task{}, err
	}
	if t.State != domain.TaskFailed || t.PlanRevision == 0 {
		return domain.Task{}, fmt.Errorf("task %s is %s: retry: %w", t.ID, t.State, domain.ErrInvalidTransition)
	}
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		rev, err := s.Repo.Revision(ctx, t.ID, t.PlanRevision)
		if err != nil {
			return err
		}
		if err := s.starting(ctx, t, p.UserID); err != nil {
			return err
		}
		if _, err := s.StartAnalysis(ctx, t.ID); err != nil {
			return err
		}
		if err := s.recordStart(ctx, p, t, "retry"); err != nil {
			return err
		}
		_, err = s.SubmitPlan(ctx, t.ID, rev.Plan(), p.UserID)
		return err
	})
	if err != nil {
		return domain.Task{}, err
	}
	return s.Repo.Task(ctx, taskID)
}

func (s *Service) agentOnRetry(ctx context.Context, t domain.Task, e *domain.Execution, arts []domain.GitArtifact) (map[string]bool, error) {
	out := map[string]bool{}
	if e == nil || t.State != domain.TaskBlocked || t.BlockReason != domain.WaitCI {
		return out, nil
	}
	for _, a := range arts {
		if a.ExecutionID != e.ID || a.State != domain.ArtifactOpen || !conflictRefused(e, a) {
			continue
		}
		may, err := s.agentMayStart(ctx, t.ID, e, a)
		if err != nil {
			return nil, err
		}
		if may {
			out[a.StepID] = true
		}
	}
	return out, nil
}

package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// The task list (GET /api/tasks) and its groups of the owner's states (KIN-627).

// TaskHolds tells what holds the projects' tasks, as the blockers (KIN-244) see it: a task is a key when something
// holds it, true when that waits for a person. Trusted: the caller checked that its user sees the projects.
type TaskHolds interface {
	HeldTasks(ctx context.Context, projectIDs []string) (map[string]bool, error)
}

// TaskRelations counts the links of the tasks' tracker cards, by task id (KIN-688). Trusted: the caller listed the tasks
// for p; what p may not see of a tracker is not counted.
type TaskRelations interface {
	Relations(ctx context.Context, p auth.Principal, tasks []domain.Task) (map[string]domain.Relations, error)
}

// TaskStanding is what places a task in a group and in the list.
type TaskStanding struct {
	ID        string
	State     domain.TaskState
	Reason    domain.WaitReason
	CreatedAt time.Time
}

// TaskCursor is the last task of a page of the list.
type TaskCursor struct {
	CreatedAt time.Time
	ID        string
}

func (c TaskCursor) String() string { return c.CreatedAt.UTC().Format(time.RFC3339Nano) + "_" + c.ID }

func parseCursor(s string) (*TaskCursor, error) {
	if s == "" {
		return nil, nil
	}
	at, id, ok := strings.Cut(s, "_")
	t, err := time.Parse(time.RFC3339Nano, at)
	if !ok || id == "" || err != nil {
		return nil, &domain.ValidationError{Field: "cursor", Code: "cursor_invalid"}
	}
	return &TaskCursor{CreatedAt: t, ID: id}, nil
}

// newestFirst is the list's order.
func newestFirst(a, b TaskCursor) int {
	return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), strings.Compare(b.ID, a.ID))
}

// TaskQuery filters the task list: one project (empty: every visible one), the server's states (empty: all) and a
// group of the owner's states (empty: all). Cursor is a previous page's Next; Counts asks for the groups' sizes.
type TaskQuery struct {
	ProjectID string
	States    []domain.TaskState
	Group     domain.OwnerState
	Cursor    string
	Counts    bool
}

// TaskListItem is a task in the list with its time.
type TaskListItem struct {
	Task domain.Task
	Time TaskTime
	// Group is the task's group of the owner's states, told when the query derived the groups (a group or Counts):
	// the badge then says what the filter and the figures say. "" otherwise.
	Group domain.OwnerState
	// Relations is what the task's tracker card is linked with; zero when there is nothing to count or no card.
	Relations domain.Relations
}

// TaskList is a page of the task list: at most MaxTaskList tasks, newest first, and the agent time of every task the
// filter selects (also beyond the page). Truncated: more tasks follow this page, from Next. Counts (when asked for)
// are the groups' sizes over every task of the projects in scope, whatever the states and the group filter.
type TaskList struct {
	Tasks     []TaskListItem
	Total     domain.AgentTime
	Truncated bool
	Next      string
	Counts    map[domain.OwnerState]int
}

// ListTasks returns the tasks p may see, newest first, with their agent time and the total for the query.
func (s *Service) ListTasks(ctx context.Context, p auth.Principal, q TaskQuery) (TaskList, error) {
	for _, st := range q.States {
		if !st.Valid() {
			return TaskList{}, &domain.ValidationError{Field: "state", Code: "state_unknown"}
		}
	}
	if q.Group != "" && !q.Group.Valid() {
		return TaskList{}, &domain.ValidationError{Field: "group", Code: "group_unknown"}
	}
	before, err := parseCursor(q.Cursor)
	if err != nil {
		return TaskList{}, err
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
	if q.Counts {
		out.Counts = map[domain.OwnerState]int{}
	}
	if len(f.ProjectIDs) == 0 {
		return out, nil
	}
	slices.Sort(f.ProjectIDs)

	var open []placedTask
	if q.Counts || q.Group.ByHold() {
		if open, err = s.placeOpenTasks(ctx, f.ProjectIDs); err != nil {
			return TaskList{}, err
		}
	}
	if q.Counts {
		if err := s.countGroups(ctx, f.ProjectIDs, open, out.Counts); err != nil {
			return TaskList{}, err
		}
	}

	page := f // what the listed page is read with
	page.Before = before
	switch {
	case q.Group.ByHold():
		// The group is picked here, so the time is summed over its ids and the page is read by the ids of its part.
		f.TaskIDs = []string{}
		page.TaskIDs = []string{}
		for _, t := range open {
			if t.group != q.Group || len(q.States) > 0 && !slices.Contains(q.States, t.State) {
				continue
			}
			f.TaskIDs = append(f.TaskIDs, t.ID)
			if len(page.TaskIDs) <= MaxTaskList && (before == nil || newestFirst(*before, t.cursor()) < 0) {
				page.TaskIDs = append(page.TaskIDs, t.ID)
			}
		}
		if len(f.TaskIDs) == 0 { // an empty id list does not filter
			return out, nil
		}
		page.Before = nil
	case q.Group != "":
		states := q.Group.TaskStates()
		if len(q.States) > 0 {
			states = slices.DeleteFunc(states, func(st domain.TaskState) bool { return !slices.Contains(q.States, st) })
		}
		if len(states) == 0 {
			return out, nil
		}
		f.States, page.States = states, states
	}
	var ts []domain.Task
	if !q.Group.ByHold() || len(page.TaskIDs) > 0 {
		if ts, err = s.Repo.ListTasks(ctx, page, MaxTaskList+1); err != nil {
			return TaskList{}, err
		}
	}
	if len(ts) > MaxTaskList {
		ts, out.Truncated = ts[:MaxTaskList], true
		last := ts[len(ts)-1]
		out.Next = TaskCursor{CreatedAt: last.CreatedAt, ID: last.ID}.String()
	}
	ids := make([]string, 0, len(ts))
	for _, t := range ts {
		ids = append(ids, t.ID)
	}
	times, total, err := s.taskTimes(ctx, f, ids)
	if err != nil {
		return TaskList{}, err
	}
	var related map[string]domain.Relations
	if s.Relations != nil && len(ts) > 0 {
		if related, err = s.Relations.Relations(ctx, p, ts); err != nil {
			return TaskList{}, fmt.Errorf("task list: relations: %w", err)
		}
	}
	groups := make(map[string]domain.OwnerState, len(open))
	for _, t := range open {
		groups[t.ID] = t.group
	}
	for _, t := range ts {
		it := TaskListItem{Task: t, Time: times[t.ID], Group: q.Group, Relations: related[t.ID]}
		if it.Group == "" && q.Counts {
			var ok bool
			if it.Group, ok = groups[t.ID]; !ok { // over, or it moved on between the reads
				it.Group = domain.OwnerStateOf(t.State, t.BlockReason, domain.HoldNone)
			}
		}
		out.Tasks = append(out.Tasks, it)
	}
	out.Total = total
	return out, nil
}

type placedTask struct {
	TaskStanding
	group domain.OwnerState
}

func (t placedTask) cursor() TaskCursor { return TaskCursor{CreatedAt: t.CreatedAt, ID: t.ID} }

// overStates are the states nothing holds a task in: their group is the state's.
var overStates = []domain.TaskState{domain.TaskCompleted, domain.TaskFailed, domain.TaskCancelled}

// placeOpenTasks puts every task of the projects that is not over into its group, newest first: two reads and the
// blockers', whatever their number.
func (s *Service) placeOpenTasks(ctx context.Context, projectIDs []string) ([]placedTask, error) {
	var held map[string]bool
	if s.Holds != nil {
		var err error
		if held, err = s.Holds.HeldTasks(ctx, projectIDs); err != nil {
			return nil, fmt.Errorf("task list: holds: %w", err)
		}
	}
	open := slices.DeleteFunc(slices.Clone(domain.AllTaskStates), func(st domain.TaskState) bool { return slices.Contains(overStates, st) })
	standings, err := s.Repo.TaskStandings(ctx, projectIDs, open)
	if err != nil {
		return nil, err
	}
	out := make([]placedTask, 0, len(standings))
	for _, t := range standings {
		hold := domain.HoldNone
		if person, ok := held[t.ID]; ok {
			hold = domain.HoldSystem
			if person {
				hold = domain.HoldPerson
			}
		}
		out = append(out, placedTask{TaskStanding: t, group: domain.OwnerStateOf(t.State, t.Reason, hold)})
	}
	slices.SortFunc(out, func(a, b placedTask) int { return newestFirst(a.cursor(), b.cursor()) })
	return out, nil
}

func (s *Service) countGroups(ctx context.Context, projectIDs []string, open []placedTask, into map[domain.OwnerState]int) error {
	for _, t := range open {
		into[t.group]++
	}
	over, err := s.Repo.TaskCounts(ctx, projectIDs, overStates)
	if err != nil {
		return err
	}
	for st, n := range over {
		into[domain.OwnerStateOf(st, "", domain.HoldNone)] += n
	}
	return nil
}

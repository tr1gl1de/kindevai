package app

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Parallel starts (KIN-536, KB KIN-A-14): of the READY tasks the scheduler starts only the first wave of
// domain.PlanWaves per project — tasks that do not touch the same repository area (nor both change migrations) and
// fit the project's free runner slots next to the tasks already running. The others keep their place and are
// planned again on the next pass, so an overlapping task waits for the earlier one instead of failing.

// startableNow returns the entries that may start in this pass, in the start order. Paused tasks are left out.
func (s *Service) startableNow(ctx context.Context, ready []StartEntry, paused map[string]bool) ([]StartEntry, error) {
	if s.StartAllReady {
		return slices.DeleteFunc(slices.Clone(ready), func(r StartEntry) bool { return paused[r.ID] }), nil
	}
	type queued struct {
		entry StartEntry
		task  domain.Task
		wave  domain.WaveTask
	}
	var queue []queued
	for i, r := range ready {
		if paused[r.ID] {
			continue
		}
		t, err := s.Repo.Task(ctx, r.ID)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		// The rank is the priority of the planner: it orders the wave by the start order (card priority with ageing,
		// then FIFO), which the number alone would not.
		w := s.waveTask(ctx, t, rankBase+i)
		w.Priority = i
		queue = append(queue, queued{entry: r, task: t, wave: w})
	}
	if len(queue) == 0 {
		return nil, nil
	}
	running, err := s.Repo.ExecutionQueue(ctx)
	if err != nil {
		return nil, err
	}
	inFlight := map[string][]domain.WaveTask{} // project → running tasks
	for _, r := range running {
		e, err := s.Repo.Execution(ctx, r.ID)
		if errors.Is(err, domain.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		t, err := s.Repo.Task(ctx, e.TaskID)
		if err != nil {
			return nil, err
		}
		inFlight[t.ProjectID] = append(inFlight[t.ProjectID], s.waveTask(ctx, t, rankBase+len(ready)+len(inFlight[t.ProjectID])))
	}
	allowed := map[string]bool{}
	for _, project := range projectsOf(queue, func(q queued) string { return q.task.ProjectID }) {
		var tasks []domain.WaveTask
		for _, q := range queue {
			if q.task.ProjectID == project {
				tasks = append(tasks, q.wave)
			}
		}
		limit, err := s.taskSlots(ctx, project, len(tasks)+len(inFlight[project]))
		if err != nil {
			return nil, err
		}
		waves := domain.PlanWaves(tasks, inFlight[project], limit)
		if len(waves) == 0 {
			continue
		}
		for _, w := range waves[0] { // only the first wave is runnable now; the rest is planned again after it
			for _, q := range queue {
				if q.task.ProjectID == project && q.wave.Number == w.Number {
					allowed[q.entry.ID] = true
				}
			}
		}
	}
	var out []StartEntry
	for _, q := range queue {
		if allowed[q.entry.ID] {
			out = append(out, q.entry)
		}
	}
	return out, nil
}

func projectsOf[T any](xs []T, project func(T) string) []string {
	var out []string
	for _, x := range xs {
		if p := project(x); !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// taskSlots is how many tasks of the project may run at once: the sum of its runners' effective parallel-step
// limits (KIN-116, KIN-537: the Owner's value under the platform ceiling). A runner without a limit, or no runner at
// all (the task then waits for one as before), leaves the count unbounded (unbounded).
func (s *Service) taskSlots(ctx context.Context, projectID string, unbounded int) (int, error) {
	if s.Runners == nil {
		return unbounded, nil
	}
	cands, err := s.Runners.Candidates(ctx, projectID)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range cands {
		if c.MaxParallel <= 0 {
			return unbounded, nil
		}
		n += c.MaxParallel
	}
	if n == 0 {
		return unbounded, nil
	}
	return n, nil
}

// rankBase keeps the numbers made up for tasks without an issue key clear of real ones.
const rankBase = 1_000_000

// waveTask is the task as the planner sees it, from its approved plan: the repositories of its steps, the top
// directories of their scopes (a step without a scope touches the whole repository) and whether it adds migrations.
// A task without a readable plan touches everything. number: the issue number, or fallback when it has no key.
func (s *Service) waveTask(ctx context.Context, t domain.Task, fallback int) domain.WaveTask {
	w := domain.WaveTask{Number: issueNumber(t, fallback)}
	if t.PlanRevision == 0 {
		return w
	}
	rev, err := s.Repo.Revision(ctx, t.ID, t.PlanRevision)
	if err != nil {
		return w
	}
	plan := rev.Plan()
	w.Repos = plan.TouchedRepositories()
	w.Migration = len(plan.Migrations) > 0
	whole := false
	for _, st := range plan.Steps {
		if len(st.Scope) == 0 {
			whole = true
		}
		for _, p := range st.Scope {
			top, _, _ := strings.Cut(strings.TrimLeft(strings.TrimSpace(p), "./"), "/")
			if top == "" {
				whole = true
				continue
			}
			if a := st.Repository + ":" + top; !slices.Contains(w.Areas, a) {
				w.Areas = append(w.Areas, a)
			}
		}
	}
	if whole {
		w.Areas = nil
	}
	return w
}

// issueNumber is the trailing number of the task's card or YouTrack key ("KIN-12" → 12).
func issueNumber(t domain.Task, fallback int) int {
	for _, key := range []string{t.LocalIssueKey, t.YouTrackIssue} {
		if i := strings.LastIndexByte(key, '-'); i >= 0 {
			if n, err := strconv.Atoi(key[i+1:]); err == nil && n > 0 {
				return n
			}
		}
	}
	return fallback
}

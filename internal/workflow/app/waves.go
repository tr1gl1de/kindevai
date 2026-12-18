package app

import (
	"context"
	"errors"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// Parallel starts (KIN-536, KB KIN-A-14): of the READY tasks the scheduler starts only the first wave of
// domain.PlanWaves per project — tasks that do not touch the same repository area (nor both change migrations) and
// fit the project's free runner slots next to the tasks already running. The others keep their place and are
// planned again on the next pass, so an overlapping task waits for the earlier one instead of failing. The queue
// read model replays the same decision (decideStarts), so what it shows is what the scheduler does.

// DefaultSlotCeiling is Service.SlotCeiling when it is not set (the runners context's default).
const DefaultSlotCeiling = 6

// rankBase keeps the numbers made up for tasks without an issue key clear of real ones.
const rankBase = 1_000_000

func (s *Service) slotCeiling() int {
	if s.SlotCeiling <= 0 {
		return DefaultSlotCeiling
	}
	return s.SlotCeiling
}

// startItem is a task as the start decision sees it.
type startItem struct {
	Task domain.Task
	Wave domain.WaveTask
	// BlockedForRunner: a running task waiting for a runner (its BLOCKED(runner) alert is already out).
	BlockedForRunner bool
}

// startHold says why a READY task does not start in this pass.
type startHold struct {
	Wait   QueueWait
	Detail string // names the blocking task ("KIN-12") for an overlap
}

func label(t domain.Task) string {
	if k := t.Issue().Key; k != "" {
		return k
	}
	return t.ID
}

// freeSlots is how many more tasks of a project may start: the free steps of its runners (a runner's effective
// limit, an unlimited one as the ceiling, minus every step it holds for any project). With no free slot one task
// still starts when no running task already waits for a runner, so the BLOCKED(runner) alert (runners at their
// limit, or none online) is raised; the others wait for slots.
func freeSlots(cands []Candidate, held map[string]int, ceiling int, runnerAlertOut bool) int {
	if len(cands) == 0 { // none online: tasks start up to the ceiling and wait BLOCKED(runner), which alerts
		return ceiling
	}
	n := 0
	for _, c := range cands {
		limit := ceiling
		if c.MaxParallel > 0 {
			limit = min(c.MaxParallel, ceiling)
		}
		n += max(0, limit-held[c.ID])
	}
	if n == 0 && !runnerAlertOut {
		return 1
	}
	return n
}

// decideStarts is the pure start decision: ready (paused tasks already left out) is in the start order; inFlight
// are the running tasks per project; free is the number of tasks each project may still start.
func decideStarts(ready []startItem, inFlight map[string][]startItem, free map[string]int) (map[string]bool, map[string]startHold) {
	start, hold := map[string]bool{}, map[string]startHold{}
	byProject := map[string][]startItem{}
	var projects []string
	for _, r := range ready {
		p := r.Task.ProjectID
		if _, ok := byProject[p]; !ok {
			projects = append(projects, p)
		}
		byProject[p] = append(byProject[p], r)
	}
	for _, p := range projects {
		items, flying := byProject[p], inFlight[p]
		var tasks, fly []domain.WaveTask
		for _, it := range items {
			tasks = append(tasks, it.Wave)
		}
		for _, it := range flying {
			fly = append(fly, it.Wave)
		}
		chosen := map[string]bool{}
		if waves := domain.PlanWaves(tasks, fly, len(fly)+free[p]); len(waves) > 0 {
			for _, w := range waves[0] {
				chosen[w.ID] = true
			}
		}
		names := map[string]string{}
		for _, it := range append(slices.Clone(items), flying...) {
			names[it.Wave.ID] = label(it.Task)
		}
		// Starvation guard: a task that conflicts with running work waits for it; later tasks that conflict with it
		// must not start meanwhile, or smaller tasks would take its slot for ever.
		var waiting []domain.WaveTask
		for _, w := range tasks {
			switch {
			case !chosen[w.ID]:
				if slices.ContainsFunc(fly, func(f domain.WaveTask) bool { return domain.WavesConflict(w, f) }) {
					waiting = append(waiting, w)
				}
			case slices.ContainsFunc(waiting, func(b domain.WaveTask) bool { return domain.WavesConflict(w, b) }):
				chosen[w.ID] = false
			}
		}
		var before []domain.WaveTask // higher-ranked tasks of the project, started or not
		for _, w := range tasks {
			if chosen[w.ID] {
				start[w.ID] = true
			} else {
				hold[w.ID] = whyHeld(w, fly, before, names)
			}
			before = append(before, w)
		}
	}
	return start, hold
}

// whyHeld names what keeps a task from starting: a running task, then a higher-ranked one, else the slots.
func whyHeld(w domain.WaveTask, fly, before []domain.WaveTask, names map[string]string) startHold {
	for _, group := range [][]domain.WaveTask{fly, before} {
		for _, o := range group {
			if !domain.WavesConflict(w, o) {
				continue
			}
			plain, plainO := w, o
			plain.Migration, plainO.Migration = false, false
			if !domain.WavesConflict(plain, plainO) {
				return startHold{Wait: WaitMigrationLane, Detail: names[o.ID]}
			}
			return startHold{Wait: WaitTaskOverlap, Detail: names[o.ID]}
		}
	}
	return startHold{Wait: WaitTaskSlots}
}

// startableNow returns the entries that may start in this pass, in the start order. Paused tasks are left out.
func (s *Service) startableNow(ctx context.Context, ready []StartEntry, paused map[string]bool) ([]StartEntry, error) {
	if s.StartAllReady {
		return slices.DeleteFunc(slices.Clone(ready), func(r StartEntry) bool { return paused[r.ID] }), nil
	}
	var items []startItem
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
		items = append(items, startItem{Task: t, Wave: s.waveTask(ctx, t, nil, rankBase+i, i)})
	}
	if len(items) == 0 {
		return nil, nil
	}
	running, err := s.Repo.ExecutionQueue(ctx)
	if err != nil {
		return nil, err
	}
	inFlight := map[string][]startItem{}
	for i, r := range running {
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
		inFlight[t.ProjectID] = append(inFlight[t.ProjectID], startItem{Task: t, Wave: s.waveTask(ctx, t, nil, rankBase+len(ready)+i, 0),
			BlockedForRunner: t.State == domain.TaskBlocked && routedWait(t.BlockReason)})
	}
	held, err := s.Repo.HeldSteps(ctx)
	if err != nil {
		return nil, err
	}
	free := map[string]int{}
	for _, it := range items {
		p := it.Task.ProjectID
		if _, ok := free[p]; ok {
			continue
		}
		cands, err := s.Runners.Candidates(ctx, p)
		if err != nil {
			return nil, err
		}
		free[p] = freeSlots(cands, held, s.slotCeiling(), slices.ContainsFunc(inFlight[p], func(x startItem) bool { return x.BlockedForRunner }))
	}
	start, _ := decideStarts(items, inFlight, free)
	var out []StartEntry
	for _, r := range ready {
		if start[r.ID] {
			out = append(out, r)
		}
	}
	return out, nil
}

// touches are what a plan revision touches, cached: plans never change per (task, revision).
type touches struct {
	repos, areas []string
	migration    bool
}

// TouchCache remembers what plan revisions touch (a plan revision never changes), bounded: it is emptied when full.
// A Service without one reads the revision on every pass.
type TouchCache struct {
	mu sync.Mutex
	m  map[string]touches
}

const touchCacheMax = 4096

func (c *TouchCache) get(key string) (touches, bool) {
	if c == nil {
		return touches{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	t, ok := c.m[key]
	return t, ok
}

func (c *TouchCache) put(key string, t touches) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) >= touchCacheMax {
		c.m = map[string]touches{}
	}
	c.m[key] = t
}

// waveTask is the task as the planner sees it, from its plan revision (rev, or the stored one when nil). A task
// without a readable plan touches everything. fallback: the number of a task without an issue key; rank: its place.
func (s *Service) waveTask(ctx context.Context, t domain.Task, rev *domain.PlanRevision, fallback, rank int) domain.WaveTask {
	w := domain.WaveTask{ID: t.ID, Number: issueNumber(t, fallback), Priority: rank}
	if t.PlanRevision == 0 && rev == nil {
		return w
	}
	key := t.ID + "/" + strconv.Itoa(t.PlanRevision)
	c, ok := s.Touches.get(key)
	if !ok {
		if rev == nil {
			r, err := s.Repo.Revision(ctx, t.ID, t.PlanRevision)
			if err != nil {
				if s.Logger != nil {
					s.Logger.Warn("plan revision unreadable; the task is planned as touching everything", "task", t.ID, "error", err)
				}
				return w
			}
			rev = &r
		}
		c = touchesOf(rev.Plan())
		s.Touches.put(key, c)
	}
	w.Repos, w.Areas, w.Migration = c.repos, c.areas, c.migration
	return w
}

// touchesOf reads the repositories, areas and migrations a plan touches. An area is a repository directory (two
// levels under internal/ and cmd/: the bounded context); a step without a scope, or with a glob or a path leaving the
// repository, touches the whole repository.
func touchesOf(plan domain.Plan) touches {
	c := touches{repos: plan.TouchedRepositories(), migration: len(plan.Migrations) > 0}
	whole := false
	for _, st := range plan.Steps {
		if len(st.Scope) == 0 {
			whole = true
		}
		for _, p := range st.Scope {
			clean, ok := cleanScope(p)
			if !ok {
				whole = true
				continue
			}
			if strings.Contains(clean+"/", "migrations/") {
				c.migration = true
			}
			if a := st.Repository + ":" + areaOf(clean); !slices.Contains(c.areas, a) {
				c.areas = append(c.areas, a)
			}
		}
	}
	if whole {
		c.areas = nil
	}
	return c
}

// cleanScope normalises a repository-relative scope path; ok is false for what names no fixed directory: an empty
// path, a glob, or one that leaves the repository.
func cleanScope(p string) (string, bool) {
	p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	for {
		switch {
		case strings.HasPrefix(p, "./"):
			p = p[2:]
			continue
		case strings.HasPrefix(p, "/"):
			p = p[1:]
			continue
		}
		break
	}
	if strings.ContainsAny(p, "*?[]{}") {
		return "", false
	}
	p = path.Clean(p)
	if p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return p, true
}

func areaOf(clean string) string {
	segs := strings.Split(clean, "/")
	if (segs[0] == "internal" || segs[0] == "cmd") && len(segs) > 1 {
		return segs[0] + "/" + segs[1]
	}
	return segs[0]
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

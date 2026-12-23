package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// seedTask inserts a task created n minutes after the start of December, with a minute of settled agent time.
func (e *blockersEnv) seedTask(t testing.TB, id, project, state, reason string, n int) {
	t.Helper()
	at := time.Date(2026, 12, 1, 0, n, 0, 0, time.UTC).Format("2006-01-02T15:04:05.000000000Z")
	var br, from any // the table wants both of a BLOCKED task, and neither of any other
	if reason != "" {
		br, from = reason, "RUNNING"
	}
	for q, args := range map[string][]any{
		`INSERT INTO tasks(id, project_id, title, state, block_reason, blocked_from, created_by, created_at, updated_at, version)
			VALUES (?, ?, ?, ?, ?, ?, 'u1', ?, ?, 1)`: {id, project, id, state, br, from, at, at},
	} {
		if _, err := e.db.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.db.ExecContext(t.Context(), `INSERT INTO task_agent_time(task_id, settled_ns, settled_status, running)
		VALUES (?, ?, 'complete', 0)`, id, int64(time.Minute)); err != nil {
		t.Fatal(err)
	}
}

func (e *blockersEnv) exec(t testing.TB, q string) {
	t.Helper()
	if _, err := e.db.ExecContext(t.Context(), q); err != nil {
		t.Fatal(err)
	}
}

func (e *blockersEnv) tasks(t testing.TB, member bool, query string) workflowhttp.ListView {
	t.Helper()
	p := blockerOwner
	if member {
		p = blockerMember
	}
	w := e.get(t, p, "/api/tasks?"+query, "")
	var v workflowhttp.ListView
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", query, w.Code, w.Body)
	}
	return v
}

func ids(v workflowhttp.ListView) []string {
	out := []string{}
	for _, x := range v.Tasks {
		out = append(out, x.ID)
	}
	return out
}

// KIN-627: a group of the task list is picked by the server from every task, with what holds it: an old task that waits
// for a person is not lost behind the newest 200, the time and the counts are the whole group's, and only the caller's
// projects are read.
func TestTaskGroupsCoverEveryTask(t *testing.T) {
	t.Parallel()
	e := newBlockersEnv(t)
	(&workflowhttp.Handler{Service: e.wf}).Register(e.mux)
	// Old: a task whose reason alone ends by itself, held by an offline runner only the Owner can start; an approval.
	e.seedTask(t, "old-held", "p1", "BLOCKED", "runner", 1)
	e.seedTask(t, "old-approval", "p1", "AWAITING_APPROVAL", "", 2)
	e.seedTask(t, "secret", "p2", "AWAITING_APPROVAL", "", 3) // p2: not alice's
	e.seedTask(t, "done", "p1", "COMPLETED", "", 4)
	e.exec(t, "BEGIN") // one connection: the seeding is one transaction, not thousands
	for i := range workflowapp.MaxTaskList + 50 {
		e.seedTask(t, fmt.Sprintf("new%03d", i), "p1", "READY", "", 100+i)
	}
	e.exec(t, "COMMIT")

	v := e.tasks(t, true, "group=waiting&projectId=p1")
	if got := ids(v); !slices.Equal(got, []string{"old-approval", "old-held"}) || v.Truncated || v.Next != "" {
		t.Fatalf("waiting: %v %v %q", got, v.Truncated, v.Next)
	}
	// Each listed task comes with its group, so that its badge and the filter cannot disagree.
	if v.Tasks[0].Group != "waiting" || v.Tasks[1].Group != "waiting" {
		t.Fatalf("groups of the listed: %+v", v.Tasks)
	}
	byID := map[string]string{}
	for _, x := range e.tasks(t, true, "counts=1&state=BLOCKED,AWAITING_APPROVAL,COMPLETED").Tasks {
		byID[x.ID] = x.Group
	}
	if fmt.Sprint(byID) != "map[done:done old-approval:waiting old-held:waiting]" {
		t.Fatalf("groups beside the counts: %v", byID)
	}
	if plain := e.tasks(t, true, "state=BLOCKED"); plain.Tasks[0].Group != "" { // the blockers are not derived for it
		t.Fatalf("group of the plain list: %+v", plain.Tasks[0])
	}
	if v.Total.Ms != 2*time.Minute.Milliseconds() {
		t.Fatalf("the group's time: %d", v.Total.Ms)
	}
	if got := ids(e.tasks(t, true, "group=waiting")); !slices.Equal(got, []string{"old-approval", "old-held"}) {
		t.Fatalf("a member's projects only: %v", got)
	}
	if got := ids(e.tasks(t, false, "group=waiting")); !slices.Equal(got, []string{"secret", "old-approval", "old-held"}) {
		t.Fatalf("the Owner: %v", got)
	}
	if got := ids(e.tasks(t, true, "group=waiting&projectId=p2")); len(got) != 0 {
		t.Fatalf("another's project: %v", got)
	}
	if v := e.tasks(t, true, "group=working"); len(v.Tasks) != 0 || v.Total.Ms != 0 || v.Total.Status != "none" {
		t.Fatalf("an empty group has no time: %+v", v)
	}
	if got := ids(e.tasks(t, true, "group=done")); !slices.Equal(got, []string{"done"}) {
		t.Fatalf("done: %v", got)
	}

	// Counts cover every task of the scope, whatever is listed.
	for member, want := range map[bool]map[string]int{
		true:  {"waiting": 2, "preparing": 250, "done": 1},
		false: {"waiting": 3, "preparing": 250, "done": 1},
	} {
		got := e.tasks(t, member, "counts=1").Counts
		for g, n := range got {
			if n == 0 {
				delete(got, g)
			}
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("member %v counts: %v, want %v", member, got, want)
		}
	}
	if v := e.tasks(t, true, ""); v.Counts != nil {
		t.Fatalf("counts are asked for: %v", v.Counts)
	}

	// Pages: a group and the plain list, each task once, the time of the whole filter on every page.
	for query, want := range map[string]int{"group=preparing": 250, "": 253, "state=READY,AWAITING_APPROVAL": 251} {
		seen := map[string]bool{}
		next, total := "", int64(0)
		for page := 0; ; page++ {
			v := e.tasks(t, true, query+"&cursor="+url.QueryEscape(next))
			if page == 0 {
				total = v.Total.Ms
			}
			if v.Total.Ms != total || len(v.Tasks) > workflowapp.MaxTaskList || v.Truncated != (v.Next != "") || page > 2 {
				t.Fatalf("%q page %d: %d tasks, time %d of %d, next %q", query, page, len(v.Tasks), v.Total.Ms, total, v.Next)
			}
			for _, id := range ids(v) {
				if seen[id] {
					t.Fatalf("%q: %s twice", query, id)
				}
				seen[id] = true
			}
			if next = v.Next; next == "" {
				break
			}
		}
		if len(seen) != want || total != int64(want)*time.Minute.Milliseconds() {
			t.Fatalf("%q: %d tasks, time %d", query, len(seen), total)
		}
	}
	for q, code := range map[string]string{"group=nope": "group_unknown", "cursor=nope": "cursor_invalid"} {
		if w := e.get(t, blockerMember, "/api/tasks?"+q, ""); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), code) {
			t.Fatalf("%s: %d %s", q, w.Code, w.Body)
		}
	}
}

// The list's queries do not grow with the number of tasks, and the reads of a few thousand tasks use an index.
func TestTaskGroupsQueriesAreBounded(t *testing.T) {
	t.Parallel()
	e := newBlockersEnv(t)
	(&workflowhttp.Handler{Service: e.wf}).Register(e.mux)
	run := func() int { return e.queries.Count(func() { e.tasks(t, false, "group=waiting&counts=1") }) }
	for i := range 5 {
		e.seedTask(t, fmt.Sprintf("a%d", i), "p1", "BLOCKED", "runner", i)
	}
	few := run()
	e.exec(t, "BEGIN")
	for i := range 3000 {
		e.seedTask(t, fmt.Sprintf("b%d", i), "p1", []string{"BLOCKED", "COMPLETED", "READY"}[i%3], []string{"runner", "", ""}[i%3], 100+i)
	}
	e.exec(t, "COMMIT")
	if many := run(); many != few {
		t.Fatalf("queries: %d for 5 tasks, %d for 3005", few, many)
	}
}

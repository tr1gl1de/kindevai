package app_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

const evidence = "0123456789abcdef0123456789abcdef01234567"

type trackerStore struct {
	mu     sync.Mutex
	recs   map[string]domain.TrackerActionRecord
	states map[string]domain.StateMap
	boards map[string]domain.BoardSync
}

func (s *trackerStore) SaveTrackerAction(_ context.Context, rec domain.TrackerActionRecord) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.recs[rec.Key]; ok && old.Status != domain.TrackerRejected {
		return false, nil
	}
	s.recs[rec.Key] = rec
	return true, nil
}

func (s *trackerStore) TrackerAction(_ context.Context, key string) (domain.TrackerActionRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.recs[key]
	if !ok {
		return r, domain.ErrNotFound
	}
	return r, nil
}

func (s *trackerStore) MarkTrackerAction(_ context.Context, key string, st domain.TrackerActionStatus, reason string, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.recs[key]
	if !ok {
		return domain.ErrNotFound
	}
	r.Status, r.Reason = st, reason
	s.recs[key] = r
	return nil
}

func (s *trackerStore) CountTaskTrackerActions(_ context.Context, taskID string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.recs {
		if r.TaskID == taskID && r.Status != domain.TrackerRejected {
			n++
		}
	}
	return n, nil
}

func (s *trackerStore) StateMap(_ context.Context, projectID string) (domain.StateMap, error) {
	m, ok := s.states[projectID]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return m, nil
}

func (s *trackerStore) BoardSync(_ context.Context, projectID string) (domain.BoardSync, error) {
	b, ok := s.boards[projectID]
	if !ok {
		return b, domain.ErrNotFound
	}
	return b, nil
}

func (s *trackerStore) get(key string) domain.TrackerActionRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recs[key]
}

type trackerIssues struct {
	issues map[string]domain.BoardIssue
	err    error
	fields []string
}

func (y *trackerIssues) BoardIssue(_ context.Context, _ string, _ domain.Secret, id, field string) (domain.BoardIssue, error) {
	y.fields = append(y.fields, field)
	if y.err != nil {
		return domain.BoardIssue{}, y.err
	}
	i, ok := y.issues[id]
	if !ok {
		return i, domain.ErrIssueNotFound
	}
	return i, nil
}

type commits struct {
	on    map[string]bool // "project|repo|sha"
	err   error
	asked []string
}

func (c *commits) ContainsCommit(_ context.Context, projectID, fullName, sha string) (string, bool, error) {
	c.asked = append(c.asked, projectID+"|"+fullName+"|"+sha)
	if c.err != nil {
		return "", false, c.err
	}
	if fullName != "acme/shop" {
		return "", false, domain.ErrNotFound
	}
	return "dev", c.on[projectID+"|"+fullName+"|"+sha], nil
}

type trackerWrites struct{ writes []string }

func (w *trackerWrites) Comment(_ context.Context, key, taskID, projectID, issueID, text string) error {
	w.writes = append(w.writes, fmt.Sprintf("comment %s %s %s %s: %s", key, taskID, projectID, issueID, text))
	return nil
}

func (w *trackerWrites) Command(_ context.Context, key, taskID, projectID, issueID, command string) error {
	w.writes = append(w.writes, fmt.Sprintf("command %s %s %s %s: %s", key, taskID, projectID, issueID, command))
	return nil
}

type trackerEnv struct {
	t       *app.TrackerActions
	store   *trackerStore
	issues  *trackerIssues
	commits *commits
	writes  *trackerWrites
	q       *queue
	audit   *auditLog
}

func newTrackerEnv() trackerEnv {
	e := trackerEnv{
		store: &trackerStore{recs: map[string]domain.TrackerActionRecord{},
			states: map[string]domain.StateMap{"p1": {"RUNNING": "Develop", "VERIFYING": "Review", "COMPLETED": "Done"}},
			boards: map[string]domain.BoardSync{"p1": {ShortName: "KIN", Schema: domain.BoardSchema{Field: "Stage", Columns: []domain.BoardColumn{
				{Name: "Develop", States: []string{"Develop"}}, {Name: "Review", States: []string{"Review"}},
				{Name: "Done", States: []string{"Done"}, Resolved: true}}}}}},
		issues: &trackerIssues{issues: map[string]domain.BoardIssue{
			"KIN-7": {ID: "KIN-7", Project: "KIN", State: "Develop", Updated: 1}, "KIN-8": {ID: "KIN-8", Project: "KIN", State: "Review", Updated: 1},
			"KIN-9": {ID: "SHOP-3", Project: "SHOP", State: "Develop", Updated: 1}, // moved to another project
		}},
		commits: &commits{on: map[string]bool{"p1|acme/shop|" + evidence: true}},
		writes:  &trackerWrites{},
		q:       &queue{},
		audit:   &auditLog{},
	}
	e.t = &app.TrackerActions{Connection: ytConn{bindings: map[string]string{"p1": "KIN", "p2": "SHOP"}}, Store: e.store,
		Issues: e.issues, Commits: e.commits, Writer: e.writes, Outbox: e.q, Audit: e.audit, Tx: tx{},
		Now: func() time.Time { return time.Unix(1700000000, 0) }}
	return e
}

var run1 = app.TrackerRun{TaskID: "t1", StepID: "s1", Fence: 3, RunnerID: "r1", ProjectID: "p1", Repository: "acme/shop"}

func report(actions ...string) []byte {
	return []byte(`{"version":1,"actions":[` + strings.Join(actions, ",") + `]}`)
}

// deliverAll runs every queued tracker action through its handler.
func (e trackerEnv) deliverAll(t *testing.T) {
	t.Helper()
	for _, d := range deliveries(e.q, 1) {
		if d.Topic != app.TopicTrackerAction {
			continue
		}
		if err := e.t.HandleTrackerAction(t.Context(), d); err != nil {
			t.Fatalf("delivery %s: %v", d.Key, err)
		}
	}
}

func outcome(t *testing.T, e trackerEnv, out []app.TrackerOutcome, i int) domain.TrackerActionRecord {
	t.Helper()
	if i >= len(out) {
		t.Fatalf("no outcome %d in %+v", i, out)
	}
	return e.store.get(out[i].Key)
}

// KIN-477 AC2: actions are only stored and enqueued at submission (nothing is written inline); the delivery applies an
// accepted close through the write-back: a comment with the evidence, then the project's COMPLETED state; audited.
func TestTrackerActionsCloseThroughTheOutbox(t *testing.T) {
	t.Parallel()
	e := newTrackerEnv()
	out, err := e.t.Submit(t.Context(), run1, report(
		`{"kind":"close","issue":"KIN-7","commit":"`+evidence+`","text":"fixed by this run"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].Status != domain.TrackerPending || len(e.writes.writes) != 0 || len(e.commits.asked) != 0 {
		t.Fatalf("submission = %+v, writes %v, asked %v", out, e.writes.writes, e.commits.asked)
	}
	msgs := messagesOf(e.q, app.TopicTrackerAction)
	if len(msgs) != 1 || !strings.HasPrefix(msgs[0].Key, out[0].Key+"/") || msgs[0].OrderingKey != app.IssueOrderingKey("KIN-7") {
		t.Fatalf("messages = %+v", msgs)
	}
	e.deliverAll(t)
	rec := outcome(t, e, out, 0)
	if rec.Status != domain.TrackerApplied || rec.Reason != "" {
		t.Fatalf("record = %+v", rec)
	}
	if len(e.writes.writes) != 2 || !strings.HasPrefix(e.writes.writes[0], "comment "+out[0].Key+"/comment t1 p1 KIN-7: ") ||
		!strings.Contains(e.writes.writes[0], evidence+" on dev") || !strings.Contains(e.writes.writes[0], "fixed by this run") ||
		e.writes.writes[1] != "command "+out[0].Key+"/state t1 p1 KIN-7: Stage {Done}" {
		t.Fatalf("writes = %q", e.writes.writes)
	}
	if !slices.Equal(e.audit.kinds(), []string{app.KindTrackerActionApplied}) {
		t.Fatalf("audit = %v", e.audit.kinds())
	}
	if e.issues.fields[0] != "Stage" {
		t.Fatalf("issue read with field %q", e.issues.fields[0])
	}
}

// KIN-477 AC2: idempotent by action key — the same report again (a redelivered event, a later attempt) enqueues and
// writes nothing new; a second delivery of the same message does nothing.
func TestTrackerActionsAreIdempotent(t *testing.T) {
	t.Parallel()
	e := newTrackerEnv()
	r := report(`{"kind":"comment","issue":"KIN-7","text":"note"}`)
	first, err := e.t.Submit(t.Context(), run1, r)
	if err != nil {
		t.Fatal(err)
	}
	e.deliverAll(t)
	later := run1
	later.Fence = 4
	again, err := e.t.Submit(t.Context(), later, r)
	if err != nil || again[0].Key != first[0].Key {
		t.Fatalf("again = %+v %v", again, err)
	}
	e.deliverAll(t) // the old message once more
	if n := len(messagesOf(e.q, app.TopicTrackerAction)); n != 1 {
		t.Fatalf("%d messages", n)
	}
	if len(e.writes.writes) != 1 || len(e.audit.kinds()) != 1 {
		t.Fatalf("writes %q audit %v", e.writes.writes, e.audit.kinds())
	}
}

// KIN-477 AC1+AC2: every check that fails rejects the action with its reason, audited; nothing is written.
func TestTrackerActionsRejectWithReason(t *testing.T) {
	t.Parallel()
	other := strings.Repeat("f", 40)
	cases := map[string]string{
		`{"kind":"close","issue":"KIN-7","commit":"` + other + `"}`:                      "commit_not_on_branch",
		`{"kind":"stage","issue":"KIN-7","stage":"Backlog","commit":"` + evidence + `"}`: "stage_not_allowed",
		`{"kind":"stage","issue":"KIN-8","stage":"Develop","commit":"` + evidence + `"}`: "backward_refused",
		`{"kind":"close","issue":"KIN-404","commit":"` + evidence + `"}`:                 "issue_not_found",
		`{"kind":"comment","issue":"KIN-9","text":"x"}`:                                  "other_project",
		`{"kind":"comment","issue":"SHOP-1","text":"x"}`:                                 "other_project",
		`{"kind":"comment","issue":"KIN-7","text":"x","assignee":"me"}`:                  "unknown_field",
	}
	for in, want := range cases {
		e := newTrackerEnv()
		out, err := e.t.Submit(t.Context(), run1, report(in))
		if err != nil {
			t.Fatal(err)
		}
		e.deliverAll(t)
		rec := outcome(t, e, out, 0)
		if rec.Status != domain.TrackerRejected || rec.Reason != want || len(e.writes.writes) != 0 {
			t.Errorf("%s: record %+v writes %q, want %s", in, rec, e.writes.writes, want)
		}
		if k := e.audit.kinds(); !slices.Equal(k, []string{app.KindTrackerActionRejected}) {
			t.Errorf("%s: audit %v", in, k)
		}
	}
}

// KIN-477 AC1: the repository of the evidence is the step's, as the Control Plane knows it; one of another project is
// unknown there.
func TestTrackerActionsCommitOfTheRunsRepository(t *testing.T) {
	t.Parallel()
	e := newTrackerEnv()
	r := run1
	r.Repository = "evil/elsewhere"
	out, err := e.t.Submit(t.Context(), r, report(`{"kind":"close","issue":"KIN-7","commit":"`+evidence+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	e.deliverAll(t)
	if rec := outcome(t, e, out, 0); rec.Reason != "repository_unknown" {
		t.Fatalf("record = %+v", rec)
	}
	if !slices.Equal(e.commits.asked, []string{"p1|evil/elsewhere|" + evidence}) {
		t.Fatalf("asked %v", e.commits.asked)
	}
}

// KIN-477 AC3 (security): the report cannot widen its scope — no project, task or runner field is read from it, an
// issue of another project is refused at submission and again at delivery (the project was rebound meanwhile), and a
// state with YouTrack command syntax never becomes a command.
func TestTrackerActionsCannotLeaveTheRunsProject(t *testing.T) {
	t.Parallel()
	e := newTrackerEnv()
	out, err := e.t.Submit(t.Context(), run1, []byte(`{"version":1,"project":"p2","actions":[]}`))
	if err != nil || len(out) != 1 || out[0].Reason != "malformed" {
		t.Fatalf("report with a project = %+v %v", out, err)
	}
	out, err = e.t.Submit(t.Context(), run1, report(
		`{"kind":"stage","issue":"KIN-7","stage":"Done} Assignee {admin","commit":"`+evidence+`"}`,
		`{"kind":"comment","issue":"SHOP-1","text":"x"}`,
		`{"kind":"comment","issue":"KIN-7","text":"x","project":"p2"}`,
		`{"kind":"comment","issue":"KIN-7","text":"pending"}`))
	if err != nil {
		t.Fatal(err)
	}
	reasons := []string{}
	for _, o := range out {
		reasons = append(reasons, o.Reason)
	}
	if !slices.Equal(reasons, []string{"stage_format", "other_project", "unknown_field", ""}) {
		t.Fatalf("reasons = %v", reasons)
	}
	if n := len(messagesOf(e.q, app.TopicTrackerAction)); n != 1 {
		t.Fatalf("%d messages enqueued", n)
	}
	e.t.Connection = ytConn{bindings: map[string]string{"p1": "SHOP"}} // rebound before the delivery
	e.deliverAll(t)
	if rec := outcome(t, e, out, 3); rec.Reason != "other_project" || len(e.writes.writes) != 0 {
		t.Fatalf("record %+v writes %q", rec, e.writes.writes)
	}
	for _, en := range e.audit.entries {
		if en.ProjectID != "p1" || en.Subject != "task:t1" {
			t.Fatalf("audit entry outside the run: %+v", en)
		}
	}
}

// KIN-477 AC1: size and count bounds per report and per task; an unbound project takes no actions.
func TestTrackerActionsBounds(t *testing.T) {
	t.Parallel()
	e := newTrackerEnv()
	ctx := t.Context()
	for i := range domain.MaxTaskTrackerActions / domain.MaxTrackerActions {
		var items []string
		for j := range domain.MaxTrackerActions {
			items = append(items, fmt.Sprintf(`{"kind":"comment","issue":"KIN-7","text":"n%d-%d"}`, i, j))
		}
		if _, err := e.t.Submit(ctx, run1, report(items...)); err != nil {
			t.Fatal(err)
		}
	}
	out, err := e.t.Submit(ctx, run1, report(`{"kind":"comment","issue":"KIN-7","text":"one more"}`))
	if err != nil || out[0].Reason != "task_limit" {
		t.Fatalf("over the task's limit = %+v %v", out, err)
	}
	big := report(`{"kind":"comment","issue":"KIN-7","text":"` + strings.Repeat("a", domain.MaxTrackerActionsBytes) + `"}`)
	if out, err = e.t.Submit(ctx, run1, big); err != nil || out[0].Reason != "too_large" {
		t.Fatalf("too large = %+v %v", out, err)
	}
	unbound := run1
	unbound.ProjectID = "p9"
	if out, err = e.t.Submit(ctx, unbound, report(`{"kind":"comment","issue":"KIN-7","text":"x"}`)); err != nil ||
		out[0].Reason != "not_bound" {
		t.Fatalf("unbound = %+v %v", out, err)
	}
	if out, err = e.t.Submit(ctx, run1, nil); err != nil || out != nil {
		t.Fatalf("no report = %+v %v", out, err)
	}
}

// KIN-477: a YouTrack or GitHub failure a retry may cure leaves the action pending (the outbox retries); a dead message
// rejects it, and the same action asked for again is checked again.
func TestTrackerActionsRetryAndDead(t *testing.T) {
	t.Parallel()
	e := newTrackerEnv()
	ctx := t.Context()
	r := report(`{"kind":"close","issue":"KIN-7","commit":"` + evidence + `"}`)
	out, err := e.t.Submit(ctx, run1, r)
	if err != nil {
		t.Fatal(err)
	}
	e.commits.err = errors.New("github: unreachable")
	d := deliveries(e.q, 1)[0]
	if err := e.t.HandleTrackerAction(ctx, d); err == nil || messaging.IsPermanent(err) {
		t.Fatalf("transient = %v", err)
	}
	if rec := outcome(t, e, out, 0); rec.Status != domain.TrackerPending {
		t.Fatalf("record = %+v", rec)
	}
	if err := e.t.HandleDead(ctx, d, nil); err != nil {
		t.Fatal(err)
	}
	if rec := outcome(t, e, out, 0); rec.Status != domain.TrackerRejected || rec.Reason != app.DeadCode {
		t.Fatalf("dead = %+v", rec)
	}
	e.commits.err = nil
	if _, err := e.t.Submit(ctx, run1, r); err != nil {
		t.Fatal(err)
	}
	if n := len(messagesOf(e.q, app.TopicTrackerAction)); n != 2 {
		t.Fatalf("%d messages: a rejected action asked again must be checked again", n)
	}
	if err := e.t.HandleTrackerAction(ctx, deliveries(e.q, 1)[1]); err != nil {
		t.Fatal(err)
	}
	if rec := outcome(t, e, out, 0); rec.Status != domain.TrackerApplied {
		t.Fatalf("after retry = %+v", rec)
	}
}

// KIN-477: an issue already in the asked-for state is applied without a write.
func TestTrackerActionsUnchanged(t *testing.T) {
	t.Parallel()
	e := newTrackerEnv()
	out, err := e.t.Submit(t.Context(), run1, report(`{"kind":"stage","issue":"KIN-8","stage":"review","commit":"`+evidence+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	e.deliverAll(t)
	if rec := outcome(t, e, out, 0); rec.Status != domain.TrackerApplied || rec.Reason != "unchanged" || len(e.writes.writes) != 0 {
		t.Fatalf("record %+v writes %q", rec, e.writes.writes)
	}
}

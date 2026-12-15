package app

import (
	"context"
	"slices"
	"sort"
	"sync"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// memAgentStore is an in-memory AgentStore with one project p1 (key DEMO) and the default columns.
type memAgentStore struct {
	mu       sync.Mutex
	settings map[string]domain.Settings
	cols     []domain.Column
	issues   map[string]domain.Issue
	links    []domain.Link
	comments []domain.Comment
	events   []domain.IssueEvent
	bumps    int
}

var t0 = time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

func newMemAgentStore(provider domain.Provider) *memAgentStore {
	n := 0
	cols := domain.DefaultColumns("p1", func() string { n++; return []string{"", "backlog", "todo", "wip", "review", "blocked", "done"}[n] }, t0)
	return &memAgentStore{settings: map[string]domain.Settings{"p1": {ProjectID: "p1", Provider: provider, Key: "DEMO",
		NextSeq: 1, BoardVersion: 1}}, cols: cols, issues: map[string]domain.Issue{}}
}

// addCard puts card number n (id "i<n>") into the column.
func (m *memAgentStore) addCard(n int, column string, assignee domain.Assignee) domain.Issue {
	m.mu.Lock()
	defer m.mu.Unlock()
	id := "i" + string(rune('0'+n))
	c := domain.Issue{ID: id, ProjectID: "p1", Number: n, ColumnID: column, Rank: "i", Title: "Card " + id,
		Description: "Card text " + id, Priority: domain.PriorityNormal, Assignee: assignee, Version: 1}
	m.issues[id] = c
	return c
}

func (m *memAgentStore) card(id string) domain.Issue {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.issues[id]
}

func (m *memAgentStore) Settings(_ context.Context, projectID string) (domain.Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.settings[projectID]
	if !ok {
		return s, domain.ErrNotFound
	}
	return s, nil
}

func (m *memAgentStore) SettingsByKey(_ context.Context, key domain.Key) (domain.Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range m.settings {
		if s.Key == key {
			return s, nil
		}
	}
	return domain.Settings{}, domain.ErrNotFound
}

func (m *memAgentStore) BumpBoard(context.Context, string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.bumps++
	return nil
}

func (m *memAgentStore) Columns(context.Context, string) ([]domain.Column, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.cols), nil
}

func (m *memAgentStore) IssueByNumber(_ context.Context, projectID string, number int) (domain.Issue, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, i := range m.issues {
		if i.ProjectID == projectID && i.Number == number {
			return i, nil
		}
	}
	return domain.Issue{}, domain.ErrNotFound
}

func (m *memAgentStore) IssuesByIDs(_ context.Context, ids []string) ([]domain.Issue, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Issue
	for _, id := range ids {
		if i, ok := m.issues[id]; ok {
			out = append(out, i)
		}
	}
	return out, nil
}

func (m *memAgentStore) SaveIssue(_ context.Context, i *domain.Issue) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.issues[i.ID].Version != i.Version {
		return domain.ErrConflict
	}
	i.Version++
	m.issues[i.ID] = *i
	return nil
}

func (m *memAgentStore) ColumnRanks(_ context.Context, columnID string) ([]domain.Rank, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Rank
	for _, i := range m.issues {
		if i.ColumnID == columnID {
			out = append(out, i.Rank)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a] < out[b] })
	return out, nil
}

func (m *memAgentStore) LastRank(ctx context.Context, columnID, _ string) (domain.Rank, error) {
	ranks, err := m.ColumnRanks(ctx, columnID)
	if len(ranks) == 0 {
		return "", err
	}
	return ranks[len(ranks)-1], err
}

func (m *memAgentStore) Respread(context.Context, string) error { return nil }

func (m *memAgentStore) Links(_ context.Context, issueID string) ([]domain.Link, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Link
	for _, l := range m.links {
		if l.From == issueID || l.To == issueID {
			out = append(out, l)
		}
	}
	return out, nil
}

func (m *memAgentStore) OpenBlockers(_ context.Context, ids []string) (map[string][]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string][]string{}
	for _, l := range m.links {
		if l.Kind == domain.LinkBlocks && slices.Contains(ids, l.To) && m.issues[l.From].ColumnID != "done" {
			out[l.To] = append(out[l.To], l.From)
		}
	}
	return out, nil
}

func (m *memAgentStore) RecentHumanComments(_ context.Context, issueID string, limit int) ([]domain.Comment, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.Comment
	for _, c := range m.comments {
		if c.IssueID == issueID && (c.AuthorKind == domain.AuthorUser || c.Imported()) && c.DeletedAt == nil {
			out = append(out, c)
		}
	}
	return out[max(len(out)-limit, 0):], nil
}

func (m *memAgentStore) SaveComment(_ context.Context, c domain.Comment) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.comments = append(m.comments, c)
	return nil
}

func (m *memAgentStore) AppendEvents(_ context.Context, ev []domain.IssueEvent) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, ev...)
	return nil
}

// fakeAccess gives the actor a fixed standing in p1.
type fakeAccess map[string]projects.Role // user id -> role; Owner is the platform Owner

func (f fakeAccess) Access(_ context.Context, actor projects.Actor, _ string) (projects.Access, error) {
	role, member := f[actor.UserID]
	if role == "starter" { // a member of a project that lets its members start agents (KIN-384)
		return projects.NewAccess(actor, projects.RoleMember, true).WithMemberStarts(projects.MemberStarts{Decided: true, Enabled: true}), nil
	}
	return projects.NewAccess(actor, role, member), nil
}

type memAudit struct {
	mu      sync.Mutex
	entries []auditapp.Entry
}

func (a *memAudit) Record(_ context.Context, e auditapp.Entry) error {
	if err := e.Check(); err != nil { // as strict as the real log
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	return nil
}

func (a *memAudit) kinds() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, e := range a.entries {
		out = append(out, e.Kind)
	}
	return out
}

// fakeWorkflow starts one task per card (a second start of an active task is refused).
type fakeWorkflow struct {
	mu     sync.Mutex
	tasks  map[string]TaskSummary // card id -> task
	starts []RunRequest
	err    error
}

func (f *fakeWorkflow) StartForIssue(_ context.Context, r RunRequest) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", f.err
	}
	if f.tasks == nil {
		f.tasks = map[string]TaskSummary{}
	}
	f.starts = append(f.starts, r)
	id := "t-" + r.IssueKey
	f.tasks[r.IssueID] = TaskSummary{TaskID: id, State: "ANALYZING"}
	return id, nil
}

func (f *fakeWorkflow) Tasks(_ context.Context, ids []string) (map[string]TaskSummary, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]TaskSummary{}
	for _, id := range ids {
		if t, ok := f.tasks[id]; ok {
			out[id] = t
		}
	}
	return out, nil
}

func (f *fakeWorkflow) ActiveTasks(context.Context, string) ([]string, error) { return nil, nil }

type directTx struct{}

func (directTx) InTx(ctx context.Context, fn func(ctx context.Context) error) error { return fn(ctx) }

func (m *memAgentStore) CardStamp(_ context.Context, issueID string) (domain.CardStamp, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i, ok := m.issues[issueID]
	if !ok {
		return domain.CardStamp{}, domain.ErrNotFound
	}
	s := domain.CardStamp{Version: i.Version}
	for _, c := range m.comments {
		if c.IssueID == issueID {
			s.Comments += c.ID + ","
		}
	}
	return s, nil
}

// stamp is the card's current run version.
func (m *memAgentStore) stamp(t *testing.T, issueID string) string {
	t.Helper()
	s, err := m.CardStamp(t.Context(), issueID)
	if err != nil {
		t.Fatal(err)
	}
	return s.Token()
}

package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	trackerapp "github.com/tr1gl1de/kindevai/internal/tracker/app"
	tracker "github.com/tr1gl1de/kindevai/internal/tracker/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// routeStore is a tracker store with one card DEMO-3 (id i3) per local project; only what the routing touches.
type routeStore struct {
	trackerapp.AgentStore // unused methods panic
	mu                    sync.Mutex
	providers             map[string]tracker.Provider
	comments              []string
	moves                 []string
}

func (s *routeStore) Settings(_ context.Context, projectID string) (tracker.Settings, error) {
	if projectID == "broken" {
		return tracker.Settings{}, errors.New("disk I/O error")
	}
	p, ok := s.providers[projectID]
	if !ok {
		return tracker.Settings{}, tracker.ErrNotFound
	}
	return tracker.Settings{ProjectID: projectID, Provider: p, Key: "DEMO", NextSeq: 4}, nil
}

func (s *routeStore) IssueByNumber(_ context.Context, projectID string, n int) (tracker.Issue, error) {
	return tracker.Issue{ID: "i3", ProjectID: projectID, Number: n, ColumnID: "todo", Description: "Card text"}, nil
}

func (s *routeStore) Columns(context.Context, string) ([]tracker.Column, error) {
	return []tracker.Column{{ID: "todo", Category: tracker.CategoryTodo}, {ID: "done", Position: 1, Category: tracker.CategoryDone}}, nil
}

func (s *routeStore) LastRank(context.Context, string, string) (tracker.Rank, error) { return "", nil }
func (s *routeStore) BumpBoard(context.Context, string) error                        { return nil }
func (s *routeStore) AppendEvents(context.Context, []tracker.IssueEvent) error       { return nil }
func (s *routeStore) RecentHumanComments(context.Context, string, int) ([]tracker.Comment, error) {
	return nil, nil
}
func (s *routeStore) Links(context.Context, string) ([]tracker.Link, error) { return nil, nil }

func (s *routeStore) SaveIssue(_ context.Context, i *tracker.Issue) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moves = append(s.moves, i.ID+"->"+i.ColumnID)
	return nil
}

func (s *routeStore) SaveComment(_ context.Context, c tracker.Comment) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.comments = append(s.comments, c.IssueID+": "+c.Body)
	return nil
}

// recordingSync is the YouTrack write-back as the router sees it.
type recordingSync struct {
	mu     sync.Mutex
	writes []string
}

func (r *recordingSync) Comment(_ context.Context, key, _, _ string, issue workflow.IssueRef, text string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writes = append(r.writes, key+" "+issue.Key+" "+text)
	return nil
}

func (r *recordingSync) State(_ context.Context, key, _, _ string, issue workflow.IssueRef, st string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writes = append(r.writes, key+" "+issue.Key+" "+st)
	return nil
}

func (r *recordingSync) Article(_ context.Context, key, _, _ string, issue workflow.IssueRef, a, s, _ string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.writes = append(r.writes, key+" "+issue.Key+" "+a+" "+s)
	return nil
}

func (r *recordingSync) OwnArticles(context.Context, string, workflow.IssueRef, []string) ([]string, error) {
	return nil, nil
}

func (r *recordingSync) Publication(context.Context, string) (workflowapp.Publication, error) {
	return workflowapp.Publication{Published: 1}, nil
}

func newRoute(t *testing.T) (*workflowapp.Service, *recordingSync, *routeStore) {
	t.Helper()
	yt, store := &recordingSync{}, &routeStore{providers: map[string]tracker.Provider{
		"yt": tracker.ProviderYouTrack, "loc": tracker.ProviderLocal}}
	wf := &workflowapp.Service{IssueSync: yt}
	wireTrackerRouting(wf, &trackerapp.AgentSync{Repo: store, NewID: func() string { return "c1" },
		Now: func() time.Time { return time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC) }})
	return wf, yt, store
}

// KIN-242 AC: a YouTrack project's writes reach YouTrack exactly as before; a local project gets no YouTrack
// writes; a local card is written back to the tracker only in a local project.
func TestTrackerRouterRoutesByProvider(t *testing.T) {
	t.Parallel()
	wf, yt, store := newRoute(t)
	ctx := t.Context()
	ytRef, card := workflow.YouTrackRef("KIN-7"), workflow.LocalRef("DEMO-3")
	// A project without tracker settings, or whose settings cannot be read, keeps the YouTrack path.
	for _, project := range []string{"yt", "none", "broken"} {
		if err := wf.IssueSync.State(ctx, "k1", "t1", project, ytRef, "RUNNING"); err != nil {
			t.Fatal(err)
		}
		if err := wf.IssueSync.Comment(ctx, "k2", "t1", project, ytRef, "Plan"); err != nil {
			t.Fatal(err)
		}
		if err := wf.IssueSync.Article(ctx, "k3", "t1", project, ytRef, "KIN-A-1", "S", "x"); err != nil {
			t.Fatal(err)
		}
	}
	want := strings.Repeat("k1 KIN-7 RUNNING|k2 KIN-7 Plan|k3 KIN-7 KIN-A-1 S|", 3)
	want = strings.TrimSuffix(want, "|")
	if got := strings.Join(yt.writes, "|"); got != want {
		t.Fatalf("youtrack writes\n got %s\nwant %s", got, want)
	}
	// A local project: no YouTrack write for an old YouTrack task; its cards are written back locally.
	yt.writes = nil
	_ = wf.IssueSync.State(ctx, "k4", "t2", "loc", ytRef, "RUNNING")
	_ = wf.IssueSync.Comment(ctx, "k5", "t2", "loc", ytRef, "Plan")
	if len(yt.writes) != 0 {
		t.Fatalf("a local project wrote to YouTrack: %v", yt.writes)
	}
	if err := wf.IssueSync.State(ctx, "k6", "t3", "loc", card, "COMPLETED"); err != nil {
		t.Fatal(err)
	}
	if err := wf.IssueSync.Comment(ctx, "k7", "t3", "loc", card, "Plan accepted"); err != nil {
		t.Fatal(err)
	}
	if err := wf.IssueSync.Article(ctx, "k8", "t3", "loc", card, "KIN-A-1", "Login", "Text"); err != nil {
		t.Fatal(err)
	}
	if len(store.moves) != 1 || store.moves[0] != "i3->done" || len(store.comments) != 2 ||
		store.comments[0] != "i3: Plan accepted" || !strings.Contains(store.comments[1], "Documentation for KIN-A-1 — Login") {
		t.Fatalf("local writes: moves %v comments %v", store.moves, store.comments)
	}
	// A card key in a YouTrack project is not written anywhere.
	store.moves, store.comments = nil, nil
	_ = wf.IssueSync.State(ctx, "k9", "t4", "yt", card, "COMPLETED")
	if len(store.moves)+len(store.comments)+len(yt.writes) != 0 {
		t.Fatalf("a card of a youtrack project was written: %v %v %v", store.moves, store.comments, yt.writes)
	}
}

func TestTrackerRouterContext(t *testing.T) {
	t.Parallel()
	wf, _, _ := newRoute(t)
	c, err := wf.IssueContext.IssueContext(t.Context(), "loc", workflow.LocalRef("DEMO-3"))
	if err != nil || c.IssueText != "Card text" {
		t.Fatalf("local context %+v %v", c, err)
	}
	if _, err := wf.IssueContext.IssueContext(t.Context(), "yt", workflow.LocalRef("DEMO-3")); !errors.Is(err, workflowapp.ErrContextUnavailable) {
		t.Fatalf("card of a youtrack project: %v", err)
	}
	if _, err := wf.IssueContext.IssueContext(t.Context(), "yt", workflow.YouTrackRef("KIN-7")); !errors.Is(err, workflowapp.ErrContextUnavailable) {
		t.Fatalf("no youtrack reader: %v", err)
	}
}

// KIN-635: only what goes to the Knowledge Base is limited to the bound YouTrack project; a local card's article
// change is a comment on the card.
func TestTrackerRouterLimitsOnlyKnowledgeBaseArticles(t *testing.T) {
	t.Parallel()
	wf, _, _ := newRoute(t)
	ids := []string{"HR-A-3"}
	got, err := wf.IssueSync.OwnArticles(t.Context(), "yt", workflow.YouTrackRef("KIN-7"), ids)
	if err != nil || len(got) != 0 {
		t.Fatalf("youtrack: %v %v", got, err)
	}
	got, err = wf.IssueSync.OwnArticles(t.Context(), "loc",
		workflow.IssueRef{Provider: workflow.IssueProviderLocal, Key: "L-1"}, ids)
	if err != nil || !slices.Equal(got, ids) {
		t.Fatalf("local: %v %v", got, err)
	}
}

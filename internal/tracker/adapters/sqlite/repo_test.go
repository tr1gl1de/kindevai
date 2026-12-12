package sqlite

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

var now = time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)

// setup creates project p1 with the default board and returns the repository and the columns by category.
func setup(t *testing.T) (*Repository, map[domain.Category]string) {
	t.Helper()
	d := dbtest.Open(t)
	ctx := t.Context()
	if _, err := d.ExecContext(ctx, "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'demo', 'Demo', 'x')"); err != nil {
		t.Fatal(err)
	}
	r := New(d)
	s := domain.Settings{ProjectID: "p1", Provider: domain.ProviderLocal, Key: "DEMO", NextSeq: 1, UpdatedAt: now}
	if err := r.SaveSettings(ctx, &s); err != nil {
		t.Fatal(err)
	}
	n := 0
	cols := domain.DefaultColumns("p1", func() string { n++; return fmt.Sprint("c", n) }, now)
	if err := r.SaveColumns(ctx, "p1", cols); err != nil {
		t.Fatal(err)
	}
	byCat := map[domain.Category]string{}
	for _, c := range cols {
		byCat[c.Category] = c.ID
	}
	return r, byCat
}

func addIssues(t *testing.T, ctx context.Context, r *Repository, column string, n, from int, mutate func(*domain.Issue)) {
	t.Helper()
	ranks := domain.SpreadRanks(n)
	for k := range n {
		num := from + k
		i := domain.Issue{ID: fmt.Sprint("i", num), ProjectID: "p1", Number: num, ColumnID: column, Rank: ranks[k],
			Title: fmt.Sprint("Card ", num), Priority: domain.PriorityNormal, CreatedAt: now,
			UpdatedAt: now.Add(time.Duration(num) * time.Minute)}
		if mutate != nil {
			mutate(&i)
		}
		if err := r.CreateIssue(ctx, &i); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSettingsSaveBumpsVersionAndKeyIsUnique(t *testing.T) {
	t.Parallel()
	r, _ := setup(t)
	ctx := t.Context()
	s, err := r.Settings(ctx, "p1")
	if err != nil || s.Key != "DEMO" || s.BoardVersion != 1 {
		t.Fatalf("settings = %+v, %v", s, err)
	}
	s.StateMap = map[string]domain.Category{"VERIFYING": domain.CategoryReview}
	if err := r.SaveSettings(ctx, &s); err != nil || s.BoardVersion != 2 {
		t.Fatalf("save = %v, version %d", err, s.BoardVersion)
	}
	if err := r.BumpBoard(ctx, "p1"); err != nil {
		t.Fatal(err)
	}
	got, err := r.SettingsByKey(ctx, "DEMO")
	if err != nil || got.BoardVersion != 3 || got.StateMap["VERIFYING"] != domain.CategoryReview {
		t.Fatalf("by key = %+v, %v", got, err)
	}
	if _, err := r.db.ExecContext(ctx, "INSERT INTO projects(id, slug, name, created_at) VALUES ('p2', 'demo2', 'D', 'x')"); err != nil {
		t.Fatal(err)
	}
	other := domain.Settings{ProjectID: "p2", Provider: domain.ProviderLocal, Key: "DEMO", NextSeq: 1, UpdatedAt: now}
	if err := r.SaveSettings(ctx, &other); !errors.Is(err, domain.ErrKeyTaken) {
		t.Fatalf("duplicate key = %v", err)
	}
}

// KIN-268: the Overview asks whether a missing YouTrack connection matters to any project.
func TestAnyOnYouTrack(t *testing.T) {
	t.Parallel()
	r, _ := setup(t) // one project on the built-in board
	ctx := t.Context()
	if ok, err := r.AnyOnYouTrack(ctx); err != nil || ok {
		t.Fatalf("built-in board only = %v, %v", ok, err)
	}
	s, err := r.Settings(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	s.Provider = domain.ProviderYouTrack
	if err := r.SaveSettings(ctx, &s); err != nil {
		t.Fatal(err)
	}
	if ok, err := r.AnyOnYouTrack(ctx); err != nil || !ok {
		t.Fatalf("a project on YouTrack = %v, %v", ok, err)
	}
}

func TestIssueOptimisticSaveAndDelete(t *testing.T) {
	t.Parallel()
	r, cols := setup(t)
	ctx := t.Context()
	addIssues(t, ctx, r, cols[domain.CategoryTodo], 1, 1, nil)
	i, err := r.Issue(ctx, "i1")
	if err != nil || i.Version != 1 {
		t.Fatalf("issue = %+v, %v", i, err)
	}
	stale := i
	i.Title = "Renamed"
	if err := r.SaveIssue(ctx, &i); err != nil || i.Version != 2 {
		t.Fatalf("save = %v, version %d", err, i.Version)
	}
	if err := r.SaveIssue(ctx, &stale); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale save = %v", err)
	}
	if err := r.DeleteIssue(ctx, "i1", 1); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("stale delete = %v", err)
	}
	if err := r.DeleteIssue(ctx, "i1", 2); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Issue(ctx, "i1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleted = %v", err)
	}
}

func TestColumnDeleteRefusedWhileNotEmpty(t *testing.T) {
	t.Parallel()
	r, cols := setup(t)
	ctx := t.Context()
	addIssues(t, ctx, r, cols[domain.CategoryTodo], 1, 1, nil)
	all, err := r.Columns(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	var without []domain.Column
	for _, c := range all {
		if c.Category != domain.CategoryTodo {
			without = append(without, c)
		}
	}
	if err := r.SaveColumns(ctx, "p1", without); !errors.Is(err, domain.ErrColumnNotEmpty) {
		t.Fatalf("delete non-empty column = %v", err)
	}
}

func TestBoardDoneLimitFiltersAndBlockers(t *testing.T) {
	t.Parallel()
	r, cols := setup(t)
	ctx := t.Context()
	addIssues(t, ctx, r, cols[domain.CategoryDone], 60, 1, nil)
	addIssues(t, ctx, r, cols[domain.CategoryTodo], 3, 100, func(i *domain.Issue) {
		if i.Number == 101 {
			i.Priority, i.Assignee, i.Title = domain.PriorityHigh, domain.AssigneeAgent, "50%_done"
		}
	})
	got, err := r.Board(ctx, app.BoardFilter{ProjectID: "p1", DoneLimit: 50})
	if err != nil || len(got) != 53 {
		t.Fatalf("board = %d cards, %v", len(got), err)
	}
	if got[0].ColumnID != cols[domain.CategoryTodo] || got[0].Description != "" {
		t.Fatalf("board order: first %+v", got[0])
	}
	for _, i := range got {
		if i.ColumnID == cols[domain.CategoryDone] && i.Number <= 10 {
			t.Fatalf("done column keeps only the newest cards, got %d", i.Number)
		}
	}
	for name, f := range map[string]app.BoardFilter{
		"priority": {Priority: domain.PriorityHigh},
		"assignee": {Assignee: domain.AssigneeAgent},
		"query":    {Query: "50%_"},
		"number":   {Number: 101},
	} {
		f.ProjectID = "p1"
		got, err := r.Board(ctx, f)
		if err != nil || len(got) != 1 || got[0].Number != 101 {
			t.Errorf("%s filter = %d cards, %v", name, len(got), err)
		}
	}
	if got, _ := r.Board(ctx, app.BoardFilter{ProjectID: "p1", Query: "%"}); len(got) != 1 {
		t.Errorf("LIKE wildcards are literal: %d cards", len(got))
	}
	// i100 blocks i102 (open); done i1 blocks i101 (closed).
	for _, l := range []domain.Link{{From: "i100", To: "i102", Kind: domain.LinkBlocks}, {From: "i1", To: "i101", Kind: domain.LinkBlocks}} {
		l.CreatedAt = now
		if err := r.AddLink(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	open, err := r.OpenBlockers(ctx, []string{"i101", "i102"})
	if err != nil || len(open) != 1 || open["i102"][0] != "i100" {
		t.Fatalf("open blockers = %v, %v", open, err)
	}
	blocked, err := r.Board(ctx, app.BoardFilter{ProjectID: "p1", BlockedOnly: true})
	if err != nil || len(blocked) != 1 || blocked[0].ID != "i102" {
		t.Fatalf("blocked = %+v, %v", blocked, err)
	}
	g, err := r.BlocksGraph(ctx, "p1")
	if err != nil || len(g) != 2 {
		t.Fatalf("graph = %v, %v", g, err)
	}
}

// RFC §11: the board of 2 000 cards is read with a fixed number of queries; this guards against an N+1 creeping
// in (it would take seconds here) without timing the machine.
func TestBoardOfTwoThousandCards(t *testing.T) {
	t.Parallel()
	r, cols := setup(t)
	ctx := t.Context()
	addIssues(t, ctx, r, cols[domain.CategoryTodo], 2000, 1, nil)
	start := time.Now()
	got, err := r.Board(ctx, app.BoardFilter{ProjectID: "p1"})
	if err != nil || len(got) != 2000 {
		t.Fatalf("board = %d, %v", len(got), err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("board of 2000 cards took %v", d)
	}
}

func TestRespreadKeepsOrder(t *testing.T) {
	t.Parallel()
	r, cols := setup(t)
	ctx := t.Context()
	addIssues(t, ctx, r, cols[domain.CategoryTodo], 5, 1, nil)
	before, _ := r.ColumnRanks(ctx, cols[domain.CategoryTodo])
	if err := r.Respread(ctx, cols[domain.CategoryTodo]); err != nil {
		t.Fatal(err)
	}
	after, _ := r.ColumnRanks(ctx, cols[domain.CategoryTodo])
	if len(after) != len(before) {
		t.Fatalf("ranks = %v", after)
	}
	got, _ := r.Board(ctx, app.BoardFilter{ProjectID: "p1"})
	for k, i := range got {
		if i.Number != k+1 {
			t.Fatalf("order after respread: %d at %d", i.Number, k)
		}
	}
}

func TestCommentsAndEvents(t *testing.T) {
	t.Parallel()
	r, cols := setup(t)
	ctx := t.Context()
	addIssues(t, ctx, r, cols[domain.CategoryTodo], 1, 1, nil)
	for n := range 3 {
		c := domain.Comment{ID: fmt.Sprint("m", n), IssueID: "i1", AuthorKind: domain.AuthorUser, AuthorID: "u1",
			Body: fmt.Sprint("c", n), CreatedAt: now.Add(time.Duration(n) * time.Second)}
		if err := r.SaveComment(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	c, _ := r.Comment(ctx, "m0")
	c.DeletedAt = &now
	if err := r.SaveComment(ctx, c); err != nil {
		t.Fatal(err)
	}
	page, err := r.CommentsPage(ctx, "i1", 1, 5)
	if err != nil || len(page) != 2 || page[0].ID != "m1" {
		t.Fatalf("page = %+v, %v", page, err)
	}
	if got, _ := r.Comment(ctx, "m0"); got.DeletedAt == nil || got.Body == "c0" {
		t.Fatalf("deleted comment keeps its body: %+v", got)
	}
	var evs []domain.IssueEvent
	for n := range 5 {
		evs = append(evs, domain.IssueEvent{IssueID: "i1", At: now, Actor: "user:u1", Field: fmt.Sprint("f", n)})
	}
	if err := r.AppendEvents(ctx, evs); err != nil {
		t.Fatal(err)
	}
	got, err := r.Events(ctx, "i1", 2)
	if err != nil || len(got) != 2 || got[0].Field != "f3" || got[1].Field != "f4" {
		t.Fatalf("events = %+v, %v", got, err)
	}
}

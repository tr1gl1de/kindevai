package domain

import (
	"strings"
	"testing"
	"time"
)

func TestBoardSchemaNormalizeAndColumnOf(t *testing.T) {
	t.Parallel()
	s := BoardSchema{Source: BoardFromAgile, Field: "State", Columns: []BoardColumn{
		{Name: "To do\n", States: []string{"Open", "", "Reopened"}},
		{States: []string{"In Progress"}, WIPLimit: -1},
		{Name: "Empty"},
		{Name: "Twice", States: []string{"open"}},
		{Name: "Done", States: []string{"Fixed"}, Resolved: true},
	}}.Normalize()
	if len(s.Columns) != 3 || s.Columns[0].Name != "To do" || s.Columns[1].Name != "In Progress" || s.Columns[1].WIPLimit != 0 {
		t.Fatalf("%+v", s.Columns)
	}
	for state, want := range map[string]string{"open": "c0", "Reopened": "c0", "In progress": "c1", "Fixed": "c2", "Strange": OtherColumn, "": OtherColumn} {
		if got := s.ColumnOf(state); got != want {
			t.Errorf("%q is in %s, want %s", state, got, want)
		}
	}
}

func TestBoardIssueOf(t *testing.T) {
	t.Parallel()
	ok := BoardIssue{ID: "SHOP-7", Project: "SHOP", Updated: 1, Summary: strings.Repeat("ю", 400), Tags: []string{"a", "a", " ", "b\u202e"}}
	got, fine := ok.Of("SHOP")
	if !fine || got.Number() != 7 || len([]rune(got.Summary)) != MaxBoardText || strings.Join(got.Tags, "|") != "a|b" {
		t.Fatalf("%v %+v", fine, got)
	}
	for name, i := range map[string]BoardIssue{"another project": {ID: "OPS-1", Project: "OPS", Updated: 1}, "no id": {Project: "SHOP", Updated: 1},
		"an id of another project": {ID: "OPS-1", Project: "SHOP", Updated: 1}, "a path": {ID: "SHOP-1/../x", Project: "SHOP", Updated: 1}, "no time": {ID: "SHOP-1", Project: "SHOP"}} {
		if _, ok := i.Of("SHOP"); ok {
			t.Errorf("%s is taken", name)
		}
	}
}

func TestBoardSyncPassSurvivesMovingPages(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	b := BoardSync{Schema: BoardSchema{Field: "State"}}
	if b.Advance([]BoardIssue{{Updated: 90}, {Updated: 80}}, true, MaxBoardIssues, now) || b.PassSkip != 2 || b.ReadyAt != nil {
		t.Fatalf("first page: %+v", b)
	}
	if !b.Advance([]BoardIssue{{Updated: 70}}, false, MaxBoardIssues, now) || b.Cursor != 90 || b.PassSkip != 0 || b.ReadyAt == nil {
		t.Fatalf("last page: %+v", b)
	}
	// Changes only: the pass ends at what the copy already has, and what it saw first is the next cursor.
	if !b.Advance([]BoardIssue{{Updated: 120}, {Updated: 89}}, true, MaxBoardIssues, now) || b.Cursor != 120 {
		t.Fatalf("changes: %+v", b)
	}
	if !b.Advance(nil, false, MaxBoardIssues, now) || b.Cursor != 120 {
		t.Fatalf("nothing: %+v", b)
	}
	b.UseSchema(BoardSchema{Field: "Stage"}, now)
	if b.Cursor != 0 {
		t.Fatal("another state field needs every issue again")
	}
}

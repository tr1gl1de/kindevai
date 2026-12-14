package youtrack_test

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

var boardDay = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

func boardClient(t *testing.T, states ...youtracktest.State) (*youtracktest.Server, *youtrack.Client, domain.Secret) {
	t.Helper()
	srv := youtracktest.New(t, "SHOP", states...)
	secret, err := domain.NewYouTrackToken(srv.Token)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{}
	t.Cleanup(tr.CloseIdleConnections)
	return srv, &youtrack.Client{HTTP: &http.Client{Transport: tr}, Now: func() time.Time { return boardDay }}, secret
}

func states(names ...string) []youtracktest.State {
	out := make([]youtracktest.State, len(names))
	for i, n := range names {
		out[i] = youtracktest.State{Name: n, Resolved: n == "Done"}
	}
	return out
}

func TestBoardIssuesReadWhatABoardShows(t *testing.T) {
	t.Parallel()
	srv, c, tok := boardClient(t, states("Open", "Done")...)
	at := boardDay.UnixMilli()
	srv.Add(
		youtracktest.Issue{ID: "SHOP-1", Summary: "Old", State: "Done", Resolved: true, Updated: at - 72*3600_000, Description: "secret text"},
		youtracktest.Issue{ID: "SHOP-2", Summary: "New", State: "Open", Priority: "Critical", Tags: []string{"ui"}, Updated: at, Limited: true,
			Assignee: youtracktest.User{Login: "anna", Name: "Anna K"}},
		youtracktest.Issue{ID: "SHOP-3", Summary: "Nothing set", Updated: at - 1},
		youtracktest.Issue{ID: "SHOP-4", Summary: "Not for the token", Updated: at, Hidden: true},
	)
	got, err := c.BoardIssues(t.Context(), srv.URL, tok, app.BoardQuery{ShortName: "SHOP", StateField: "State", Top: 10})
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.BoardIssue{
		{ID: "SHOP-2", Project: "SHOP", Summary: "New", State: "Open", Priority: "Critical", AssigneeLogin: "anna", AssigneeName: "Anna K", Tags: []string{"ui"}, Updated: at, Restricted: true},
		{ID: "SHOP-3", Project: "SHOP", Summary: "Nothing set", Updated: at - 1},
		{ID: "SHOP-1", Project: "SHOP", Summary: "Old", State: "Done", Updated: at - 72*3600_000, Resolved: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	// Only what changed, from the day before the cursor on.
	got, err = c.BoardIssues(t.Context(), srv.URL, tok, app.BoardQuery{ShortName: "SHOP", Since: at, Top: 10})
	if err != nil || len(got) != 2 || got[0].State != "Open" {
		t.Fatalf("changes: %+v %v", got, err)
	}
	ids, err := c.BoardIssueIDs(t.Context(), srv.URL, tok, "SHOP", 1, 1)
	if err != nil || len(ids) != 1 {
		t.Fatalf("ids: %v %v", ids, err)
	}
	if _, err := c.BoardIssue(t.Context(), srv.URL, tok, "SHOP-4", "State"); !errors.Is(err, domain.ErrIssueNotFound) {
		t.Fatalf("hidden issue: %v", err)
	}
	if i, err := c.BoardIssue(t.Context(), srv.URL, tok, "SHOP-2", "State"); err != nil || !reflect.DeepEqual(i, want[0]) {
		t.Fatalf("one issue: %+v %v", i, err)
	}
	if _, err := c.BoardIssues(t.Context(), srv.URL, tok, app.BoardQuery{ShortName: "GONE", Top: 10}); !errors.Is(err, app.ErrYouTrackProjectMissing) {
		t.Fatalf("unknown project: %v", err)
	}
	if srv.Seen("secret") > 0 {
		t.Fatal("the request asked for more than a board shows")
	}
}

func TestBoardSchemaTakesTheBestSourceTheTokenMayRead(t *testing.T) {
	t.Parallel()
	srv, c, tok := boardClient(t, states("Open", "In Progress", "Done")...)
	read := func() domain.BoardSchema {
		t.Helper()
		s, err := c.BoardSchema(t.Context(), srv.URL, tok, "SHOP")
		if err != nil {
			t.Fatal(err)
		}
		return s.Normalize()
	}
	col := func(n int, name string, resolved bool) domain.BoardColumn {
		return domain.BoardColumn{ID: fmt.Sprint("c", n), Name: name, States: []string{name}, Resolved: resolved}
	}
	field := domain.BoardSchema{Source: domain.BoardFromField, Field: "State", Columns: []domain.BoardColumn{col(0, "Open", false), col(1, "In Progress", false), col(2, "Done", true)}}
	if got := read(); !reflect.DeepEqual(got, field) {
		t.Fatalf("state field: %+v", got)
	}
	srv.Do(func(s *youtracktest.Server) {
		s.Agiles = []youtracktest.Agile{
			{Name: "Another team", Projects: []string{"OPS"}, Columns: states("X")},
			{Name: "Everything", Projects: []string{"OPS", "SHOP"}, Columns: states("Open")},
			{Name: "Shop", Projects: []string{"SHOP"}, Columns: states("Open", "Done")},
		}
	})
	agile := domain.BoardSchema{Source: domain.BoardFromAgile, Field: "State", Board: "Shop", Columns: []domain.BoardColumn{col(0, "Open", false), col(1, "Done", true)}}
	if got := read(); !reflect.DeepEqual(got, agile) {
		t.Fatalf("agile board: %+v", got)
	}
	srv.Do(func(s *youtracktest.Server) { s.Status["/api/agiles"] = http.StatusForbidden })
	if got := read(); !reflect.DeepEqual(got, field) {
		t.Fatalf("agile boards refused: %+v", got)
	}
	srv.Do(func(s *youtracktest.Server) { s.Status["/api/admin"] = http.StatusForbidden })
	if got := read(); got.Source != domain.BoardFromIssues || len(got.Columns) != 0 {
		t.Fatalf("neither may be read: %+v", got)
	}
	for _, status := range []int{http.StatusUnauthorized, http.StatusTooManyRequests, http.StatusBadGateway} {
		srv.Do(func(s *youtracktest.Server) { s.Status["/api/agiles"] = status })
		var se *app.StatusError
		if _, err := c.BoardSchema(t.Context(), srv.URL, tok, "SHOP"); !errors.As(err, &se) || se.Status != status {
			t.Errorf("HTTP %d: %v", status, err)
		}
	}
}

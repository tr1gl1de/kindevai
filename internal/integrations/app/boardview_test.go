package app_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

type viewers map[string]bool // "project/user"

func (v viewers) CanView(_ context.Context, projectID, userID string) (bool, error) {
	return userID == owner.UserID || v[projectID+"/"+userID], nil
}

type issueWork map[string]app.IssueWork

func (w issueWork) IssueWork(context.Context, string) (map[string]app.IssueWork, error) {
	return w, nil
}

type viewEnv struct {
	*boardEnv
	boards  *app.Boards
	details *app.IssueDetails
	work    issueWork
}

func newViewEnv(t *testing.T) *viewEnv {
	t.Helper()
	e := &viewEnv{boardEnv: newBoardEnv(t), work: issueWork{}}
	e.details = &app.IssueDetails{Integrations: e.svc, Store: e.repo, Source: e.board.Source.(*youtrack.Client)}
	e.boards = &app.Boards{Integrations: e.svc, Store: e.repo, Viewers: viewers{"p1/bob1": true}, Work: e.work, Details: e.details}
	return e
}

// deliver runs the queued readings of issue pages.
func (e *viewEnv) deliver(t *testing.T) int {
	t.Helper()
	n := 0
	for _, m := range e.out.take(app.TopicYouTrackDetails) {
		if err := e.details.HandleDetails(t.Context(), messaging.Delivery{Topic: m.Topic, Key: m.Key, Payload: m.Payload, Attempt: 1}); err != nil {
			t.Fatal(err)
		}
		n++
	}
	return n
}

func ids(cards []app.BoardCard, column string) string {
	var out []string
	for _, c := range cards {
		if column == "" || c.ColumnID == column {
			out = append(out, strings.TrimPrefix(c.ID, "SHOP-"))
		}
	}
	return strings.Join(out, " ")
}

func TestBoardViewColumnsFiltersAndSearch(t *testing.T) {
	t.Parallel()
	e := newViewEnv(t)
	at := func(n int) int64 { return e.now.Add(time.Duration(n) * time.Minute).UnixMilli() }
	anna := youtracktest.User{Login: "anna", Name: "Анна"}
	e.yt.Do(func(s *youtracktest.Server) { s.States = ytStates("Open", "In Progress", "Done") })
	e.yt.Add(
		youtracktest.Issue{ID: "SHOP-1", Summary: "Корзина: 100% скидка", State: "Open", Priority: "Major", Assignee: anna, Tags: []string{"ui"}, Updated: at(1)},
		youtracktest.Issue{ID: "SHOP-2", Summary: "Оплата", State: "Open", Tags: []string{"api", "ui"}, Updated: at(2)},
		youtracktest.Issue{ID: "SHOP-3", Summary: "Доставка", State: "In Progress", Assignee: anna, Updated: at(3)},
		youtracktest.Issue{ID: "SHOP-4", Summary: "План 3", State: "Done", Resolved: true, Updated: at(4)},
		youtracktest.Issue{ID: "SHOP-5", Summary: "Секрет", State: "Open", Limited: true, Updated: at(5), Tags: []string{"hidden-tag"}},
		youtracktest.Issue{ID: "SHOP-6", Summary: "Без состояния", Updated: at(6)},
	)
	e.cycle(t)
	e.work["SHOP-3"] = app.IssueWork{Task: app.IssueTask{ID: "t1", State: "RUNNING"}}
	board := func(who auth.Principal, f app.BoardFilter) app.BoardPageView {
		t.Helper()
		v, _, err := e.boards.Board(t.Context(), who, "p1", f)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	v := board(bob, app.BoardFilter{})
	if len(v.Columns) != 4 || v.Columns[0].Name != "Open" || v.Columns[0].Count != 2 || !v.Columns[2].Resolved || v.Columns[3].ID != domain.OtherColumn {
		t.Fatalf("columns %+v", v.Columns)
	}
	if ids(v.Issues, "c0") != "2 1" || ids(v.Issues, "c1") != "3" || ids(v.Issues, domain.OtherColumn) != "6" {
		t.Fatalf("a member's board: %q", ids(v.Issues, ""))
	}
	if v.Facets.Tags[0] != "api" || len(v.Facets.Tags) != 2 || len(v.Facets.Assignees) != 1 || strings.Join(v.Facets.States, ",") != "Open,In Progress,Done" {
		t.Fatalf("facets %+v", v.Facets)
	}
	if got := ids(board(owner, app.BoardFilter{}).Issues, "c0"); got != "5 2 1" {
		t.Fatalf("the Owner sees the restricted issue: %q", got)
	}
	for name, c := range map[string]struct {
		f    app.BoardFilter
		want string
	}{
		"assignee": {app.BoardFilter{Assignee: "anna"}, "1 3"}, "nobody": {app.BoardFilter{Assignee: app.NoAssignee, State: "Open"}, "2"},
		"tag": {app.BoardFilter{Tag: "ui"}, "2 1"}, "priority": {app.BoardFilter{Priority: "Major"}, "1"},
		"title in another case": {app.BoardFilter{Query: "КОРЗ"}, "1"}, "a percent sign": {app.BoardFilter{Query: "0%"}, "1"}, "only percent": {app.BoardFilter{Query: "%%"}, ""},
		"id": {app.BoardFilter{Query: "shop-3"}, "3"}, "number, or in a title": {app.BoardFilter{Query: "3"}, "3 4"}, "restricted by id": {app.BoardFilter{Query: "SHOP-5"}, ""},
		"agent": {app.BoardFilter{Agent: true}, "3"},
	} {
		if got := ids(board(bob, c.f).Issues, ""); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	list, err := e.boards.List(t.Context(), bob, "p1", app.BoardFilter{}, 1)
	if err != nil || list.Total != 5 || ids(list.Issues, "") != "4 3 2 1" {
		t.Fatalf("list %+v %v", list, err)
	}
}

func TestBoardViewIsBoundedAndHasAVersion(t *testing.T) {
	t.Parallel()
	e := newViewEnv(t)
	e.fill(800) // 720 open, 80 done
	e.cycle(t)
	v, version, err := e.boards.Board(t.Context(), bob, "p1", app.BoardFilter{})
	if err != nil || v.Columns[0].Count != 720 || v.Columns[0].Shown != app.BoardColumnLimit || v.Columns[2].Shown != app.BoardDoneLimit {
		t.Fatalf("%+v %v", v.Columns, err)
	}
	same := func() bool {
		t.Helper()
		now, err := e.boards.Version(t.Context(), bob, "p1")
		if err != nil {
			t.Fatal(err)
		}
		return now == version
	}
	if !same() {
		t.Fatal("the version of an unchanged board changes")
	}
	e.work["SHOP-1"] = app.IssueWork{Task: app.IssueTask{ID: "t1", State: "RUNNING"}}
	if same() {
		t.Fatal("an agent's start does not change the version")
	}
}

func TestBoardViewSaysWhoMayLook(t *testing.T) {
	t.Parallel()
	e := newViewEnv(t)
	e.fill(1)
	e.cycle(t)
	look := func(who auth.Principal, project string) error {
		_, _, err := e.boards.Board(t.Context(), who, project, app.BoardFilter{})
		_, lerr := e.boards.List(t.Context(), who, project, app.BoardFilter{}, 0)
		_, ierr := e.boards.Issue(t.Context(), who, project, "SHOP-1", false)
		if !errors.Is(lerr, err) || !errors.Is(ierr, err) {
			t.Errorf("board, list and issue disagree: %v, %v, %v", err, lerr, ierr)
		}
		return err
	}
	stranger := auth.Principal{UserID: "eve"}
	if err := look(stranger, "p1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a stranger: %v", err)
	}
	if err := look(bob, "p1"); err != nil {
		t.Fatalf("a member of an open board: %v", err)
	}
	if _, err := e.boards.SetAccess(t.Context(), bob, "p1", "members"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("a member changes who sees the board: %v", err)
	}
	if a, err := e.boards.SetAccess(t.Context(), owner, "p1", "owner"); err != nil || a != domain.BoardForOwner {
		t.Fatalf("%v %v", a, err)
	}
	if err := look(bob, "p1"); !errors.Is(err, app.ErrBoardClosed) {
		t.Fatalf("a member of a closed board: %v", err)
	}
	if err := look(owner, "p1"); err != nil {
		t.Fatalf("the Owner: %v", err)
	}
	e.local["p1"] = true
	if err := look(owner, "p1"); !errors.Is(err, domain.ErrLocalTracker) {
		t.Fatalf("the built-in board: %v", err)
	}
}

func TestIssuePageReadsInTheBackgroundAndHidesWhatIsRestricted(t *testing.T) {
	t.Parallel()
	e := newViewEnv(t)
	at := e.now.UnixMilli()
	e.yt.Add(
		youtracktest.Issue{ID: "SHOP-1", Summary: "One", State: "Open", Updated: at, Created: at, Description: "Text",
			Comments:    []youtracktest.Comment{{Author: youtracktest.User{Login: "anna", Name: "Anna"}, Text: "for all", Created: at}, {Text: "for some", Limited: true}, {Text: "gone", Deleted: true}},
			Attachments: []youtracktest.Attachment{{Name: "a.png", Mime: "image/png", Size: 10}},
			Links:       []youtracktest.Link{{Name: "Depend", Direction: "INWARD", SourceToTarget: "is required for", TargetToSource: "depends on", Issues: []string{"SHOP-2", "SHOP-3", "OPS-1"}}}},
		youtracktest.Issue{ID: "SHOP-2", Summary: "Two", Updated: at},
		youtracktest.Issue{ID: "SHOP-3", Summary: "Three", Updated: at, Limited: true},
		youtracktest.Issue{ID: "OPS-1", Summary: "Another team's", Updated: at},
	)
	e.cycle(t)
	page := func(who auth.Principal, fresh bool) app.BoardIssueView {
		t.Helper()
		v, err := e.boards.Issue(t.Context(), who, "p1", "SHOP-1", fresh)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := e.yt.Seen("GET")
	if v := page(bob, false); !v.Loading || v.Detail != nil || v.Card.Summary != "One" {
		t.Fatalf("at first: %+v", v)
	}
	page(bob, false)
	if e.yt.Seen("GET") != before {
		t.Fatal("the request itself asked YouTrack")
	}
	if n := e.deliver(t); n != 1 {
		t.Fatalf("%d readings for one page", n)
	}
	d := page(bob, false).Detail
	if d == nil || d.Description != "Text" || len(d.Comments) != 1 || d.Comments[0].Author != "Anna" || len(d.Attachments) != 1 {
		t.Fatalf("%+v", d)
	}
	if fmt.Sprint(d.Links) != "[{depends on blocked_by SHOP-2 Two false false} {depends on blocked_by OPS-1  false false}]" {
		t.Fatalf("a member's links: %v", d.Links)
	}
	if d := page(owner, false).Detail; len(d.Comments) != 2 || len(d.Links) != 3 || d.Links[2].Summary == "" {
		t.Fatalf("the Owner's page: %+v", d)
	}
	// Restricted or unknown issues do not exist for a member.
	for _, id := range []string{"SHOP-3", "SHOP-99", "OPS-1", "../x"} {
		if _, err := e.boards.Issue(t.Context(), bob, "p1", id, false); !errors.Is(err, domain.ErrIssueNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
	// A failure is said and what was read stays; it is tried again only when somebody asks.
	e.yt.Do(func(s *youtracktest.Server) { s.Status["/api/issues"] = http.StatusForbidden })
	page(bob, true)
	e.deliver(t)
	if v := page(bob, false); v.Problem != domain.ProblemUnauthorized || v.Detail == nil || v.Loading {
		t.Fatalf("refused: %+v", v)
	}
	// Another token may see less: what the old one read is gone.
	if err := e.replaceConnection(t.Context(), e.yt.URL, "perm:another.token"); err != nil {
		t.Fatal(err)
	}
	if r, err := e.details.Get(t.Context(), "bob1", "p1", "SHOP-1", false); err != nil || r.Detail != nil {
		t.Fatalf("after another token: %+v %v", r, err)
	}
}

// Opening issue after issue neither floods YouTrack nor fills the outbox, and a failure is not the last word.
func TestIssuePagesAreReadWithinBounds(t *testing.T) {
	t.Parallel()
	e := newViewEnv(t)
	e.fill(60)
	e.cycle(t)
	allowed := 100
	e.details.Allow = func(string) bool { allowed--; return allowed >= 0 }
	open := func(n int) app.BoardIssueView {
		t.Helper()
		v, err := e.boards.Issue(t.Context(), bob, "p1", fmt.Sprint("SHOP-", n), false)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for n := 1; n <= 60; n++ {
		open(n)
	}
	if n := e.deliver(t); n != 10 {
		t.Fatalf("%d readings at once", n)
	}
	allowed = 0
	if v := open(59); v.Loading || v.Problem != domain.ProblemRateLimited {
		t.Fatalf("over the person's limit: %+v", v)
	}
	allowed = 5
	e.yt.Do(func(s *youtracktest.Server) { s.Status["/api/issues"] = http.StatusBadGateway })
	open(59)
	e.deliver(t)
	if v := open(59); v.Problem != domain.ProblemUnreachable || v.Loading {
		t.Fatalf("after a failure: %+v", v)
	}
	e.now = e.now.Add(2 * time.Minute)
	if v := open(59); !v.Loading {
		t.Fatalf("a while later: %+v", v)
	}
}

func TestIssuePageOfADeletedIssueRemovesItFromTheBoard(t *testing.T) {
	t.Parallel()
	e := newViewEnv(t)
	e.fill(2)
	e.cycle(t)
	e.yt.Do(func(s *youtracktest.Server) { delete(s.Issues, "SHOP-1") })
	if _, err := e.boards.Issue(t.Context(), bob, "p1", "SHOP-1", false); err != nil {
		t.Fatal(err)
	}
	e.deliver(t)
	if _, err := e.boards.Issue(t.Context(), bob, "p1", "SHOP-1", false); !errors.Is(err, domain.ErrIssueNotFound) {
		t.Fatalf("%v", err)
	}
	if n := e.count(t, "1"); n != 1 {
		t.Fatalf("%d issues", n)
	}
}

func TestRefreshWaitsForARateLimit(t *testing.T) {
	t.Parallel()
	e := newViewEnv(t)
	e.fill(1)
	e.cycle(t)
	if err := e.boards.Refresh(t.Context(), bob, "p1"); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.repo.BoardSync(t.Context(), "p1"); !st.Due(e.now, time.Hour) {
		t.Fatal("not due after a refresh")
	}
	e.yt.Do(func(s *youtracktest.Server) { s.Status["/api/issues"], s.Retry = http.StatusTooManyRequests, 600 })
	e.cycle(t)
	if err := e.boards.Refresh(t.Context(), bob, "p1"); err != nil {
		t.Fatal(err)
	}
	if st, _ := e.repo.BoardSync(t.Context(), "p1"); st.Due(e.now, time.Minute) {
		t.Fatal("a refresh breaks the pause YouTrack asked for")
	}
}

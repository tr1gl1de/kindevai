package app_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// The copy of a YouTrack project's issues (KIN-377), on a real database and a YouTrack as strict as the real one.

type boardEnv struct {
	*env
	db    *sql.DB
	repo  *sqlite.Repository
	yt    *youtracktest.Server
	board *app.IssueBoard
	local map[string]bool // projects on the built-in board
}

func (e *boardEnv) UsesYouTrack(_ context.Context, projectID string) (bool, error) {
	return !e.local[projectID], nil
}
func (e *boardEnv) UseYouTrack(_ context.Context, _ auth.Principal, projectID string) error {
	delete(e.local, projectID)
	return nil
}
func (e *boardEnv) CheckUseYouTrack(context.Context, auth.Principal, string) error { return nil }

func ytStates(names ...string) []youtracktest.State {
	out := make([]youtracktest.State, len(names))
	for i, n := range names {
		out[i] = youtracktest.State{Name: n, Resolved: n == "Done"}
	}
	return out
}

func newBoardEnv(t *testing.T) *boardEnv {
	t.Helper()
	d := dbtest.Open(t)
	for _, q := range []string{
		"INSERT INTO users(id, login, password_hash, platform_role, created_at) VALUES ('owner1', 'owner', 'h', 'owner', 'x')",
		"INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'alpha', 'Alpha', 'x'), ('p2', 'beta', 'Beta', 'x')",
	} {
		if _, err := d.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	e := &boardEnv{env: newEnv(t), db: d, repo: sqlite.New(d), yt: youtracktest.New(t, "SHOP", ytStates("Open", "In Progress", "Done")...),
		local: map[string]bool{}}
	clock := func() time.Time { return e.now }
	e.yt.Do(func(s *youtracktest.Server) { s.Now = clock })
	e.svc.Store, e.svc.Vault.Store, e.svc.Trackers = e.repo, e.repo, e
	e.svc.Tx = db.Transactor{DB: d}
	tr := &http.Transport{}
	t.Cleanup(tr.CloseIdleConnections)
	e.restart(&youtrack.Client{HTTP: &http.Client{Transport: tr}, Now: clock})
	if _, err := e.svc.ConfigureYouTrack(t.Context(), owner, e.yt.URL, e.yt.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.BindYouTrackProject(t.Context(), owner, "p1", "SHOP", "members"); err != nil {
		t.Fatal(err)
	}
	return e
}

type openHealth struct{ app.Health }

func (openHealth) Allow(string) bool                     { return true }
func (openHealth) Status(string) messaging.AdapterStatus { return messaging.AdapterStatus{} }

func (e *boardEnv) restart(c *youtrack.Client) {
	e.board = &app.IssueBoard{Integrations: e.svc, Store: e.repo, Source: c, Health: openHealth{}}
}

// fill adds n issues, SHOP-1 the oldest; every tenth one is done.
func (e *boardEnv) fill(n int) {
	issues := make([]youtracktest.Issue, n)
	for i := range issues {
		at := e.now.Add(-time.Duration(n-i) * time.Minute).UnixMilli()
		issues[i] = youtracktest.Issue{ID: fmt.Sprint("SHOP-", i+1), Summary: fmt.Sprint("Issue ", i+1), State: "Open", Created: at, Updated: at}
		if i%10 == 9 {
			issues[i].State, issues[i].Resolved = "Done", true
		}
	}
	e.yt.Add(issues...)
}

// cycle lets the poll interval pass and syncs.
func (e *boardEnv) cycle(t *testing.T) domain.BoardSync {
	t.Helper()
	e.now = e.now.Add(time.Minute)
	if err := e.board.SyncOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	st, err := e.repo.BoardSync(t.Context(), "p1")
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func (e *boardEnv) count(t *testing.T, where string) int {
	t.Helper()
	var n int
	if err := e.db.QueryRowContext(t.Context(), "SELECT count(*) FROM youtrack_issues WHERE "+where).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestBoardReadsFiveThousandIssuesInBoundedCycles(t *testing.T) {
	t.Parallel()
	e := newBoardEnv(t)
	e.fill(5000)
	st := e.cycle(t)
	if st.ReadyAt != nil || e.count(t, "1") != 1000 || e.yt.Seen("/api/issues ") != 10 {
		t.Fatalf("one cycle: ready %v, %d issues, %d requests", st.ReadyAt, e.count(t, "1"), e.yt.Seen("/api/issues "))
	}
	if !st.Due(e.now, time.Minute) {
		t.Fatal("a reading under way waits for the next poll")
	}
	e.restart(e.board.Source.(*youtrack.Client)) // the panel restarts in the middle: the reading goes on
	for range 6 {
		st = e.cycle(t)
	}
	if st.ReadyAt == nil || st.Truncated || e.count(t, "1") != 5000 || e.count(t, "resolved = 1") != 500 {
		t.Fatalf("after 7 cycles: %+v, %d issues", st, e.count(t, "1"))
	}
	// From then on a cycle without changes is one small request and changes nothing.
	before, version := e.yt.Seen("/api/issues "), st.Version
	st = e.cycle(t)
	if n := e.yt.Seen("/api/issues ") - before; n > 2 || st.Version != version || !st.SyncedAt.Equal(e.now) {
		t.Fatalf("an idle cycle: %d requests, version %d → %d, synced %v", n, version, st.Version, st.SyncedAt)
	}
	// A change shows after the next cycle.
	e.yt.Do(func(s *youtracktest.Server) {
		i := s.Issues["SHOP-7"]
		i.State, i.Summary, i.Updated = "In Progress", "Issue 7\nchanged", e.now.UnixMilli()
	})
	if st = e.cycle(t); st.Version == version || e.count(t, "issue_id = 'SHOP-7' AND state = 'In Progress' AND summary = 'Issue 7 changed'") != 1 {
		t.Fatalf("the change is not in the copy: %+v", st)
	}
}

func TestBoardForgetsDeletedAndMovedIssues(t *testing.T) {
	t.Parallel()
	e := newBoardEnv(t)
	e.fill(30)
	e.cycle(t)
	e.yt.Do(func(s *youtracktest.Server) {
		delete(s.Issues, "SHOP-3")
		s.Issues["SHOP-4"].Hidden = true
	})
	if e.cycle(t); e.count(t, "1") != 30 {
		t.Fatal("an ordinary cycle cannot know")
	}
	e.now = e.now.Add(domain.BoardReconcileEvery)
	st := e.cycle(t)
	if e.count(t, "1") != 28 || e.count(t, "issue_id IN ('SHOP-3', 'SHOP-4')") != 0 {
		t.Fatalf("%d issues left", e.count(t, "1"))
	}
	if !st.ReconciledAt.Equal(e.now) {
		t.Fatalf("reconciled %v", st.ReconciledAt)
	}
}

// More issues than the copy may keep: it settles on the newest ones and the comparison ends.
func TestBoardOfAHugeProjectSettles(t *testing.T) {
	t.Parallel()
	e := newBoardEnv(t)
	e.board.MaxIssues, e.board.PageSize, e.board.MaxPages = 60, 10, 2
	e.fill(75)
	var st domain.BoardSync
	for range 4 {
		st = e.cycle(t)
	}
	if !st.Truncated || st.ReadyAt == nil || st.ReconciledAt == nil || e.count(t, "1") != 60 || e.count(t, "number <= 15") != 0 {
		t.Fatalf("%+v, %d issues", st, e.count(t, "1"))
	}
	e.yt.Do(func(s *youtracktest.Server) { delete(s.Issues, "SHOP-50") })
	e.now = e.now.Add(domain.BoardReconcileEvery)
	if st = e.cycle(t); !st.ReconciledAt.Equal(e.now) || e.count(t, "issue_id = 'SHOP-50'") != 0 {
		t.Fatalf("a deleted issue stays: %+v", st)
	}
}

// An issue deleted while the first reading is under way moves another one out of the pages that are left to read.
func TestBoardFindsTheIssueThatSlippedBetweenPages(t *testing.T) {
	t.Parallel()
	e := newBoardEnv(t)
	e.board.PageSize, e.board.MaxPages = 10, 2
	e.fill(35)
	e.cycle(t)
	e.yt.Do(func(s *youtracktest.Server) { delete(s.Issues, "SHOP-30") })
	if e.cycle(t); e.count(t, "1") != 34 || e.count(t, "issue_id = 'SHOP-30'") != 0 {
		t.Fatalf("%d issues", e.count(t, "1"))
	}
}

func TestBoardSaysWhatIsWrong(t *testing.T) {
	t.Parallel()
	e := newBoardEnv(t)
	e.fill(3)
	e.cycle(t)
	set := func(prefix string, status int) {
		e.yt.Do(func(s *youtracktest.Server) {
			s.Status = map[string]int{}
			if status != 0 {
				s.Status[prefix] = status
			}
		})
	}
	later := func() { e.now = e.now.Add(time.Hour) }
	for _, c := range []struct {
		status int
		want   domain.BoardProblem
	}{{http.StatusUnauthorized, domain.ProblemUnauthorized}, {http.StatusForbidden, domain.ProblemUnauthorized}, {http.StatusBadGateway, domain.ProblemUnreachable}} {
		later()
		set("/api/issues", c.status)
		if st := e.cycle(t); st.Problem != c.want || st.SyncedAt == nil || e.count(t, "1") != 3 {
			t.Errorf("HTTP %d: problem %q, %d issues kept", c.status, st.Problem, e.count(t, "1"))
		}
	}
	later()
	set("/api/issues", http.StatusTooManyRequests)
	e.yt.Do(func(s *youtracktest.Server) { s.Retry = 1800 })
	st := e.cycle(t)
	if st.Problem != domain.ProblemRateLimited || st.RetryAt.Before(e.now.Add(30*time.Minute)) {
		t.Fatalf("rate limit: %q until %v (now %v)", st.Problem, st.RetryAt, e.now)
	}
	set("", 0)
	before := e.yt.Seen("GET")
	if e.cycle(t); e.yt.Seen("GET") != before {
		t.Fatal("YouTrack asked for a pause and was asked again")
	}
	later()
	if st = e.cycle(t); st.Problem != "" || st.Failures != 0 || st.RetryAt != nil {
		t.Fatalf("after the pause: %+v", st)
	}
	later()
	e.yt.Do(func(s *youtracktest.Server) { s.Project = "RENAMED" }) // a search for the old name is HTTP 400
	if st = e.cycle(t); st.Problem != domain.ProblemProjectMissing {
		t.Fatalf("a project that is gone: %q", st.Problem)
	}
}

func TestBoardCopyGoesWithWhatItCameFrom(t *testing.T) {
	t.Parallel()
	for name, leave := range map[string]func(e *boardEnv) error{
		"unlinked": func(e *boardEnv) error {
			_, err := e.svc.BindYouTrackProject(t.Context(), owner, "p1", "", "")
			return err
		},
		"another project": func(e *boardEnv) error {
			_, err := e.svc.BindYouTrackProject(t.Context(), owner, "p1", "OPS", "")
			return err
		},
		"another token": func(e *boardEnv) error {
			_, err := e.svc.ConfigureYouTrack(t.Context(), owner, e.yt.URL, "perm:another.token")
			return err
		},
		"disconnected": func(e *boardEnv) error { return e.svc.DisconnectYouTrack(t.Context(), owner) },
		"built-in board": func(e *boardEnv) error {
			e.local["p1"] = true
			return e.board.SyncOnce(t.Context())
		},
		"project deleted": func(e *boardEnv) error {
			_, err := e.db.ExecContext(t.Context(), "DELETE FROM projects WHERE id = 'p1'")
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newBoardEnv(t)
			e.fill(5)
			e.cycle(t)
			if e.count(t, "1") != 5 {
				t.Fatal("no copy")
			}
			if err := leave(e); err != nil {
				t.Fatal(err)
			}
			if n := e.count(t, "1"); n != 0 {
				t.Fatalf("%d issues are left", n)
			}
		})
	}
}

// What was read with the old token is not stored once the token changed, however late the answer comes.
func TestBoardDropsAnAnswerThatArrivesAfterTheTokenChanged(t *testing.T) {
	t.Parallel()
	e := newBoardEnv(t)
	e.fill(5)
	src := e.board.Source
	e.board.Source = lateSource{BoardIssueSource: src, before: func() {
		if _, err := e.svc.ConfigureYouTrack(t.Context(), owner, e.yt.URL, "perm:another.token"); err != nil {
			t.Error(err)
		}
	}}
	if err := e.board.SyncOnce(t.Context()); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, "1"); n != 0 {
		t.Fatalf("%d issues of the old token are stored", n)
	}
}

type lateSource struct {
	app.BoardIssueSource
	before func()
}

func (s lateSource) BoardIssues(ctx context.Context, baseURL string, token domain.Secret, q app.BoardQuery) ([]domain.BoardIssue, error) {
	page, err := s.BoardIssueSource.BoardIssues(ctx, baseURL, token, q)
	s.before()
	return page, err
}

func TestBoardCopyHoldsNoDescriptionsAndStartsClosed(t *testing.T) {
	t.Parallel()
	e := newBoardEnv(t)
	e.yt.Add(youtracktest.Issue{ID: "SHOP-1", Summary: "Title", Description: "marker-description", Updated: e.now.UnixMilli(),
		Comments: []youtracktest.Comment{{Text: "marker-comment"}}})
	e.cycle(t)
	rows, err := e.db.QueryContext(t.Context(), "SELECT quote(summary) || quote(tags) || quote(state) || quote(assignee_name) FROM youtrack_issues")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil || strings.Contains(s, "marker") {
			t.Fatalf("%s %v", s, err)
		}
	}
	if rows.Err() != nil {
		t.Fatal(rows.Err())
	}
	// A link made without saying who may look is the Owner's alone; keeping the link keeps the choice.
	for _, c := range []struct {
		project, name, access string
		want                  domain.BoardAccess
	}{{"p2", "OPS", "", domain.BoardForOwner}, {"p2", "OPS", "members", domain.BoardForMembers}, {"p2", "OPS", "", domain.BoardForMembers},
		{"p2", "NEW", "", domain.BoardForOwner}} {
		pi, err := e.svc.BindYouTrackProject(t.Context(), owner, c.project, c.name, c.access)
		if err != nil || pi.BoardAccess != c.want {
			t.Errorf("%+v: %q %v", c, pi.BoardAccess, err)
		}
	}
	if _, err := e.svc.BindYouTrackProject(t.Context(), owner, "p2", "NEW", "everybody"); err == nil {
		t.Error("an unknown audience is accepted")
	}
}

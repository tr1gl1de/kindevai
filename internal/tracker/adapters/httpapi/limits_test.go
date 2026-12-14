package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

// KIN-253 (security review): a member cannot fill the disk or the planner's memory through one card: its comments and
// links are limited, and every write of a user counts against one rate limit.
func TestCommentsAndLinksOfACardAreLimited(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, title := range []string{"A", "B", "C"} {
		e.create("alice", "p1", CreateIssueRequest{Title: title})
	}
	if _, err := e.db.ExecContext(t.Context(), `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x + 1 FROM n WHERE x < ?)
		INSERT INTO tracker_comments(id, issue_id, author_kind, author_id, body, created_at)
		SELECT 'c' || x, (SELECT id FROM tracker_issues WHERE project_id = 'p1' AND number = 1), 'user', 'u2', 'text', '2026-12-01T00:00:00Z' FROM n`,
		domain.MaxCommentsPerIssue-1); err != nil {
		t.Fatal(err)
	}
	comment := CommentRequest{Body: "one more"}
	e.ok(e.do("alice", "POST", "/api/issues/DEMO-1/comments", comment), http.StatusCreated, nil)
	if w := e.do("alice", "POST", "/api/issues/DEMO-1/comments", comment); w.Code != http.StatusUnprocessableEntity ||
		errCode(t, w) != "body:too_many_comments" {
		t.Errorf("comment over the limit = %d %s", w.Code, w.Body)
	}

	if _, err := e.db.ExecContext(t.Context(), `WITH RECURSIVE n(x) AS (SELECT 100 UNION ALL SELECT x + 1 FROM n WHERE x < 100 + ?)
		INSERT INTO tracker_issues(id, project_id, number, column_id, rank, title, created_at, updated_at)
		SELECT 'other' || x, 'p1', x, (SELECT column_id FROM tracker_issues WHERE project_id = 'p1' AND number = 1), 'i' || x || 'i', 'T',
			'2026-12-01T00:00:00Z', '2026-12-01T00:00:00Z' FROM n`, domain.MaxLinksPerIssue); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.ExecContext(t.Context(), `INSERT INTO tracker_links(from_issue, to_issue, kind, created_at)
		SELECT id, (SELECT id FROM tracker_issues WHERE project_id = 'p1' AND number = 1), 'blocks', created_at
		FROM tracker_issues WHERE id LIKE 'other%' ORDER BY number LIMIT ?`, domain.MaxLinksPerIssue-1); err != nil {
		t.Fatal(err)
	}
	e.ok(e.do("alice", "POST", "/api/issues/DEMO-1/links", AddLinkRequest{Kind: "relates", IssueKey: "DEMO-2"}), http.StatusNoContent, nil)
	for _, from := range []string{"DEMO-1", "DEMO-3"} { // from either end
		other := map[string]string{"DEMO-1": "DEMO-3", "DEMO-3": "DEMO-1"}[from]
		if w := e.do("alice", "POST", "/api/issues/"+from+"/links", AddLinkRequest{Kind: "relates", IssueKey: other}); w.Code !=
			http.StatusUnprocessableEntity || errCode(t, w) != "issueKey:too_many_links" {
			t.Errorf("link over the limit from %s = %d %s", from, w.Code, w.Body)
		}
	}
}

func TestWritesAreRateLimitedPerUser(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.create("alice", "p1", CreateIssueRequest{Title: "A"})
	mux := http.NewServeMux()
	(&Handler{Service: e.svc, WriteLimiter: ratelimit.New(ratelimit.Config{Burst: 3, Every: time.Hour, MaxKeys: 10}, time.Now)}).Register(mux)
	codes := func(user, method, path string, body any) []int {
		var out []int
		for range 4 {
			out = append(out, e.doOn(mux, user, method, path, body).Code)
		}
		return out
	}
	if got := codes("alice", "POST", "/api/issues/DEMO-1/comments", CommentRequest{Body: "x"}); fmt.Sprint(got) != "[201 201 201 429]" {
		t.Errorf("comments = %v", got)
	}
	// the same budget for every write; reading is free; another user has their own
	for _, w := range [][2]string{{"PATCH", "/api/issues/DEMO-1"}, {"POST", "/api/issues/DEMO-1/move"}, {"POST", "/api/issues/DEMO-1/links"},
		{"DELETE", "/api/issues/DEMO-1/links"}, {"POST", "/api/projects/p1/labels"}, {"POST", "/api/projects/p1/issues"},
		{"POST", "/api/issues/DEMO-1/attachments"}} {
		if c := e.doOn(mux, "alice", w[0], w[1], map[string]any{}).Code; c != http.StatusTooManyRequests {
			t.Errorf("%s %s = %d, want 429", w[0], w[1], c)
		}
	}
	if c := e.doOn(mux, "alice", "GET", "/api/issues/DEMO-1", nil).Code; c != http.StatusOK {
		t.Errorf("read = %d", c)
	}
	if c := e.doOn(mux, "owner", "POST", "/api/issues/DEMO-1/comments", CommentRequest{Body: "x"}).Code; c != http.StatusCreated {
		t.Errorf("another user = %d", c)
	}
}

// Taking away what blocks a card opens the way for the agent, so it is in the audit log like the Owner's override
// (§12-5), under the card's key as the board writes it whatever the URL's case.
func TestRemovingABlockingLinkIsAudited(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.create("alice", "p1", CreateIssueRequest{Title: "A"})
	e.create("alice", "p1", CreateIssueRequest{Title: "B"})
	audited := func() string {
		t.Helper()
		var s string
		if err := e.db.QueryRowContext(t.Context(), `SELECT coalesce(group_concat(actor_label || ' ' || subject || ' ' || details, ';'), '')
			FROM audit_events WHERE kind = ?`, app.KindBlockerRemoved).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, l := range []AddLinkRequest{{Kind: "relates", IssueKey: "DEMO-2"}, {Kind: "blocks", IssueKey: "DEMO-2"}} {
		e.ok(e.do("alice", "POST", "/api/issues/demo-1/links", l), http.StatusNoContent, nil)
	}
	e.ok(e.do("alice", "DELETE", "/api/issues/demo-1/links", AddLinkRequest{Kind: "relates", IssueKey: "DEMO-2"}), http.StatusNoContent, nil)
	if s := audited(); s != "" {
		t.Errorf("a relation is no blocker: %s", s)
	}
	e.ok(e.do("alice", "DELETE", "/api/issues/demo-1/links", AddLinkRequest{Kind: "blocks", IssueKey: "DEMO-2"}), http.StatusNoContent, nil)
	if s := audited(); !strings.HasPrefix(s, "alice issue:DEMO-2 ") || !strings.Contains(s, `"blockedBy":"DEMO-1"`) {
		t.Errorf("audit = %q", s)
	}
}

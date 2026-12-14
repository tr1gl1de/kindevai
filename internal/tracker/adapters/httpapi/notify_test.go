package httpapi

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/tracker/app"
	"github.com/tr1gl1de/kindevai/internal/tracker/domain"
)

type recordedBlocks struct{ got []app.CardBlocked }

func (r *recordedBlocks) CardBlocked(_ context.Context, e app.CardBlocked) error {
	r.got = append(r.got, e)
	return nil
}

// take returns the events recorded since the last call.
func (r *recordedBlocks) take() []app.CardBlocked {
	out := r.got
	r.got = nil
	return out
}

// KIN-249 AC: only a new blocker is announced (a link to an open card, a move into a blocked column), to the people
// it concerns; other moves, links and edits are silent.
func TestNewBlockersAreAnnounced(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rec := &recordedBlocks{}
	e.svc.Notifier = rec
	col := func(c domain.Category) string { return e.column("p1", c) }
	create := func(title, assignee, column string) IssueView {
		return e.create("owner", "p1", CreateIssueRequest{Title: title, Assignee: assignee, ColumnID: column})
	}
	move := func(v IssueView, column string) {
		var cur IssueView
		e.ok(e.do("owner", "GET", "/api/issues/"+v.Key, nil), http.StatusOK, &cur)
		e.ok(e.do("owner", "POST", "/api/issues/"+v.Key+"/move",
			map[string]any{"columnId": column, "version": cur.Version}), http.StatusOK, nil)
	}
	link := func(from IssueView, kind string, to IssueView) {
		if w := e.do("owner", "POST", "/api/issues/"+from.Key+"/links",
			map[string]any{"kind": kind, "issueKey": to.Key}); w.Code >= 300 {
			t.Fatalf("link: %d %s", w.Code, w.Body)
		}
	}
	mine := create("Refunds", "user:"+people["alice"].id, "")
	open := create("Ledger", "", "")
	agents := create("Export", "agent", "")
	done := create("Schema", "", "")
	move(done, col(domain.CategoryDone))
	for _, c := range []domain.Category{domain.CategoryInProgress, domain.CategoryReview, domain.CategoryTodo} {
		move(mine, col(c))
	}
	link(mine, "relates", open)
	link(mine, "blocked_by", done)
	link(open, "blocked_by", agents) // only the agent must act, nobody is assigned
	if got := rec.take(); len(got) != 0 {
		t.Fatalf("announced without a new blocker for a person: %+v", got)
	}

	link(mine, "blocked_by", open)
	link(open, "blocks", create("Invoices", "", ""))
	got := rec.take()
	if len(got) != 2 {
		t.Fatalf("announced = %+v", got)
	}
	if b := got[0]; b.CardKey != mine.Key || b.BlockedBy != open.Key || b.CardID != mine.ID || b.BlockedByID != open.ID ||
		b.Actor != people["owner"].id || !reflect.DeepEqual(b.People, []string{people["alice"].id}) ||
		!strings.HasPrefix(b.ID, "dependency/"+mine.ID+"/"+open.ID+"/") {
		t.Fatalf("dependency = %+v", b)
	}
	if b := got[1]; b.BlockedBy != open.Key || len(b.People) != 0 {
		t.Fatalf("dependency nobody is assigned to = %+v", b)
	}

	move(mine, col(domain.CategoryBlocked)) // the open dependency already explains it
	if got := rec.take(); len(got) != 0 {
		t.Fatalf("announced twice: %+v", got)
	}
	free := create("Deploy", "user:"+people["alice"].id, "")
	move(free, col(domain.CategoryBlocked))
	move(free, col(domain.CategoryBlocked)) // inside the column: not a new blocker
	create("Waits from the start", "", col(domain.CategoryBlocked))
	got = rec.take()
	if len(got) != 2 || got[0].CardKey != free.Key || got[0].BlockedBy != "" ||
		!reflect.DeepEqual(got[0].People, []string{people["alice"].id}) ||
		!reflect.DeepEqual(got[1].People, []string{people["owner"].id}) {
		t.Fatalf("manual = %+v", got)
	}

	still := func(card, by string) bool {
		ok, err := e.svc.StillBlocked(t.Context(), card, by)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !still(mine.ID, open.ID) || !still(free.ID, "") || still("nope", "") || still(mine.ID, done.ID) {
		t.Fatal("StillBlocked does not match the board")
	}
	move(free, col(domain.CategoryTodo))
	move(open, col(domain.CategoryDone))
	if still(mine.ID, open.ID) || still(free.ID, "") {
		t.Fatal("a lifted blocker still holds")
	}
}

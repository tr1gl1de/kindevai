package app_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack"
	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/youtrack/youtracktest"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

type moveEnv struct {
	*viewEnv
	moves *app.IssueMoves
	sync  *app.IssueSync
	end   *failingEnd
}

// failingEnd is a store that cannot keep the end of a move while fail is set.
type failingEnd struct {
	app.MoveStore
	fail error
}

func (f *failingEnd) EndMove(ctx context.Context, projectID, issueID, key string, i *domain.BoardIssue, refused, detail string) error {
	if f.fail != nil {
		return f.fail
	}
	return f.MoveStore.EndMove(ctx, projectID, issueID, key, i, refused, detail)
}

func (viewers) CanEditIssues(context.Context, string, string) (bool, error) { return true, nil }

func newMoveEnv(t *testing.T) *moveEnv {
	t.Helper()
	e := &moveEnv{viewEnv: newViewEnv(t)}
	client := e.board.Source.(*youtrack.Client)
	e.end = &failingEnd{MoveStore: e.repo}
	e.sync = &app.IssueSync{Connection: e.svc, Client: client, Outbox: e.out, Store: e.repo, Tx: e.svc.Tx, Now: e.svc.Now}
	e.moves = &app.IssueMoves{Boards: e.boards, Store: e.end, Movers: viewers{}, Writer: e.sync, Source: client}
	e.sync.Moves = e.moves
	e.fill(1)
	e.cycle(t)
	return e
}

func (e *moveEnv) move(t *testing.T, state string) messaging.Delivery {
	t.Helper()
	if err := e.moves.Move(t.Context(), bob, "p1", "SHOP-1", state); err != nil {
		t.Fatal(err)
	}
	m := e.out.take(app.TopicYouTrackWrite)
	if len(m) != 1 {
		t.Fatalf("%d messages", len(m))
	}
	return messaging.Delivery{Topic: m[0].Topic, Key: m[0].Key, Payload: m[0].Payload, Attempt: 1}
}

func (e *moveEnv) card(t *testing.T) app.BoardCard {
	t.Helper()
	v, _, err := e.boards.Board(t.Context(), bob, "p1", app.BoardFilter{})
	if err != nil || len(v.Issues) != 1 {
		t.Fatalf("%+v %v", v.Issues, err)
	}
	return v.Issues[0]
}

func (e *moveEnv) expect(t *testing.T, state, inYouTrack string, waits bool) {
	t.Helper()
	c := e.card(t)
	if got := e.yt.Issue("SHOP-1").State; c.State != state || got != inYouTrack || waits != (c.Move != nil && c.Move.Refused == "") {
		t.Fatalf("the card is in %q (%+v), YouTrack has %q; want %q, %q, waiting %v", c.State, c.Move, got, state, inYouTrack, waits)
	}
}

func TestSupersededMoveDoesNotWaitForEver(t *testing.T) {
	t.Parallel()
	e := newMoveEnv(t)
	d := e.move(t, "Done")
	if err := e.repo.SetStateMap(t.Context(), "p1", domain.StateMap{"RUNNING": "In Progress"}, e.now); err != nil {
		t.Fatal(err)
	}
	if err := e.sync.State(t.Context(), "w1", "t1", "p1", "SHOP-1", "RUNNING"); err != nil { // the agent's task goes on meanwhile
		t.Fatal(err)
	}
	if err := e.sync.HandleWrite(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	e.expect(t, "Open", "Open", false)
}

func TestMoveIsSentOnceWhenItsEndCannotBeStored(t *testing.T) {
	t.Parallel()
	e := newMoveEnv(t)
	d := e.move(t, "In Progress")
	e.end.fail = errors.New("disk full")
	if err := e.sync.HandleWrite(t.Context(), d); err == nil {
		t.Fatal("the delivery must be tried again")
	}
	e.yt.Do(func(s *youtracktest.Server) { s.Issues["SHOP-1"].State = "Done" }) // somebody went on in YouTrack
	e.end.fail = nil
	d.Attempt = 2
	if err := e.sync.HandleWrite(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	if n := e.yt.Seen("POST /api/issues/SHOP-1"); n != 1 {
		t.Fatalf("the state was sent %d times", n)
	}
	e.expect(t, "Done", "Done", false)
}

func TestDeadMoveComesBackWithoutAskingYouTrack(t *testing.T) {
	t.Parallel()
	e := newMoveEnv(t)
	d := e.move(t, "Done")
	e.expect(t, "Done", "Open", true)
	before := e.yt.Seen("")
	if err := e.sync.HandleDead(t.Context(), d, nil); err != nil {
		t.Fatal(err)
	}
	if e.yt.Seen("") != before {
		t.Fatal("YouTrack was asked inside the outbox's transaction")
	}
	e.expect(t, "Open", "Open", false)
	if m := e.card(t).Move; m == nil || m.Refused != app.DeadCode {
		t.Fatalf("%+v", m)
	}
}

func TestRefusalStaysWhenTheIssueIsElsewhereNow(t *testing.T) {
	t.Parallel()
	e := newMoveEnv(t)
	d := e.move(t, "Done")
	e.yt.Do(func(s *youtracktest.Server) {
		s.Issues["SHOP-1"].State = "In Progress" // changed in YouTrack before the move arrived
		s.Status["POST /api/issues/SHOP-1"] = http.StatusForbidden
	})
	if err := e.sync.HandleWrite(t.Context(), d); !messaging.IsPermanent(err) {
		t.Fatalf("%v", err)
	}
	e.expect(t, "In Progress", "In Progress", false)
	if m := e.card(t).Move; m == nil || m.Refused != "unauthorized" {
		t.Fatalf("the reason is lost: %+v", m)
	}
	if err := e.sync.HandleDead(t.Context(), d, nil); err != nil { // as the outbox does after a permanent failure
		t.Fatal(err)
	}
	if m := e.card(t).Move; m == nil || m.Refused != "unauthorized" {
		t.Fatalf("the reason is overwritten: %+v", m)
	}
}

// KIN-641: the note of a refused move can be closed, and is over after a day anyway.
func TestRefusalNoteIsDismissedOrExpires(t *testing.T) {
	t.Parallel()
	refused := func(t *testing.T) *moveEnv {
		t.Helper()
		e := newMoveEnv(t)
		e.yt.Do(func(s *youtracktest.Server) {
			s.Refuse = func(*youtracktest.Issue, string) string { return "Set the Fix version first" }
		})
		if err := e.sync.HandleWrite(t.Context(), e.move(t, "Done")); !messaging.IsPermanent(err) {
			t.Fatalf("%v", err)
		}
		if m := e.card(t).Move; m == nil || m.Detail != "Set the Fix version first" {
			t.Fatalf("%+v", m)
		}
		return e
	}
	version := func(t *testing.T, e *moveEnv) string {
		t.Helper()
		v, err := e.boards.Version(t.Context(), bob, "p1")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	t.Run("dismissed", func(t *testing.T) {
		t.Parallel()
		e := refused(t)
		before := version(t, e)
		if err := e.moves.Dismiss(t.Context(), bob, "p1", "SHOP-1"); err != nil {
			t.Fatal(err)
		}
		if m := e.card(t).Move; m != nil || version(t, e) == before {
			t.Fatalf("%+v", m)
		}
	})
	t.Run("a move on its way stays", func(t *testing.T) {
		t.Parallel()
		e := newMoveEnv(t)
		e.move(t, "Done")
		if err := e.moves.Dismiss(t.Context(), bob, "p1", "SHOP-1"); err != nil {
			t.Fatal(err)
		}
		if m := e.card(t).Move; m == nil {
			t.Fatal("the move is gone")
		}
	})
	t.Run("a day old", func(t *testing.T) {
		t.Parallel()
		e := refused(t)
		e.now = e.now.Add(domain.RefusalShownFor - time.Second)
		before := version(t, e)
		if e.card(t).Move == nil {
			t.Fatal("gone too early")
		}
		e.now = e.now.Add(time.Second)
		if m := e.card(t).Move; m != nil || version(t, e) == before {
			t.Fatalf("%+v", m)
		}
	})
}

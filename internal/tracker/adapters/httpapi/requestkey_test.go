package httpapi

import (
	"net/http"
	"testing"
	"time"

	workflow "github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// KIN-397 AC (a card from the board): a retry of "Add card" whose answer was lost gets the card the first try created;
// the key is the person's and counts for 24 hours; without a key every try creates.
func TestCreateCardWithTheSameRequestKeyGivesTheSameCard(t *testing.T) {
	t.Parallel()
	e := newAttachEnv(t, workflow.DefaultAttachmentLimits())
	req := CreateIssueRequest{Title: "Login", RequestKey: "0b6c7d1e-2f3a-4b5c-8d9e-0a1b2c3d4e5f"}
	first := e.create("alice", "p1", req)
	again := e.create("alice", "p1", req)
	if again.ID != first.ID || again.Key != first.Key {
		t.Fatalf("a retry made a second card: %s, %s", first.Key, again.Key)
	}
	if other := e.create("admin", "p1", req); other.ID == first.ID {
		t.Fatal("another person's key took the card")
	}
	e.later(24*time.Hour + time.Second)
	if later := e.create("alice", "p1", req); later.ID == first.ID {
		t.Fatal("a key past its window still stands for the card")
	}
	if a, b := e.create("alice", "p1", CreateIssueRequest{Title: "x"}), e.create("alice", "p1", CreateIssueRequest{Title: "x"}); a.ID == b.ID {
		t.Fatal("cards without a key are one")
	}
	bad := req
	bad.RequestKey = "no"
	var body struct{ Error, Field string }
	e.ok(e.do("alice", "POST", "/api/projects/p1/issues", bad), http.StatusUnprocessableEntity, &body)
	if body.Field != "requestKey" {
		t.Fatalf("malformed key: %+v", body)
	}
}

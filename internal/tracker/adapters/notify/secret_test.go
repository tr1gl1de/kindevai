package notify

import (
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/tracker/app"
)

// KIN-635: a card title shaped like a credential must not make the outbox refuse the notification (and roll back
// the blocker).
func TestCredentialShapedCardTitleIsQueued(t *testing.T) {
	t.Parallel()
	n := Notifier{Outbox: messaging.NewOutbox(dbtest.Open(t), messaging.Config{})}
	if err := n.CardBlocked(t.Context(), app.CardBlocked{ID: "dependency/c4/c9/1", ProjectID: "p1", CardID: "c4",
		CardKey: "PAY-4", Title: "Fix login: password=hunter2 is logged", Actor: "u2"}); err != nil {
		t.Fatal(err)
	}
}

package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/alerts/app"
	"github.com/tr1gl1de/kindevai/internal/alerts/domain"
)

// heldCards answers StillBlocked by "<card>/<blocking card>"; a missing one is gone.
type heldCards map[string]bool

func (h heldCards) StillBlocked(_ context.Context, card, by string) (bool, error) {
	return h[card+"/"+by], nil
}

func cardFixture() fixture {
	f := newFixture()
	f.svc.PublicURL = "https://ai.example.com"
	f.svc.People = fakePeople{owners: []string{"owner"},
		chats: map[string]int64{"owner": 100, "admin": 200, "member": 300, "alien": 400}}
	f.svc.Cards = heldCards{"c4/c9": true, "c4/": true}
	return f
}

func waits(key string, people ...string) app.CardBlocked {
	return app.CardBlocked{Key: key, CardID: "c4", CardKey: "PAY-4", Title: "Refunds", ProjectID: "p1", BlockedBy: "PAY-9",
		BlockedByID: "c9", People: people, Actor: "admin"}
}

// KIN-249 AC: a new blocker is one message to the person it waits for, however often it is delivered, and its
// buttons open the card where to act; who caused it and people without access are not told.
func TestCardBlockerIsOneMessageToWhomItWaitsFor(t *testing.T) {
	t.Parallel()
	f := cardFixture()
	for range 2 {
		if err := f.svc.NotifyCardBlocked(t.Context(), waits("k1", "member", "admin", "alien")); err != nil {
			t.Fatal(err)
		}
	}
	f.flushAfterWindow(t)
	f.flushAfterWindow(t)
	sent := f.out.sent(t)
	if len(sent) != 1 || sent[0].ChatID != 300 {
		t.Fatalf("sent = %+v", sent)
	}
	m := sent[0]
	if m.StartParam != "issue_PAY-9" || m.Button != "Open PAY-9" || m.WebURL != "https://ai.example.com/issues/PAY-9" ||
		!strings.Contains(m.Text, "PAY-4 Refunds") || !strings.Contains(m.Text, "waits for PAY-9") {
		t.Fatalf("message = %+v", m)
	}
}

// A blocked column: the card itself is where to act, in the recipient's language.
func TestCardInABlockedColumnOpensTheCard(t *testing.T) {
	t.Parallel()
	f := cardFixture()
	if _, err := f.svc.SavePreferences(t.Context(), admin, "ru", nil, nil); err != nil {
		t.Fatal(err)
	}
	e := waits("k1", "admin")
	e.BlockedBy, e.BlockedByID, e.Actor = "", "", "member"
	if err := f.svc.NotifyCardBlocked(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	f.flushAfterWindow(t)
	sent := f.out.sent(t)
	if len(sent) != 1 || sent[0].StartParam != "issue_PAY-4" || sent[0].Button != "Открыть PAY-4" ||
		!strings.Contains(sent[0].Text, "заблокирована") {
		t.Fatalf("sent = %+v", sent)
	}
}

// With nobody in particular (or only people who left) the Owners hear about it, unless the Owner did it.
func TestCardBlockerFallsBackToTheOwners(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		people []string
		actor  string
		want   int
	}{
		"nobody":         {nil, "member", 1},
		"left":           {[]string{"alien"}, "member", 1},
		"the owner did":  {nil, "owner", 0},
		"the doer waits": {[]string{"member"}, "member", 0},
	} {
		f := cardFixture()
		e := waits("k1", c.people...)
		e.Actor = c.actor
		if err := f.svc.NotifyCardBlocked(t.Context(), e); err != nil {
			t.Fatal(err)
		}
		f.flushAfterWindow(t)
		sent := f.out.sent(t)
		if len(sent) != c.want || c.want == 1 && sent[0].ChatID != 100 {
			t.Errorf("%s: sent = %+v", name, sent)
		}
	}
}

// Per-user settings apply, and a blocker that is gone within the window is not announced.
func TestCardBlockerHonoursSettingsAndTheCurrentState(t *testing.T) {
	t.Parallel()
	muted := cardFixture()
	if _, err := muted.svc.SavePreferences(t.Context(), admin, "en", nil, &[]string{"p1"}); err != nil {
		t.Fatal(err)
	}
	off := cardFixture()
	if _, err := off.svc.SavePreferences(t.Context(), admin, "en", []domain.NotificationType{domain.NotifyTaskBlocked}, nil); err != nil {
		t.Fatal(err)
	}
	gone := cardFixture()
	gone.svc.Cards = heldCards{}
	for name, f := range map[string]fixture{"muted": muted, "type off": off, "gone": gone} {
		e := waits("k1", "admin")
		e.Actor = "member"
		if err := f.svc.NotifyCardBlocked(t.Context(), e); err != nil {
			t.Fatal(err)
		}
		f.flushAfterWindow(t)
		if sent := f.out.sent(t); len(sent) != 0 {
			t.Errorf("%s: sent = %+v", name, sent)
		}
	}
}

// The keys go into links: anything else is refused.
func TestCardBlockerValidatesKeys(t *testing.T) {
	t.Parallel()
	f := cardFixture()
	for _, mut := range []func(*app.CardBlocked){
		func(e *app.CardBlocked) { e.Key = "" },
		func(e *app.CardBlocked) { e.CardID = "" },
		func(e *app.CardBlocked) { e.CardKey = "PAY-4/../x" },
		func(e *app.CardBlocked) { e.BlockedBy = "pay 9" },
		func(e *app.CardBlocked) { e.BlockedByID = "" },
	} {
		e := waits("k1", "member")
		mut(&e)
		var ve *domain.ValidationError
		if err := f.svc.NotifyCardBlocked(t.Context(), e); !errors.As(err, &ve) {
			t.Errorf("%+v: err = %v", e, err)
		}
	}
}

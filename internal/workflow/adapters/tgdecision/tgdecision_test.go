package tgdecision_test

import (
	"context"
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/decisioncb"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/tgdecision"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

var key = []byte("0123456789abcdef0123456789abcdef")

const decID = "DEC0000000000000000000000A"

type users map[int64]auth.Principal

func (u users) ByTelegramID(_ context.Context, id int64) (auth.Principal, bool, error) {
	p, ok := u[id]
	return p, ok, nil
}

type press struct {
	p        auth.Principal
	decision string
	option   int
	channel  string
	verified map[string]bool
}

type answerer struct {
	presses []press
	err     error
}

func (a *answerer) AnswerDecisionInChat(_ context.Context, p auth.Principal, decisionID string, option int, channel string,
	verify func(string) bool) (domain.Decision, bool, error) {
	a.presses = append(a.presses, press{p: p, decision: decisionID, option: option, channel: channel,
		verified: map[string]bool{"sqlite": verify("sqlite"), "files": verify("files")}})
	return domain.Decision{}, a.err == nil, a.err
}

var owner = auth.Principal{UserID: "owner", Login: "owner", Owner: true}

// AC (KIN-498): a press from a linked account goes to the workflow as that user, through Telegram, with a check that
// accepts only the option the button was signed for and only for the account that pressed it.
func TestAPressAnswersAsTheLinkedUser(t *testing.T) {
	t.Parallel()
	data, err := decisioncb.Sign(key, decID, 1, "files", 501, "owner")
	if err != nil {
		t.Fatal(err)
	}
	a := &answerer{}
	h := tgdecision.Handler{Key: key, Users: users{501: owner, 502: {UserID: "zoe"}}, Workflow: a}
	if err := h.Handle(t.Context(), 501, data); err != nil {
		t.Fatal(err)
	}
	if len(a.presses) != 1 {
		t.Fatalf("presses %+v", a.presses)
	}
	got := a.presses[0]
	if got.p != owner || got.decision != decID || got.option != 1 || got.channel != app.ChannelTelegram ||
		!got.verified["files"] || got.verified["sqlite"] {
		t.Fatalf("press %+v", got)
	}
	// The same button pressed by another linked account (forwarded message) does not verify for them.
	if err := h.Handle(t.Context(), 502, data); err != nil {
		t.Fatal(err)
	}
	if v := a.presses[1].verified; v["files"] || v["sqlite"] {
		t.Fatalf("verified for another account: %+v", a.presses[1])
	}
}

// AC (KIN-498): malformed data, an unlinked account and every refusal of the workflow end the press (no retry);
// only an infrastructure error is retried.
func TestRefusedPressesAreNotRetried(t *testing.T) {
	t.Parallel()
	data, _ := decisioncb.Sign(key, decID, 0, "sqlite", 501, "owner")
	a := &answerer{}
	h := tgdecision.Handler{Key: key, Users: users{501: owner}, Workflow: a}
	for _, d := range []string{"dq:nonsense", "su:x:y"} {
		if err := h.Handle(t.Context(), 501, d); err != nil {
			t.Fatalf("%q: %v", d, err)
		}
	}
	if err := h.Handle(t.Context(), 999, data); err != nil || len(a.presses) != 0 {
		t.Fatalf("unlinked: %v %+v", err, a.presses)
	}
	for _, refusal := range []error{app.ErrChatPressRefused, app.ErrAnswerInApp, domain.ErrNotFound, domain.ErrDecisionClosed,
		domain.ErrDecisionOption, app.ErrNotYourTask, app.ErrForbidden, app.ErrMemberStartsOff} {
		a.err = refusal
		if err := h.Handle(t.Context(), 501, data); err != nil {
			t.Fatalf("%v: %v", refusal, err)
		}
	}
	a.err = errors.New("database is locked")
	if err := h.Handle(t.Context(), 501, data); err == nil {
		t.Fatal("an infrastructure error must be retried")
	}
	// Without a key nothing is answered.
	b := &answerer{}
	if err := (tgdecision.Handler{Users: users{501: owner}, Workflow: b}).Handle(t.Context(), 501, data); err != nil || len(b.presses) != 0 {
		t.Fatalf("no key: %v %+v", err, b.presses)
	}
}

// KIN-498 review: a button is bound to the platform user it was sent to as well: after the Telegram account was
// relinked to another user, its press verifies for no option.
func TestAPressFromARelinkedAccountDoesNotVerify(t *testing.T) {
	t.Parallel()
	data, err := decisioncb.Sign(key, decID, 1, "files", 501, "owner")
	if err != nil {
		t.Fatal(err)
	}
	a := &answerer{}
	h := tgdecision.Handler{Key: key, Users: users{501: {UserID: "zoe", Login: "zoe"}}, Workflow: a}
	if err := h.Handle(t.Context(), 501, data); err != nil {
		t.Fatal(err)
	}
	if len(a.presses) != 1 || a.presses[0].verified["files"] || a.presses[0].verified["sqlite"] {
		t.Fatalf("presses %+v", a.presses)
	}
}

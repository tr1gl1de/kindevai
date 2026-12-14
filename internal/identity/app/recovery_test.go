package app

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// memRecoveries is an in-memory RecoveryRepository.
type memRecoveries struct {
	mu     sync.Mutex
	tokens map[string]domain.RecoveryToken
}

func (m *memRecoveries) Create(_ context.Context, t domain.RecoveryToken) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tokens[t.ID] = t
	return nil
}

func (m *memRecoveries) RevokePending(_ context.Context, userID string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, t := range m.tokens {
		if t.UserID == userID && t.ConsumedAt == nil && t.RevokedAt == nil {
			t.RevokedAt = &now
			m.tokens[id] = t
		}
	}
	return nil
}

func (m *memRecoveries) ByTokenHash(_ context.Context, hash []byte) (domain.RecoveryToken, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.tokens {
		if string(t.TokenHash) == string(hash) {
			return t, nil
		}
	}
	return domain.RecoveryToken{}, domain.ErrNotFound
}

func (m *memRecoveries) Consume(_ context.Context, id string, now time.Time) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.tokens[id]
	if t.ConsumedAt != nil || t.RevokedAt != nil {
		return false, nil
	}
	t.ConsumedAt = &now
	m.tokens[id] = t
	return true, nil
}

func (m *memRecoveries) DeleteBefore(context.Context, time.Time) error { return nil }

// recSessions records the recovery's session changes.
type recSessions struct {
	mu      sync.Mutex
	created []domain.Session
	ended   []string
}

func (s *recSessions) Create(_ context.Context, x domain.Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.created = append(s.created, x)
	return nil
}

func (s *recSessions) DeleteByUser(_ context.Context, userID string, _ []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended = append(s.ended, userID)
	return nil
}

// recTelegram is the Owner's Telegram link as recovery sees it.
type recTelegram struct {
	mu        sync.Mutex
	ids       map[string]domain.TelegramIdentity
	cancelled []string
}

func (f *recTelegram) IdentityByUser(_ context.Context, userID string) (domain.TelegramIdentity, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id, ok := f.ids[userID]
	if !ok {
		return domain.TelegramIdentity{}, domain.ErrNotFound
	}
	return id, nil
}

func (f *recTelegram) DeleteIdentity(_ context.Context, userID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.ids[userID]
	delete(f.ids, userID)
	return ok, nil
}

func (f *recTelegram) CancelOpenLinkRequests(_ context.Context, userID string, _ time.Time) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelled = append(f.cancelled, userID)
	return nil
}

func (f *recTelegram) linked(userID string) bool {
	_, err := f.IdentityByUser(context.Background(), userID)
	return err == nil
}

// recPasskeys holds the Owner's passkeys, e.g. one an attacker registered.
type recPasskeys struct{ n map[string]int }

func (p *recPasskeys) ListByUser(_ context.Context, userID string) ([]PasskeyInfo, error) {
	return make([]PasskeyInfo, p.n[userID]), nil
}

func (p *recPasskeys) DeleteByUser(_ context.Context, userID string) (int, error) {
	n := p.n[userID]
	delete(p.n, userID)
	return n, nil
}

type recStepUp struct {
	mu      sync.Mutex
	revoked []string
}

func (f *recStepUp) RevokeByUser(_ context.Context, userID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked = append(f.revoked, userID)
	return nil
}

// recOutbox notes, for each queued message, whether the Owner still had Telegram linked at that point.
type recOutbox struct {
	tg         *recTelegram
	msgs       []messaging.Message
	linkedThen []bool
}

func (o *recOutbox) Enqueue(_ context.Context, m messaging.Message) error {
	o.msgs = append(o.msgs, m)
	o.linkedThen = append(o.linkedThen, o.tg.linked("u-owner"))
	return nil
}

type recoveryFixture struct {
	svc    *RecoveryService
	tg     *recTelegram
	stepUp *recStepUp
	sess   *recSessions
	outbox *recOutbox
	audit  *memAudit
	keys   *recPasskeys
}

const attackerTelegramID = 66600666

// newRecoveryFixture is an Owner whose account has a Telegram account linked, e.g. by an attacker during a takeover.
func newRecoveryFixture() *recoveryFixture {
	tg := &recTelegram{ids: map[string]domain.TelegramIdentity{"u-owner": {UserID: "u-owner", TelegramID: attackerTelegramID,
		Username: "mallory", LinkedAt: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}}}
	f := &recoveryFixture{tg: tg, stepUp: &recStepUp{}, sess: &recSessions{}, outbox: &recOutbox{tg: tg}, audit: &memAudit{},
		keys: &recPasskeys{n: map[string]int{"u-owner": 1}}}
	f.svc = &RecoveryService{
		Recoveries: &memRecoveries{tokens: map[string]domain.RecoveryToken{}},
		Accounts:   &memAccounts{users: map[string]domain.User{"u-owner": {ID: "u-owner", Login: "owner", Role: domain.RoleOwner}}},
		Sessions:   f.sess, Hasher: hasher{}, Telegram: tg, Passkeys: f.keys, StepUp: f.stepUp, Outbox: f.outbox, Tx: directTx{},
		Audit: f.audit, Rand: rand.Reader, Now: time.Now, NewID: rand.Text,
	}
	return f
}

func (f *recoveryFixture) issue(t *testing.T) string {
	t.Helper()
	tok, _, _, err := f.svc.Issue(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func (f *recoveryFixture) recovered(t *testing.T) map[string]string {
	t.Helper()
	for _, e := range f.audit.entries {
		if e.Kind == KindOwnerRecovered {
			return e.Details
		}
	}
	t.Fatalf("no %s in %v", KindOwnerRecovered, f.audit.kinds())
	return nil
}

// AC (KIN-196): the recovery preview shows the Telegram account linked to the Owner.
func TestRecoveryPreviewShowsLinkedTelegram(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture()
	p, err := f.svc.Preview(t.Context(), f.issue(t))
	if err != nil {
		t.Fatal(err)
	}
	if p.Telegram == nil || p.Telegram.TelegramID != attackerTelegramID || p.Telegram.Username != "mallory" || p.Telegram.LinkedAt.IsZero() {
		t.Fatalf("preview Telegram = %+v", p.Telegram)
	}

	delete(f.tg.ids, "u-owner")
	if p, err = f.svc.Preview(t.Context(), f.issue(t)); err != nil || p.Telegram != nil {
		t.Fatalf("preview without a link = %+v, %v", p.Telegram, err)
	}
}

// AC (KIN-196, regression): recovery removes the Telegram link an attacker may have added, with its open link
// requests, in the recovery transaction; the owner_recovered alert is queued only once the chat is unlinked; every
// session and step-up grant ends; the audit entry says the link was removed.
func TestRecoveryUnlinksTelegramByDefault(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture()
	if _, _, err := f.svc.Complete(t.Context(), f.issue(t), "a brand new owner secret", RecoveryOptions{}, "203.0.113.9"); err != nil {
		t.Fatal(err)
	}
	if f.tg.linked("u-owner") {
		t.Fatal("the Telegram link survived recovery")
	}
	if !slices.Equal(f.tg.cancelled, []string{"u-owner"}) {
		t.Fatalf("open link requests cancelled for %v", f.tg.cancelled)
	}
	if !slices.Equal(f.sess.ended, []string{"u-owner"}) || !slices.Equal(f.stepUp.revoked, []string{"u-owner"}) {
		t.Fatalf("sessions ended %v, step-up revoked %v", f.sess.ended, f.stepUp.revoked)
	}
	if len(f.outbox.msgs) != 1 || f.outbox.msgs[0].Topic != TopicOwnerRecovered || f.outbox.linkedThen[0] {
		t.Fatalf("alert %+v queued while Telegram was linked: %v", f.outbox.msgs, f.outbox.linkedThen)
	}
	d := f.recovered(t)
	if d["telegramUnlinked"] != "true" || d["telegramId"] != "66600666" {
		t.Fatalf("auth.owner_recovered details = %v", d)
	}
	if !slices.Contains(f.audit.kinds(), KindTelegramUnlinked) {
		t.Fatalf("no %s in %v", KindTelegramUnlinked, f.audit.kinds())
	}
}

// AC (KIN-196): passkeys an attacker may have registered are revoked by default too; the Owner may keep them.
func TestRecoveryRevokesPasskeysUnlessKept(t *testing.T) {
	t.Parallel()
	for _, keep := range []bool{false, true} {
		f := newRecoveryFixture()
		if _, _, err := f.svc.Complete(t.Context(), f.issue(t), "a brand new owner secret", RecoveryOptions{KeepPasskeys: keep}, ""); err != nil {
			t.Fatal(err)
		}
		want := map[bool]string{false: "1", true: "0"}[keep]
		if d := f.recovered(t); (f.keys.n["u-owner"] == 1) != keep || d["passkeysRevoked"] != want {
			t.Fatalf("keep=%v: passkeys left %d, audit %v", keep, f.keys.n["u-owner"], d)
		}
	}
}

// The Owner may keep a Telegram account they recognise; the audit entry says it was kept.
func TestRecoveryCanKeepTelegram(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture()
	if _, _, err := f.svc.Complete(t.Context(), f.issue(t), "a brand new owner secret", RecoveryOptions{KeepTelegram: true}, ""); err != nil {
		t.Fatal(err)
	}
	if !f.tg.linked("u-owner") {
		t.Fatal("the kept Telegram link was removed")
	}
	if d := f.recovered(t); d["telegramUnlinked"] != "false" {
		t.Fatalf("auth.owner_recovered details = %v", d)
	}
	if slices.Contains(f.audit.kinds(), KindTelegramUnlinked) {
		t.Fatal("telegram.unlinked recorded for a kept link")
	}
}

// Without a linked Telegram account there is nothing to remove, and the audit entry says so.
func TestRecoveryWithoutTelegram(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture()
	delete(f.tg.ids, "u-owner")
	if _, _, err := f.svc.Complete(t.Context(), f.issue(t), "a brand new owner secret", RecoveryOptions{}, ""); err != nil {
		t.Fatal(err)
	}
	if d := f.recovered(t); d["telegramUnlinked"] != "false" {
		t.Fatalf("auth.owner_recovered details = %v", d)
	}
}

// A failing unlink fails the whole recovery: the link token stays unspent in a real transaction.
func TestRecoveryFailsWhenUnlinkFails(t *testing.T) {
	t.Parallel()
	f := newRecoveryFixture()
	f.svc.Telegram = failingTelegram{f.tg}
	if _, _, err := f.svc.Complete(t.Context(), f.issue(t), "a brand new owner secret", RecoveryOptions{}, ""); err == nil {
		t.Fatal("recovery succeeded although the Telegram link could not be removed")
	}
}

type failingTelegram struct{ *recTelegram }

func (failingTelegram) DeleteIdentity(context.Context, string) (bool, error) {
	return false, errors.New("disk I/O error")
}

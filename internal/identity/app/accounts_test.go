package app

import (
	"context"
	"crypto/rand"
	"errors"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
)

// memAccounts is an in-memory AccountRepository + UserRepository.
type memAccounts struct {
	mu    sync.Mutex
	users map[string]domain.User
	reads int // racingAccounts
}

func (m *memAccounts) ByLogin(_ context.Context, l domain.Login) (domain.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, u := range m.users {
		if u.Login == l {
			return u, nil
		}
	}
	return domain.User{}, domain.ErrNotFound
}

func (m *memAccounts) ByID(_ context.Context, id string) (domain.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return domain.User{}, domain.ErrNotFound
	}
	return u, nil
}

func (m *memAccounts) Create(_ context.Context, u domain.User) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, x := range m.users {
		if x.Login == u.Login {
			return domain.ErrLoginTaken
		}
	}
	m.users[u.ID] = u
	return nil
}

func (m *memAccounts) List(context.Context) ([]domain.User, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []domain.User
	for _, u := range m.users {
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Login < out[j].Login })
	return out, nil
}

func (m *memAccounts) SetDisabled(_ context.Context, id string, disabled bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return domain.ErrNotFound
	}
	u.Disabled = disabled
	m.users[id] = u
	return nil
}

func (m *memAccounts) SetPassword(_ context.Context, id, hash string, mustChange bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	if !ok {
		return domain.ErrNotFound
	}
	u.PasswordHash, u.MustChangePassword = hash, mustChange
	m.users[id] = u
	return nil
}

type revoked struct {
	mu    sync.Mutex
	all   []string
	keeps []string
}

func (r *revoked) DeleteByUser(_ context.Context, userID string, keep []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.all = append(r.all, userID)
	r.keeps = append(r.keeps, string(keep))
	return nil
}

type hasher struct{}

func (hasher) Hash(_ context.Context, pw string) (string, error) { return "h:" + pw, nil }
func (hasher) Verify(_ context.Context, h, pw string) (bool, error) {
	return h == "h:"+pw, nil
}

var (
	ownerP = auth.Principal{UserID: "u-owner", Login: "owner", Owner: true}
	bobP   = auth.Principal{UserID: "u-bob", Login: "bob"}
)

// memAudit records audit entries; err makes Record fail like a broken database.
type memAudit struct {
	mu      sync.Mutex
	entries []auditapp.Entry
	err     error
}

func (m *memAudit) Record(_ context.Context, e auditapp.Entry) error {
	if err := e.Check(); err != nil { // as strict as the real log
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	m.entries = append(m.entries, e)
	return nil
}

func (m *memAudit) kinds() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.entries))
	for _, e := range m.entries {
		out = append(out, e.Kind)
	}
	return out
}

func (m *memAudit) last() auditapp.Entry {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.entries[len(m.entries)-1]
}

// accountsTx gives the account fakes transaction semantics: users, revocations and audit entries are restored
// when fn fails.
type accountsTx struct {
	mu    sync.Mutex
	repo  *memAccounts
	rev   *revoked
	audit *memAudit
}

func (s *accountsTx) InTx(ctx context.Context, fn func(context.Context) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	users, all, keeps, entries := maps.Clone(s.repo.users), slices.Clone(s.rev.all), slices.Clone(s.rev.keeps), slices.Clone(s.audit.entries)
	if err := fn(ctx); err != nil {
		s.repo.users, s.rev.all, s.rev.keeps, s.audit.entries = users, all, keeps, entries
		return err
	}
	return nil
}

func accountsFixture() (*AccountsService, *memAccounts, *revoked) {
	s, repo, rev, _ := accountsFixtureWithAudit()
	return s, repo, rev
}

func accountsFixtureWithAudit() (*AccountsService, *memAccounts, *revoked, *memAudit) {
	repo := &memAccounts{users: map[string]domain.User{
		"u-owner": {ID: "u-owner", Login: "owner", Role: domain.RoleOwner, PasswordHash: "h:owner password 1"},
		"u-bob":   {ID: "u-bob", Login: "bob", Role: domain.RoleUser, PasswordHash: "h:bob password 12"},
	}}
	rev := &revoked{}
	audit := &memAudit{}
	n := 0
	return &AccountsService{
		Accounts: repo, Sessions: rev, Hasher: hasher{}, Rand: rand.Reader,
		Tx: &accountsTx{repo: repo, rev: rev, audit: audit}, Audit: audit,
		Now:   func() time.Time { return time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC) },
		NewID: func() string { n++; return "u-new" + strings.Repeat("x", n) },
	}, repo, rev, audit
}

func TestOwnerCreatesUserWithTemporaryPassword(t *testing.T) {
	t.Parallel()
	s, repo, _ := accountsFixture()
	u, temp, err := s.CreateUser(t.Context(), ownerP, " Carol ")
	if err != nil {
		t.Fatal(err)
	}
	if u.Login != "carol" || u.Role != domain.RoleUser || !u.MustChangePassword || temp == "" {
		t.Fatalf("user = %+v temp=%q", u, temp)
	}
	stored := repo.users[u.ID]
	if stored.PasswordHash != "h:"+temp || strings.Contains(stored.PasswordHash, "carol") {
		t.Fatal("temporary password not stored as a hash")
	}
	if _, _, err := s.CreateUser(t.Context(), ownerP, "carol"); !errors.Is(err, domain.ErrLoginTaken) {
		t.Fatalf("duplicate login = %v", err)
	}
	var ve *domain.ValidationError
	if _, _, err := s.CreateUser(t.Context(), ownerP, "x"); !errors.As(err, &ve) {
		t.Fatalf("bad login = %v", err)
	}
}

func TestOnlyOwnerManagesAccounts(t *testing.T) {
	t.Parallel()
	s, _, _ := accountsFixture()
	if _, _, err := s.CreateUser(t.Context(), bobP, "eve"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("create = %v", err)
	}
	if _, err := s.ListUsers(t.Context(), bobP); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("list = %v", err)
	}
	if err := s.SetDisabled(t.Context(), bobP, "u-owner", true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("disable = %v", err)
	}
	if _, err := s.ResetPassword(t.Context(), bobP, "u-owner"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("reset = %v", err)
	}
}

func TestDisableRevokesSessionsAndOwnerIsProtected(t *testing.T) {
	t.Parallel()
	s, repo, rev := accountsFixture()
	if err := s.SetDisabled(t.Context(), ownerP, "u-bob", true); err != nil {
		t.Fatal(err)
	}
	if !repo.users["u-bob"].Disabled || len(rev.all) != 1 || rev.all[0] != "u-bob" || rev.keeps[0] != "" {
		t.Fatalf("disabled=%v revoked=%v", repo.users["u-bob"].Disabled, rev.all)
	}
	if err := s.SetDisabled(t.Context(), ownerP, "u-bob", false); err != nil || repo.users["u-bob"].Disabled {
		t.Fatalf("enable = %v", err)
	}
	var ve *domain.ValidationError
	if err := s.SetDisabled(t.Context(), ownerP, "u-owner", true); !errors.As(err, &ve) {
		t.Fatalf("disabling the owner = %v", err)
	}
	if err := s.SetDisabled(t.Context(), ownerP, "nope", true); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown user = %v", err)
	}
}

func TestResetPassword(t *testing.T) {
	t.Parallel()
	s, repo, rev := accountsFixture()
	temp, err := s.ResetPassword(t.Context(), ownerP, "u-bob")
	if err != nil || temp == "" {
		t.Fatal(err)
	}
	if u := repo.users["u-bob"]; u.PasswordHash != "h:"+temp || !u.MustChangePassword {
		t.Fatalf("user = %+v", u)
	}
	if len(rev.all) != 1 {
		t.Fatal("sessions not revoked on reset")
	}
}

func TestChangeOwnPassword(t *testing.T) {
	t.Parallel()
	s, repo, rev := accountsFixture()
	repo.users["u-bob"] = func() domain.User { u := repo.users["u-bob"]; u.MustChangePassword = true; return u }()
	if err := s.ChangePassword(t.Context(), bobP, "wrong", "new password 123", []byte("cur")); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("wrong current = %v", err)
	}
	var ve *domain.ValidationError
	if err := s.ChangePassword(t.Context(), bobP, "bob password 12", "short", []byte("cur")); !errors.As(err, &ve) {
		t.Fatalf("weak new = %v", err)
	}
	if err := s.ChangePassword(t.Context(), bobP, "bob password 12", "bob password 12", []byte("cur")); !errors.As(err, &ve) || ve.Code != "password_reused" {
		t.Fatalf("same password = %v", err)
	}
	if err := s.ChangePassword(t.Context(), bobP, "bob password 12", "new password 123", []byte("cur")); err != nil {
		t.Fatal(err)
	}
	if u := repo.users["u-bob"]; u.PasswordHash != "h:new password 123" || u.MustChangePassword {
		t.Fatalf("user = %+v", u)
	}
	if len(rev.all) != 1 || rev.keeps[0] != "cur" {
		t.Fatalf("other sessions not revoked while keeping the current one: %v %v", rev.all, rev.keeps)
	}
}

func TestReenableAlsoClearsStraySessions(t *testing.T) {
	t.Parallel()
	s, _, rev := accountsFixture()
	if err := s.SetDisabled(t.Context(), ownerP, "u-bob", false); err != nil {
		t.Fatal(err)
	}
	if len(rev.all) != 1 || rev.all[0] != "u-bob" {
		t.Fatalf("re-enable must revoke sessions created during a disable race: %v", rev.all)
	}
}

func TestOwnerPasswordIsNotResetThroughAccounts(t *testing.T) {
	t.Parallel()
	s, _, _ := accountsFixture()
	var ve *domain.ValidationError
	if _, err := s.ResetPassword(t.Context(), ownerP, "u-owner"); !errors.As(err, &ve) || ve.Code != "owner_cannot_be_reset" {
		t.Fatalf("err = %v", err)
	}
}

func TestAccountChangesAreAudited(t *testing.T) {
	t.Parallel()
	s, _, _, audit := accountsFixtureWithAudit()
	ctx := t.Context()
	u, temp, err := s.CreateUser(ctx, ownerP, "carol")
	if err != nil {
		t.Fatal(err)
	}
	e := audit.last()
	if e.Kind != KindUserCreated || e.Actor != auditapp.UserActor(ownerP) || e.Subject != "user:"+u.ID || e.Details["login"] != "carol" {
		t.Fatalf("created entry = %+v", e)
	}
	for _, v := range e.Details {
		if v == temp {
			t.Fatal("the temporary password reached the audit log")
		}
	}
	if err := s.SetDisabled(ctx, ownerP, u.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := s.SetDisabled(ctx, ownerP, u.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ResetPassword(ctx, ownerP, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangePassword(ctx, bobP, "bob password 12", "new password 123", nil); err != nil {
		t.Fatal(err)
	}
	want := []string{KindUserCreated, KindUserDisabled, KindUserEnabled, KindUserPasswordReset, KindUserPasswordChanged}
	if got := audit.kinds(); !slices.Equal(got, want) {
		t.Fatalf("kinds = %v, want %v", got, want)
	}
	if e := audit.last(); e.Actor != auditapp.UserActor(bobP) || e.Subject != "user:u-bob" {
		t.Fatalf("password change entry = %+v", e)
	}
	// Refused actions leave no trace.
	_, _, _ = s.CreateUser(ctx, bobP, "eve")
	_ = s.SetDisabled(ctx, ownerP, "u-owner", true)
	if got := audit.kinds(); len(got) != len(want) {
		t.Fatalf("refused actions were audited: %v", got)
	}
}

func TestAuditFailureRollsBackTheAccountChange(t *testing.T) {
	t.Parallel()
	s, repo, rev, audit := accountsFixtureWithAudit()
	audit.err = errors.New("disk full")
	if _, _, err := s.CreateUser(t.Context(), ownerP, "carol"); err == nil {
		t.Fatal("CreateUser succeeded without its audit event")
	}
	if _, err := repo.ByLogin(t.Context(), "carol"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatal("user kept although the audit event failed")
	}
	if err := s.SetDisabled(t.Context(), ownerP, "u-bob", true); err == nil {
		t.Fatal("SetDisabled succeeded without its audit event")
	}
	if repo.users["u-bob"].Disabled || len(rev.all) != 0 {
		t.Fatal("disable kept although the audit event failed")
	}
	if _, err := s.ResetPassword(t.Context(), ownerP, "u-bob"); err == nil || repo.users["u-bob"].MustChangePassword {
		t.Fatalf("reset kept although the audit event failed: %v", err)
	}
}

// memStepUp hands out step-up grants: granted[scope] counts the unused grants of the caller's session.
type memStepUp struct {
	mu      sync.Mutex
	granted map[string]int
	calls   int
}

func (m *memStepUp) Consume(_ context.Context, sessionHash []byte, scope string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	if len(sessionHash) == 0 || m.granted[scope] == 0 {
		return domain.ErrStepUpRequired
	}
	m.granted[scope]--
	return nil
}

// KIN-170: a passwordless account sets its first password without a current one, after a step-up.
func TestPasswordlessAccountSetsFirstPasswordAfterStepUp(t *testing.T) {
	t.Parallel()
	s, repo, rev, audit := accountsFixtureWithAudit()
	repo.users["u-bob"] = func() domain.User { u := repo.users["u-bob"]; u.PasswordHash = ""; return u }()
	su := &memStepUp{granted: map[string]int{}}
	s.StepUp = su

	if err := s.ChangePassword(t.Context(), bobP, "", "new password 123", []byte("cur")); !errors.Is(err, domain.ErrStepUpRequired) {
		t.Fatalf("without a grant = %v, want ErrStepUpRequired", err)
	}
	var ve *domain.ValidationError
	su.granted[ScopeAccountPassword] = 1
	if err := s.ChangePassword(t.Context(), bobP, "", "short", []byte("cur")); !errors.As(err, &ve) {
		t.Fatalf("weak password = %v", err)
	}
	if su.granted[ScopeAccountPassword] != 1 {
		t.Fatal("a refused password used up the step-up grant")
	}
	if err := s.ChangePassword(t.Context(), bobP, "", "new password 123", []byte("cur")); err != nil {
		t.Fatal(err)
	}
	if u := repo.users["u-bob"]; u.PasswordHash != "h:new password 123" {
		t.Fatalf("user = %+v", u)
	}
	if su.granted[ScopeAccountPassword] != 0 {
		t.Fatal("the grant was not consumed")
	}
	if len(rev.all) != 1 || rev.keeps[0] != "cur" {
		t.Fatalf("other sessions not revoked while keeping the current one: %v %v", rev.all, rev.keeps)
	}
	if e := audit.last(); e.Kind != KindUserPasswordChanged || e.Details["method"] != "step_up" || e.Subject != "user:u-bob" {
		t.Fatalf("audit = %+v", e)
	}
}

func TestPasswordlessAccountWithoutStepUpFailsClosed(t *testing.T) {
	t.Parallel()
	s, repo, _ := accountsFixture()
	repo.users["u-bob"] = func() domain.User { u := repo.users["u-bob"]; u.PasswordHash = ""; return u }()
	if err := s.ChangePassword(t.Context(), bobP, "anything", "new password 123", []byte("cur")); !errors.Is(err, domain.ErrStepUpRequired) {
		t.Fatalf("no step-up wired = %v, want ErrStepUpRequired", err)
	}
	if repo.users["u-bob"].HasPassword() {
		t.Fatal("password set without a step-up")
	}
}

// Accounts with a password keep the current-password check and never consume a step-up grant.
func TestPasswordChangeWithPasswordIgnoresStepUp(t *testing.T) {
	t.Parallel()
	s, _, _, audit := accountsFixtureWithAudit()
	su := &memStepUp{granted: map[string]int{ScopeAccountPassword: 1}}
	s.StepUp = su
	if err := s.ChangePassword(t.Context(), bobP, "", "new password 123", []byte("cur")); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("a step-up replaced the current password: %v", err)
	}
	if err := s.ChangePassword(t.Context(), bobP, "bob password 12", "new password 123", []byte("cur")); err != nil {
		t.Fatal(err)
	}
	if su.calls != 0 {
		t.Fatal("step-up consulted for an account with a password")
	}
	if e := audit.last(); e.Details["method"] != "current_password" {
		t.Fatalf("audit = %+v", e)
	}
}

// A password set meanwhile by another session is reported as such, not as a wrong current password.
func TestFirstPasswordRaceReportsAlreadySet(t *testing.T) {
	t.Parallel()
	s, repo, _ := accountsFixture()
	repo.users["u-bob"] = func() domain.User { u := repo.users["u-bob"]; u.PasswordHash = ""; return u }()
	su := &memStepUp{granted: map[string]int{ScopeAccountPassword: 1}}
	s.StepUp = su
	s.Accounts = racingAccounts{repo} // the in-transaction re-read sees a password
	if err := s.ChangePassword(t.Context(), bobP, "", "new password 123", []byte("cur")); !errors.Is(err, domain.ErrPasswordAlreadySet) {
		t.Fatalf("race = %v, want ErrPasswordAlreadySet", err)
	}
	if su.granted[ScopeAccountPassword] != 1 {
		t.Fatal("the grant was used by a refused change")
	}
}

// racingAccounts returns the user passwordless on the first read and with a password on later reads.
type racingAccounts struct{ *memAccounts }

func (r racingAccounts) ByID(ctx context.Context, id string) (domain.User, error) {
	u, err := r.memAccounts.ByID(ctx, id)
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.reads++; r.reads > 1 {
		u.PasswordHash = "h:someone else"
	}
	return u, err
}

// countedPasskeys reports a fixed number of passkeys for every user (the guard's PasskeyCounter).
type countedPasskeys int

func (c countedPasskeys) CountByUser(context.Context, string) (int, error) { return int(c), nil }

// KIN-151: a user removes their password after proving it, only while another sign-in method remains.
func TestRemovePasswordNeedsAnotherSignInMethod(t *testing.T) {
	t.Parallel()
	s, repo, rev, audit := accountsFixtureWithAudit()
	s.Guard = &SignInGuard{Users: repo, Passkeys: countedPasskeys(0)}
	if err := s.RemovePassword(t.Context(), bobP, "bob password 12", []byte("cur")); !errors.Is(err, domain.ErrLastSignInMethod) {
		t.Fatalf("only a password = %v, want ErrLastSignInMethod", err)
	}
	if !repo.users["u-bob"].HasPassword() {
		t.Fatal("the last sign-in method was removed")
	}

	// KIN-443: with one passkey and no Telegram the account would be passkey-only with a single key.
	s.Guard = &SignInGuard{Users: repo, Passkeys: countedPasskeys(1)}
	if err := s.RemovePassword(t.Context(), bobP, "bob password 12", []byte("cur")); !errors.Is(err, domain.ErrPasskeyOnlyNeedsTwo) {
		t.Fatalf("one passkey = %v, want ErrPasskeyOnlyNeedsTwo", err)
	}
	if !repo.users["u-bob"].HasPassword() {
		t.Fatal("the password was removed with a single passkey")
	}

	s.Guard = &SignInGuard{Users: repo, Passkeys: countedPasskeys(2)}
	if err := s.RemovePassword(t.Context(), bobP, "wrong", []byte("cur")); !errors.Is(err, domain.ErrInvalidCredentials) {
		t.Fatalf("wrong current password = %v, want ErrInvalidCredentials", err)
	}
	if err := s.RemovePassword(t.Context(), bobP, "bob password 12", []byte("cur")); err != nil {
		t.Fatal(err)
	}
	if u := repo.users["u-bob"]; u.HasPassword() || u.MustChangePassword {
		t.Fatalf("user = %+v, want passwordless", u)
	}
	if len(rev.all) != 1 || rev.keeps[0] != "cur" {
		t.Fatalf("other sessions not revoked while keeping the current one: %v %v", rev.all, rev.keeps)
	}
	if e := audit.last(); e.Kind != KindPasskeyOnlyEnabled || e.Subject != "user:u-bob" || e.Details["passkeys"] != "2" {
		t.Fatalf("audit = %+v, want %s with the passkey count", e, KindPasskeyOnlyEnabled)
	}
	if kinds := audit.kinds(); !slices.Contains(kinds, KindUserPasswordRemoved) {
		t.Fatalf("audit kinds = %v, want %s too", kinds, KindUserPasswordRemoved)
	}
	if err := s.RemovePassword(t.Context(), bobP, "", []byte("cur")); !errors.Is(err, domain.ErrPasswordNotSet) {
		t.Fatalf("no password = %v, want ErrPasswordNotSet", err)
	}
}

// KIN-443: an account that keeps a Telegram link is not passkey-only, so one passkey is enough and no
// passkey-only event is recorded.
func TestRemovePasswordWithTelegramIsNotPasskeyOnly(t *testing.T) {
	t.Parallel()
	s, repo, _, audit := accountsFixtureWithAudit()
	s.Guard = &SignInGuard{Users: repo, Passkeys: countedPasskeys(1), Telegram: linkedTelegram{}}
	if err := s.RemovePassword(t.Context(), bobP, "bob password 12", []byte("cur")); err != nil {
		t.Fatal(err)
	}
	if kinds := audit.kinds(); slices.Contains(kinds, KindPasskeyOnlyEnabled) || !slices.Contains(kinds, KindUserPasswordRemoved) {
		t.Fatalf("audit kinds = %v", kinds)
	}
}

// linkedTelegram reports a linked Telegram account for every user (the guard's TelegramLinks).
type linkedTelegram struct{}

func (linkedTelegram) IdentityByUser(_ context.Context, userID string) (domain.TelegramIdentity, error) {
	return domain.TelegramIdentity{UserID: userID, TelegramID: 42}, nil
}

// Without a guard wired only the password itself is counted, so removal fails closed.
func TestRemovePasswordWithoutGuardFailsClosed(t *testing.T) {
	t.Parallel()
	s, repo, _ := accountsFixture()
	if err := s.RemovePassword(t.Context(), bobP, "bob password 12", nil); !errors.Is(err, domain.ErrLastSignInMethod) {
		t.Fatalf("no guard = %v, want ErrLastSignInMethod", err)
	}
	if !repo.users["u-bob"].HasPassword() {
		t.Fatal("password removed without a guard")
	}
}

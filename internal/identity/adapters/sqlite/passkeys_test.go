package sqlite

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

func passkeyFixture(t *testing.T) (*PasskeyRepository, *UserRepository) {
	t.Helper()
	d := testDB(t)
	users := NewUserRepository(d)
	for _, id := range []string{"u1", "u2"} {
		if err := users.Create(t.Context(), domain.User{ID: id, Login: domain.Login("user-" + id), PasswordHash: "h",
			Role: domain.RoleUser, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	return NewPasskeyRepository(d), users
}

func TestUserHandleIsCreatedOnceAndUnique(t *testing.T) {
	t.Parallel()
	r, _ := passkeyFixture(t)
	ctx := t.Context()
	if _, err := r.UserHandle(ctx, "u1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("no handle yet = %v", err)
	}
	h1 := bytes.Repeat([]byte{1}, 64)
	got, err := r.EnsureUserHandle(ctx, "u1", h1)
	if err != nil || !bytes.Equal(got, h1) {
		t.Fatalf("EnsureUserHandle = %x, %v", got, err)
	}
	// A second call keeps the first handle: a credential is bound to it.
	got, err = r.EnsureUserHandle(ctx, "u1", bytes.Repeat([]byte{2}, 64))
	if err != nil || !bytes.Equal(got, h1) {
		t.Fatalf("second EnsureUserHandle = %x, %v", got, err)
	}
	if _, err := r.EnsureUserHandle(ctx, "u2", h1); err == nil {
		t.Fatal("two users must not share a handle")
	}
}

func TestPasskeyCRUD(t *testing.T) {
	t.Parallel()
	r, users := passkeyFixture(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	p := domain.Passkey{ID: "pk1", UserID: "u1", CredentialID: []byte("cred-1"), PublicKey: []byte("cose"),
		AttestationType: "none", SignCount: 3, AAGUID: bytes.Repeat([]byte{0xAB}, 16), Transports: []string{"internal", "hybrid"},
		Attachment: "platform", UserVerified: true, BackupEligible: true, BackupState: true, Name: "Mac", CreatedAt: now}
	if err := r.Create(ctx, p); err != nil {
		t.Fatal(err)
	}
	dup := p
	dup.ID, dup.UserID = "pk2", "u2"
	if err := r.Create(ctx, dup); !errors.Is(err, domain.ErrPasskeyExists) {
		t.Fatalf("duplicate credential id = %v, want ErrPasskeyExists", err)
	}
	list, err := r.ListByUser(ctx, "u1")
	if err != nil || len(list) != 1 {
		t.Fatalf("ListByUser = %+v, %v", list, err)
	}
	got := list[0]
	if got.Name != "Mac" || got.SignCount != 3 || !got.BackupState || !got.UserVerified || len(got.Transports) != 2 ||
		!bytes.Equal(got.AAGUID, p.AAGUID) || !got.CreatedAt.Equal(now) || !got.LastUsedAt.IsZero() {
		t.Fatalf("stored passkey = %+v", got)
	}
	if n, err := r.CountByUser(ctx, "u1"); err != nil || n != 1 {
		t.Fatalf("CountByUser = %d, %v", n, err)
	}
	// Another user's id is not found: only own credentials are visible.
	if err := r.Rename(ctx, "u2", "pk1", "x"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("rename foreign = %v", err)
	}
	if _, err := r.ByID(ctx, "u2", "pk1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("ByID foreign = %v", err)
	}
	if err := r.Delete(ctx, "u2", "pk1"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("delete foreign = %v", err)
	}
	if err := r.Rename(ctx, "u1", "pk1", "Work laptop"); err != nil {
		t.Fatal(err)
	}
	if got, _ := r.ByID(ctx, "u1", "pk1"); got.Name != "Work laptop" {
		t.Fatalf("after rename = %q", got.Name)
	}
	// Disabling the account or resetting the password keeps its passkeys.
	if err := users.SetDisabled(ctx, "u1", true); err != nil {
		t.Fatal(err)
	}
	if err := users.SetPassword(ctx, "u1", "h2", true); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.CountByUser(ctx, "u1"); n != 1 {
		t.Fatalf("passkeys after disable/reset = %d, want 1", n)
	}
	if err := r.Delete(ctx, "u1", "pk1"); err != nil {
		t.Fatal(err)
	}
	if n, _ := r.CountByUser(ctx, "u1"); n != 0 {
		t.Fatalf("after delete = %d", n)
	}
	for i, id := range []string{"pa", "pb"} {
		q := p
		q.ID, q.CredentialID = id, []byte{byte(i)}
		if err := r.Create(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := r.DeleteByUser(ctx, "u1"); err != nil || n != 2 {
		t.Fatalf("DeleteByUser = %d, %v", n, err)
	}
}

func TestChallengeIsSingleUseAndBound(t *testing.T) {
	t.Parallel()
	r, _ := passkeyFixture(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	sess := bytes.Repeat([]byte{9}, 32)
	id, c, err := domain.NewChallenge(bytes.NewReader(make([]byte, 64)), domain.PurposeRegister, "u1", sess, "", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.CreateChallenge(ctx, c); err != nil {
		t.Fatal(err)
	}
	h := domain.HashChallengeID(id)
	for name, try := range map[string]func() error{
		"other user": func() error {
			_, err := r.ConsumeChallenge(ctx, h, "u2", sess, domain.PurposeRegister, now)
			return err
		},
		"other session": func() error {
			_, err := r.ConsumeChallenge(ctx, h, "u1", []byte("x"), domain.PurposeRegister, now)
			return err
		},
		"other purpose": func() error { _, err := r.ConsumeChallenge(ctx, h, "u1", sess, domain.PurposeStepUp, now); return err },
		"expired": func() error {
			_, err := r.ConsumeChallenge(ctx, h, "u1", sess, domain.PurposeRegister, now.Add(domain.RegisterChallengeTTL))
			return err
		},
	} {
		if err := try(); !errors.Is(err, domain.ErrChallengeInvalid) {
			t.Fatalf("%s: %v, want ErrChallengeInvalid", name, err)
		}
	}
	got, err := r.ConsumeChallenge(ctx, h, "u1", sess, domain.PurposeRegister, now.Add(time.Minute))
	if err != nil || !bytes.Equal(got.Value, c.Value) {
		t.Fatalf("consume = %+v, %v", got, err)
	}
	if _, err := r.ConsumeChallenge(ctx, h, "u1", sess, domain.PurposeRegister, now.Add(time.Minute)); !errors.Is(err, domain.ErrChallengeInvalid) {
		t.Fatalf("replay = %v, want ErrChallengeInvalid", err)
	}
	// Sweeping removes expired and used rows.
	_, c2, _ := domain.NewChallenge(bytes.NewReader(bytes.Repeat([]byte{5}, 64)), domain.PurposeRegister, "u1", sess, "", now)
	if err := r.CreateChallenge(ctx, c2); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteExpiredChallenges(ctx, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := r.db.QueryRowContext(ctx, "SELECT count(*) FROM webauthn_challenges").Scan(&n); err != nil || n != 0 {
		t.Fatalf("challenges after sweep = %d, %v", n, err)
	}
}

// KIN-150: the counter update is conditional, so a sign-in that lost a race to a newer counter is a clone too; a
// suspected clone never records a sign-in again.
func TestPasskeySignInCounterAndCloneMark(t *testing.T) {
	t.Parallel()
	r, _ := passkeyFixture(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	if err := r.Create(ctx, domain.Passkey{ID: "pk1", UserID: "u1", CredentialID: []byte("cred-1"), PublicKey: []byte("cose"),
		Name: "Mac", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.ByCredentialID(ctx, []byte("nope")); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown credential = %v", err)
	}
	for _, step := range []struct {
		count uint32
		err   error
	}{{0, nil}, {4, nil}, {4, domain.ErrPasskeyCloneSuspected}, {3, domain.ErrPasskeyCloneSuspected}, {0, nil},
		{4, domain.ErrPasskeyCloneSuspected}, {5, nil}} { // a received 0 never lowers the stored counter
		if err := r.RecordSignIn(ctx, "pk1", step.count, now); !errors.Is(err, step.err) {
			t.Fatalf("RecordSignIn(%d) = %v, want %v", step.count, err, step.err)
		}
	}
	p, err := r.ByCredentialID(ctx, []byte("cred-1"))
	if err != nil || p.SignCount != 5 || !p.LastUsedAt.Equal(now) || !p.SuspectedCloneAt.IsZero() {
		t.Fatalf("after sign-ins %+v, %v", p, err)
	}
	if marked, err := r.MarkSuspectedClone(ctx, "pk1", now); !marked || err != nil {
		t.Fatalf("mark = %v, %v", marked, err)
	}
	if marked, err := r.MarkSuspectedClone(ctx, "pk1", now); marked || err != nil {
		t.Fatalf("second mark = %v, %v", marked, err)
	}
	if err := r.RecordSignIn(ctx, "pk1", 9, now); !errors.Is(err, domain.ErrPasskeyCloneSuspected) {
		t.Fatalf("sign-in of a suspected clone = %v", err)
	}
	if p, _ := r.ByCredentialID(ctx, []byte("cred-1")); !p.SuspectedCloneAt.Equal(now) {
		t.Fatalf("suspected clone at = %v", p.SuspectedCloneAt)
	}
}

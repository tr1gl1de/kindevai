package sqlite

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

func TestRecordUseAdvancesCounterOnce(t *testing.T) {
	t.Parallel()
	r, _ := passkeyFixture(t)
	ctx := t.Context()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	for _, p := range []domain.Passkey{
		{ID: "zero", UserID: "u1", CredentialID: []byte{1}, PublicKey: []byte{9}, Name: "z", CreatedAt: now},
		{ID: "counting", UserID: "u1", CredentialID: []byte{2}, PublicKey: []byte{9}, Name: "c", CreatedAt: now},
	} {
		if err := r.Create(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	// An authenticator without a counter reports 0 every time.
	for range 2 {
		if err := r.RecordUse(ctx, "u1", "zero", 0, true, now); err != nil {
			t.Fatalf("zero counter = %v", err)
		}
	}
	if err := r.RecordUse(ctx, "u1", "counting", 5, false, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	for _, c := range []uint32{5, 4, 0} {
		if err := r.RecordUse(ctx, "u1", "counting", c, false, now); !errors.Is(err, domain.ErrPasskeyCloned) {
			t.Fatalf("counter %d after 5 = %v, want ErrPasskeyCloned", c, err)
		}
	}
	p, err := r.ByID(ctx, "u1", "counting")
	if err != nil || p.SignCount != 5 || !p.LastUsedAt.Equal(now.Add(time.Minute)) {
		t.Fatalf("stored = %+v, %v", p, err)
	}
	if z, _ := r.ByID(ctx, "u1", "zero"); !z.BackupState || !z.LastUsedAt.Equal(now) {
		t.Fatalf("zero = %+v", z)
	}
	if err := r.RecordUse(ctx, "u2", "counting", 9, false, now); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("other user's passkey = %v, want ErrNotFound", err)
	}
}

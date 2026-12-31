package sqlite

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/projects/domain"
)

func TestSDKInstallSetting(t *testing.T) {
	t.Parallel()
	d := testDB(t)
	r := New(d)
	if _, err := d.ExecContext(t.Context(), "INSERT INTO projects(id, slug, name, created_at) VALUES ('p1', 'web', 'Web', 'x')"); err != nil {
		t.Fatal(err)
	}
	if m, err := r.SDKInstall(t.Context(), "p1"); err != nil || m.Decided || !m.Allowed() {
		t.Fatalf("no row: %+v %v", m, err)
	}
	at := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	if err := r.SaveSDKInstall(t.Context(), "p1", domain.SDKInstall{Decided: true, By: "owner", At: at}); err != nil {
		t.Fatal(err)
	}
	if m, err := r.SDKInstall(t.Context(), "p1"); err != nil || !m.Decided || m.Allowed() || m.By != "owner" || !m.At.Equal(at) || m.ByID != "" {
		t.Fatalf("off: %+v %v", m, err)
	}
	if err := r.SaveSDKInstall(t.Context(), "p1", domain.SDKInstall{Decided: true, Enabled: true, By: "owner", At: at}); err != nil {
		t.Fatal(err)
	}
	if m, _ := r.SDKInstall(t.Context(), "p1"); !m.Allowed() || !m.Decided {
		t.Fatalf("on again: %+v", m)
	}
	if err := r.SaveSDKInstall(t.Context(), "gone", domain.SDKInstall{Decided: true}); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("unknown project: %v", err)
	}
}

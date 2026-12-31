package sqlite

import (
	"errors"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/app"
	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/db/dbtest"
)

var _ app.ConnectionRepository = (*TelegramRepository)(nil)

func TestTelegramConnectionRoundTrip(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	r := NewTelegramRepository(d)
	if _, _, err := r.Connection(t.Context()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("nothing saved = %v", err)
	}
	now := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	for i, want := range []domain.TelegramConnection{
		{Mode: domain.UpdateAlways, Proxy: domain.ProxyAddress{Scheme: domain.ProxySOCKS5, Host: "2001:db8::1", Port: 1080}, Generation: 1},
		{Mode: domain.UpdateOnDemand, Proxy: domain.ProxyAddress{Scheme: domain.ProxyHTTPS, Host: "proxy.example.com", Port: 65535}, Generation: 2},
		{Mode: domain.UpdateOnDemand, Generation: 3}, // the proxy is removed
	} {
		at := now.Add(time.Duration(i) * time.Minute)
		if err := r.SaveConnection(t.Context(), want, at); err != nil {
			t.Fatal(err)
		}
		got, gotAt, err := r.Connection(t.Context())
		if err != nil || got != want || !gotAt.Equal(at) {
			t.Fatalf("connection = %+v at %v, %v; want %+v", got, gotAt, err, want)
		}
	}
	var n int
	if err := d.QueryRowContext(t.Context(), "SELECT count(*) FROM telegram_connection").Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows = %d, %v", n, err)
	}
}

// The schema is the last line: a row the domain would never write is refused.
func TestTelegramConnectionSchemaRefusesNonsense(t *testing.T) {
	t.Parallel()
	r := NewTelegramRepository(dbtest.Open(t))
	now := time.Now()
	for name, c := range map[string]domain.TelegramConnection{
		"mode":            {Mode: "webhook", Generation: 1},
		"scheme":          {Mode: domain.UpdateAlways, Proxy: domain.ProxyAddress{Scheme: "ftp", Host: "h", Port: 21}, Generation: 1},
		"port":            {Mode: domain.UpdateAlways, Proxy: domain.ProxyAddress{Scheme: domain.ProxyHTTP, Host: "h", Port: 70000}, Generation: 1},
		"host only":       {Mode: domain.UpdateAlways, Proxy: domain.ProxyAddress{Host: "h"}, Generation: 1},
		"no host":         {Mode: domain.UpdateAlways, Proxy: domain.ProxyAddress{Scheme: domain.ProxyHTTP, Port: 80}, Generation: 1},
		"zero generation": {Mode: domain.UpdateAlways},
	} {
		if err := r.SaveConnection(t.Context(), c, now); err == nil {
			t.Errorf("%s: saved %+v", name, c)
		}
	}
}

func TestConnectionCheckKeepsOnlyTheLatest(t *testing.T) {
	t.Parallel()
	d := dbtest.Open(t)
	r := NewTelegramRepository(d)
	if _, err := r.ConnectionCheck(t.Context()); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("no check = %v", err)
	}
	now := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	same := func(a, b domain.ConnectionCheck) bool {
		fin := a.FinishedAt == nil && b.FinishedAt == nil || a.FinishedAt != nil && b.FinishedAt != nil && a.FinishedAt.Equal(*b.FinishedAt)
		return fin && a.ID == b.ID && a.State == b.State && a.Reason == b.Reason && a.BotUsername == b.BotUsername &&
			a.Generation == b.Generation && a.RequestedAt.Equal(b.RequestedAt)
	}
	roundTrip := func(c domain.ConnectionCheck) {
		t.Helper()
		if err := r.SaveConnectionCheck(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		if got, err := r.ConnectionCheck(t.Context()); err != nil || !same(got, c) {
			t.Fatalf("check = %+v, %v; want %+v", got, err, c)
		}
	}
	c := domain.NewConnectionCheck("chk1", 0, now)
	roundTrip(c)
	c.Fail(domain.CheckReasonConflict, now.Add(time.Second))
	roundTrip(c)
	next := domain.NewConnectionCheck("chk2", 4, now.Add(time.Minute))
	roundTrip(next)
	next.Succeed("kindev_bot", now.Add(2*time.Minute))
	roundTrip(next)
	var n int
	if err := d.QueryRowContext(t.Context(), "SELECT count(*) FROM telegram_connection_checks").Scan(&n); err != nil || n != 1 {
		t.Fatalf("rows = %d, %v", n, err)
	}
	// A failure without a reason, or a finished check without a time, is not a state the domain produces.
	at := now
	for name, bad := range map[string]domain.ConnectionCheck{
		"failed without reason":  {ID: "x", State: domain.CheckFailed, RequestedAt: now, FinishedAt: &at},
		"ok without finish time": {ID: "x", State: domain.CheckOK, RequestedAt: now},
		"pending but finished":   {ID: "x", State: domain.CheckPending, RequestedAt: now, FinishedAt: &at},
		"no id":                  {State: domain.CheckPending, RequestedAt: now},
	} {
		if err := r.SaveConnectionCheck(t.Context(), bad); err == nil {
			t.Errorf("%s: saved", name)
		}
	}
}

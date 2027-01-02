package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// memConnections is an in-memory ConnectionRepository.
type memConnections struct {
	mu      sync.Mutex
	conn    *domain.TelegramConnection
	at      time.Time
	check   *domain.ConnectionCheck
	saveErr error
}

func (m *memConnections) Connection(context.Context) (domain.TelegramConnection, time.Time, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.conn == nil {
		return domain.TelegramConnection{}, time.Time{}, domain.ErrNotFound
	}
	return *m.conn, m.at, nil
}

func (m *memConnections) SaveConnection(_ context.Context, c domain.TelegramConnection, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saveErr != nil {
		return m.saveErr
	}
	m.conn, m.at = &c, now
	return nil
}

func (m *memConnections) ConnectionCheck(context.Context) (domain.ConnectionCheck, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.check == nil {
		return domain.ConnectionCheck{}, domain.ErrNotFound
	}
	return *m.check, nil
}

func (m *memConnections) SaveConnectionCheck(_ context.Context, c domain.ConnectionCheck) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.check = &c
	return nil
}

// memProxyVault is an in-memory ProxyCredentialVault that counts its writes.
type memProxyVault struct {
	mu            sync.Mutex
	creds         *domain.ProxyCredentials
	by            string
	sets, cleared int
}

func (v *memProxyVault) ProxyCredentials(context.Context) (domain.ProxyCredentials, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.creds == nil {
		return domain.ProxyCredentials{}, domain.ErrNotFound
	}
	return *v.creds, nil
}

func (v *memProxyVault) SetProxyCredentials(_ context.Context, c domain.ProxyCredentials, by string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.creds, v.by = &c, by
	v.sets++
	return nil
}

func (v *memProxyVault) ClearProxyCredentials(context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.creds = nil
	v.cleared++
	return nil
}

func (v *memProxyVault) stored() *domain.ProxyCredentials {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.creds
}

// memOutbox records what was queued; it delivers nothing.
type memOutbox struct {
	mu   sync.Mutex
	msgs []messaging.Message
	err  error
}

func (o *memOutbox) Enqueue(_ context.Context, m messaging.Message) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != nil {
		return o.err
	}
	o.msgs = append(o.msgs, m)
	return nil
}

func (o *memOutbox) queued() []messaging.Message {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]messaging.Message(nil), o.msgs...)
}

type connEnv struct {
	svc     *TelegramConnectionService
	repo    *memConnections
	vault   *memProxyVault
	outbox  *memOutbox
	audit   *memAudit
	logs    *bytes.Buffer
	now     time.Time
	changed int
}

var (
	connOwner  = auth.Principal{UserID: "u-owner", Login: "owner", Owner: true}
	connMember = auth.Principal{UserID: "u-alice", Login: "alice"}
)

const (
	proxyLogin    = "proxy-login-7"
	proxyPassword = "hunter2-proxy-password"
)

func newConnEnv(t *testing.T) *connEnv {
	t.Helper()
	e := &connEnv{repo: &memConnections{}, vault: &memProxyVault{}, outbox: &memOutbox{}, audit: &memAudit{},
		logs: &bytes.Buffer{}, now: time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)}
	n := 0
	e.svc = &TelegramConnectionService{Repo: e.repo, Vault: e.vault, Outbox: e.outbox, Tx: directTx{}, Audit: e.audit,
		Now: func() time.Time { return e.now }, NewID: func() string { n++; return fmt.Sprintf("chk%d", n) },
		OnChanged: func() { e.changed++ }, Logger: slog.New(slog.NewTextHandler(e.logs, nil))}
	return e
}

// leaked fails the test if the proxy login or password shows up in s.
func leaked(t *testing.T, what, s string) {
	t.Helper()
	if strings.Contains(s, proxyPassword) || strings.Contains(s, proxyLogin) {
		t.Fatalf("%s carries the proxy credentials: %s", what, s)
	}
}

func TestConnectionDefaultsUntilSaved(t *testing.T) {
	t.Parallel()
	e := newConnEnv(t)
	v, err := e.svc.Settings(t.Context(), connOwner)
	if err != nil || v.UpdateMode != domain.UpdateOnDemand || v.ProxyURL != "" || v.ProxyCredentialsSet || v.Generation != 0 || !v.UpdatedAt.IsZero() {
		t.Fatalf("defaults = %+v, %v", v, err)
	}
	rc, err := e.svc.Current(t.Context())
	if err != nil || rc.Mode != domain.UpdateOnDemand || !rc.Proxy.IsZero() || rc.Credentials != nil {
		t.Fatalf("current = %+v, %v", rc, err)
	}
}

// AC: only the Owner reads or changes the setting, queues a check or reads its result.
func TestConnectionIsOwnerOnly(t *testing.T) {
	t.Parallel()
	e := newConnEnv(t)
	in := ConnectionInput{UpdateMode: "always", ProxyURL: "socks5://127.0.0.1:1080", ProxyUsername: proxyLogin, ProxyPassword: proxyPassword}
	if _, err := e.svc.Settings(t.Context(), connMember); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("Settings = %v", err)
	}
	if err := e.svc.CheckSaveSettings(connMember, in); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("CheckSaveSettings = %v", err)
	}
	if _, err := e.svc.SaveSettings(t.Context(), connMember, in); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("SaveSettings = %v", err)
	}
	if _, err := e.svc.RequestCheck(t.Context(), connMember); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("RequestCheck = %v", err)
	}
	if _, err := e.svc.LastCheck(t.Context(), connMember); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("LastCheck = %v", err)
	}
	if e.repo.conn != nil || e.vault.stored() != nil || len(e.outbox.queued()) != 0 || len(e.audit.kinds()) != 0 || e.changed != 0 {
		t.Fatal("a member changed something")
	}
}

// AC: the credentials go to the vault and are never returned; the audit entry has no secrets; the running clients
// are told about the change.
func TestSaveConnectionStoresCredentialsInTheVaultOnly(t *testing.T) {
	t.Parallel()
	e := newConnEnv(t)
	v, err := e.svc.SaveSettings(t.Context(), connOwner, ConnectionInput{UpdateMode: "always",
		ProxyURL: "SOCKS5://Proxy.Example.com:1080", ProxyUsername: proxyLogin, ProxyPassword: proxyPassword})
	if err != nil {
		t.Fatal(err)
	}
	if v.UpdateMode != domain.UpdateAlways || v.ProxyURL != "socks5://proxy.example.com:1080" || !v.ProxyCredentialsSet ||
		v.Generation != 1 || !v.UpdatedAt.Equal(e.now) {
		t.Fatalf("view = %+v", v)
	}
	leaked(t, "the view", fmt.Sprintf("%+v %#v", v, v))
	if c := e.vault.stored(); c == nil || c.Username != proxyLogin || c.Password != proxyPassword || e.vault.by != "u-owner" {
		t.Fatal("credentials are not in the vault")
	}
	leaked(t, "the stored setting", fmt.Sprintf("%+v", *e.repo.conn))
	a := e.audit.last()
	if a.Kind != KindTelegramConnectionUpdated || a.Subject != "integration:telegram" || a.Actor.ID != "u-owner" ||
		a.Details["updateMode"] != "always" || a.Details["proxy"] != "socks5://proxy.example.com:1080" ||
		a.Details["proxyAuth"] != "set" || a.Details["generation"] != "1" {
		t.Fatalf("audit = %+v", a)
	}
	leaked(t, "the audit entry", fmt.Sprintf("%+v", a))
	leaked(t, "the log", e.logs.String())
	if e.changed != 1 {
		t.Fatalf("OnChanged called %d times", e.changed)
	}
	// The process's own clients get the credentials, with the generation to notice the change by.
	rc, err := e.svc.Current(t.Context())
	if err != nil || rc.Generation != 1 || rc.Proxy.Scheme != domain.ProxySOCKS5 || rc.Credentials == nil ||
		rc.Credentials.Password != proxyPassword {
		t.Fatalf("current = %v", err)
	}
}

// AC: empty credentials keep the stored ones; clearing them or the proxy removes the vault slot.
func TestSaveConnectionKeepsOrClearsCredentials(t *testing.T) {
	t.Parallel()
	e := newConnEnv(t)
	save := func(in ConnectionInput) ConnectionView {
		t.Helper()
		v, err := e.svc.SaveSettings(t.Context(), connOwner, in)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	save(ConnectionInput{UpdateMode: "on_demand", ProxyURL: "http://proxy.example.com:3128", ProxyUsername: proxyLogin, ProxyPassword: proxyPassword})

	v := save(ConnectionInput{UpdateMode: "always", ProxyURL: "https://proxy.example.com:8443"})
	if !v.ProxyCredentialsSet || v.Generation != 2 || e.vault.stored() == nil || e.vault.sets != 1 || e.vault.cleared != 0 {
		t.Fatalf("empty credentials did not keep the stored ones: %+v", v)
	}
	if a := e.audit.last(); a.Details["proxyAuth"] != "kept" {
		t.Fatalf("audit = %+v", a.Details)
	}

	v = save(ConnectionInput{UpdateMode: "always", ProxyURL: "https://proxy.example.com:8443", ClearProxyCredentials: true})
	if v.ProxyCredentialsSet || v.ProxyURL == "" || e.vault.stored() != nil {
		t.Fatalf("credentials not cleared: %+v", v)
	}
	if a := e.audit.last(); a.Details["proxyAuth"] != "cleared" {
		t.Fatalf("audit = %+v", a.Details)
	}

	save(ConnectionInput{UpdateMode: "always", ProxyURL: "https://proxy.example.com:8443", ProxyUsername: proxyLogin, ProxyPassword: proxyPassword})
	v = save(ConnectionInput{UpdateMode: "always"}) // the proxy is removed
	if v.ProxyURL != "" || v.ProxyCredentialsSet || e.vault.stored() != nil || v.Generation != 5 {
		t.Fatalf("removing the proxy left something: %+v", v)
	}
	if a := e.audit.last(); a.Details["proxy"] != "none" || a.Details["proxyAuth"] != "cleared" {
		t.Fatalf("audit = %+v", a.Details)
	}
	if rc, err := e.svc.Current(t.Context()); err != nil || !rc.Proxy.IsZero() || rc.Credentials != nil {
		t.Fatalf("current = %+v, %v", rc, err)
	}
	if e.changed != 5 {
		t.Fatalf("OnChanged called %d times", e.changed)
	}
}

func TestSaveConnectionRefusesBadInputWithoutChangingAnything(t *testing.T) {
	t.Parallel()
	e := newConnEnv(t)
	for name, tc := range map[string]struct {
		in          ConnectionInput
		field, code string
	}{
		"mode":                {ConnectionInput{UpdateMode: "webhook"}, "updateMode", "update_mode"},
		"scheme":              {ConnectionInput{UpdateMode: "always", ProxyURL: "ftp://proxy:21"}, "proxyUrl", "proxy_scheme"},
		"credentials in url":  {ConnectionInput{UpdateMode: "always", ProxyURL: "http://" + proxyLogin + ":" + proxyPassword + "@proxy:3128"}, "proxyUrl", "proxy_url_credentials"},
		"login without proxy": {ConnectionInput{UpdateMode: "always", ProxyUsername: proxyLogin, ProxyPassword: proxyPassword}, "proxyUrl", "proxy_url_required"},
		"password only":       {ConnectionInput{UpdateMode: "always", ProxyURL: "http://proxy:3128", ProxyPassword: proxyPassword}, "proxyUsername", "proxy_username_required"},
		"set and clear":       {ConnectionInput{UpdateMode: "always", ProxyURL: "http://proxy:3128", ProxyUsername: proxyLogin, ClearProxyCredentials: true}, "clearProxyCredentials", "proxy_credentials_conflict"},
	} {
		var ve *domain.ValidationError
		if err := e.svc.CheckSaveSettings(connOwner, tc.in); !errors.As(err, &ve) || ve.Field != tc.field || ve.Code != tc.code {
			t.Errorf("%s: CheckSaveSettings = %v", name, err)
		} else {
			leaked(t, name+" error", err.Error())
		}
		if _, err := e.svc.SaveSettings(t.Context(), connOwner, tc.in); !errors.As(err, &ve) {
			t.Errorf("%s: SaveSettings = %v", name, err)
		}
	}
	if e.repo.conn != nil || e.vault.stored() != nil || len(e.audit.kinds()) != 0 || e.changed != 0 {
		t.Fatal("a refused change left something behind")
	}
}

// A failed save announces nothing: the running clients keep what they have.
func TestSaveConnectionFailureIsNotAnnounced(t *testing.T) {
	t.Parallel()
	e := newConnEnv(t)
	e.repo.saveErr = errors.New("disk full")
	if _, err := e.svc.SaveSettings(t.Context(), connOwner, ConnectionInput{UpdateMode: "always"}); err == nil {
		t.Fatal("no error")
	}
	if e.changed != 0 || len(e.audit.kinds()) != 0 {
		t.Fatal("a failed save was announced or audited")
	}
}

// AC: requesting a check only queues a message; nothing secret is in it.
func TestRequestCheckOnlyQueuesAMessage(t *testing.T) {
	t.Parallel()
	e := newConnEnv(t)
	if _, err := e.svc.SaveSettings(t.Context(), connOwner, ConnectionInput{UpdateMode: "always",
		ProxyURL: "http://proxy.example.com:3128", ProxyUsername: proxyLogin, ProxyPassword: proxyPassword}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.LastCheck(t.Context(), connOwner); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("no check yet = %v", err)
	}
	c, err := e.svc.RequestCheck(t.Context(), connOwner)
	if err != nil || c.ID != "chk1" || c.State != domain.CheckPending || c.Generation != 1 {
		t.Fatalf("check = %+v, %v", c, err)
	}
	q := e.outbox.queued()
	if len(q) != 1 || q[0].Adapter != AdapterTelegramCheck || q[0].Topic != TopicTelegramConnectionCheck ||
		q[0].Key != "connection-check/chk1" || string(q[0].Payload) != `{"checkId":"chk1"}` {
		t.Fatalf("queued = %+v", q)
	}
	// A second press while the first check runs does not queue another.
	e.now = e.now.Add(time.Minute)
	if again, err := e.svc.RequestCheck(t.Context(), connOwner); err != nil || again.ID != "chk1" || len(e.outbox.queued()) != 1 {
		t.Fatalf("second request = %+v, %v", again, err)
	}
	if got, err := e.svc.LastCheck(t.Context(), connOwner); err != nil || got.State != domain.CheckPending {
		t.Fatalf("last = %+v, %v", got, err)
	}
	// A check nobody finished is shown as failed, and the next press starts a new one.
	e.now = e.now.Add(domain.ConnectionCheckTimeout)
	if got, err := e.svc.LastCheck(t.Context(), connOwner); err != nil || got.State != domain.CheckFailed || got.Reason != domain.CheckReasonExpired {
		t.Fatalf("expired = %+v, %v", got, err)
	}
	if next, err := e.svc.RequestCheck(t.Context(), connOwner); err != nil || next.ID != "chk2" || len(e.outbox.queued()) != 2 {
		t.Fatalf("after expiry = %+v, %v", next, err)
	}
}

func TestRequestCheckWithoutAWorkerOrAQueue(t *testing.T) {
	t.Parallel()
	e := newConnEnv(t)
	e.outbox.err = errors.New("queue is down")
	if _, err := e.svc.RequestCheck(t.Context(), connOwner); err == nil {
		t.Fatal("a check that was not queued was reported as requested")
	}
	e.svc.Outbox = nil
	if _, err := e.svc.RequestCheck(t.Context(), connOwner); !errors.Is(err, ErrConnectionCheckUnavailable) {
		t.Fatalf("without an outbox = %v", err)
	}
}

// AC: the worker's outcome is stored with a reason code and read back.
func TestCompleteCheckStoresTheOutcome(t *testing.T) {
	t.Parallel()
	e := newConnEnv(t)
	c, err := e.svc.RequestCheck(t.Context(), connOwner)
	if err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(3 * time.Second)
	if err := e.svc.CompleteCheck(t.Context(), c.ID, CheckOutcome{Reason: domain.CheckReasonProxyAuthFailed}); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.LastCheck(t.Context(), connOwner)
	if err != nil || got.State != domain.CheckFailed || got.Reason != domain.CheckReasonProxyAuthFailed || got.FinishedAt == nil ||
		!got.FinishedAt.Equal(e.now) {
		t.Fatalf("failed check = %+v, %v", got, err)
	}
	// A redelivered message does not rewrite a finished check.
	if err := e.svc.CompleteCheck(t.Context(), c.ID, CheckOutcome{BotUsername: "kindev_bot"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.LastCheck(t.Context(), connOwner); got.State != domain.CheckFailed {
		t.Fatalf("a finished check changed: %+v", got)
	}

	next, err := e.svc.RequestCheck(t.Context(), connOwner)
	if err != nil || next.ID == c.ID {
		t.Fatalf("next = %+v, %v", next, err)
	}
	// The outcome of the replaced check is dropped; an unknown one too.
	for _, id := range []string{c.ID, "nope"} {
		if err := e.svc.CompleteCheck(t.Context(), id, CheckOutcome{BotUsername: "other_bot"}); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := e.svc.LastCheck(t.Context(), connOwner); got.ID != next.ID || got.State != domain.CheckPending {
		t.Fatalf("a stale outcome was stored: %+v", got)
	}
	if err := e.svc.CompleteCheck(t.Context(), next.ID, CheckOutcome{BotUsername: "kindev_bot"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.LastCheck(t.Context(), connOwner); got.State != domain.CheckOK || got.BotUsername != "kindev_bot" || got.Reason != "" {
		t.Fatalf("ok check = %+v", got)
	}
}

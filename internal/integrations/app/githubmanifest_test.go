package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

const ghCode = "a180b1a3d263c81bc6441d7b990bae27d4c10679"

type manifestStore struct{ m *domain.GitHubManifest }

func (s *manifestStore) GitHubManifest(context.Context) (domain.GitHubManifest, error) {
	if s.m == nil {
		return domain.GitHubManifest{}, domain.ErrNotFound
	}
	return *s.m, nil
}

func (s *manifestStore) SaveGitHubManifest(_ context.Context, m domain.GitHubManifest) error {
	s.m = &m
	return nil
}

func (s *manifestStore) DeleteGitHubManifest(context.Context) error { s.m = nil; return nil }

// busyTx fails the first transactions, as a locked database does.
type busyTx struct{ fail int }

func (b *busyTx) InTx(ctx context.Context, fn func(context.Context) error) error {
	if b.fail > 0 {
		b.fail--
		return errors.New("database is locked")
	}
	return fn(ctx)
}

var sessA = []byte("session-a")

type manifestEnv struct {
	*ghEnv
	flows *manifestStore
}

func newManifestEnv(t *testing.T) *manifestEnv {
	t.Helper()
	e := &manifestEnv{ghEnv: newGitHubEnv(t), flows: &manifestStore{}}
	n := 0
	e.gh.Manifests = app.ManifestConfig{Store: e.flows, WebURL: "https://github.com", PublicOrigin: "https://panel.example.com",
		NewState: func() string { n++; return "state-" + string(rune('0'+n)) }}
	key, err := domain.NewPrivateKey(testKeyPEM())
	if err != nil {
		t.Fatal(err)
	}
	hook, _ := domain.NewWebhookSecret(hookSecret)
	e.api.conv = domain.AppConversion{AppID: 77, Slug: "kindevai-x", PrivateKey: key, WebhookSecret: hook}
	return e
}

func startInput(replace int64) app.StartManifestInput {
	return app.StartManifestInput{ManifestOptions: domain.ManifestOptions{Administration: true, Webhook: true},
		ReplaceAppID: replace, Origin: "https://panel.example.com", Host: "panel.example.com", SessionHash: sessA}
}

// toExchange runs a flow up to the enqueued exchange and returns its delivery.
func (e *manifestEnv) toExchange(t *testing.T, replace int64) messaging.Delivery {
	t.Helper()
	m, err := e.gh.StartManifest(t.Context(), owner, startInput(replace))
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.gh.LeaveForGitHub(t.Context(), owner, sessA, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, state, _ := strings.Cut(out.Action, "state=")
	v, err := e.gh.ReturnFromGitHub(t.Context(), owner, sessA, ghCode, state)
	if err != nil || v.Flow == nil || v.Flow.Status != domain.ManifestExchanging {
		t.Fatalf("return: %+v %v", v, err)
	}
	last := e.out.msgs[len(e.out.msgs)-1]
	if last.Topic != app.TopicManifestExchange || strings.Contains(string(last.Payload), ghCode) {
		t.Fatalf("outbox message: %+v", last)
	}
	return messaging.Delivery{Topic: last.Topic, Payload: last.Payload, Attempt: 1}
}

func (e *manifestEnv) wantNoLeaks(t *testing.T) {
	t.Helper()
	var msgs strings.Builder
	for _, m := range e.out.msgs {
		msgs.Write(m.Payload)
	}
	for _, leak := range []string{ghCode, "PRIVATE KEY", hookSecret} {
		if strings.Contains(e.logs.String(), leak) || strings.Contains(e.audit.dump(), leak) || strings.Contains(msgs.String(), leak) {
			t.Fatalf("%.12s leaked", leak)
		}
	}
	if _, err := e.gh.Vault.Credential(t.Context(), domain.SecretGitHubManifestCode); !errors.Is(err, domain.ErrSecretNotSet) {
		t.Fatalf("the temporary code must be deleted: %v", err)
	}
}

// AC: the code is exchanged through the outbox only; App ID, key and secret land in the vault, the App is tested and
// its repositories are read again.
func TestManifestConnectsTheApp(t *testing.T) {
	t.Parallel()
	e := newManifestEnv(t)
	d := e.toExchange(t, 0)
	if len(e.api.calls) != 0 {
		t.Fatalf("GitHub called outside the outbox: %v", e.api.calls)
	}
	if err := e.gh.HandleManifestExchange(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	if f := e.flows.m; f.Status != domain.ManifestDone || f.Code != "" {
		t.Fatalf("flow: %+v", f)
	}
	a, err := e.store.GitHubApp(t.Context())
	if err != nil || a.AppID != 77 || a.Slug != "kindevai-x" || a.Check.Status != domain.CheckPending {
		t.Fatalf("app: %+v %v", a, err)
	}
	key, err := e.gh.Vault.Credential(t.Context(), domain.SecretGitHubAppPrivateKey)
	if err != nil || !strings.Contains(key.Reveal(), "PRIVATE KEY") {
		t.Fatalf("key: %v", err)
	}
	if sec, err := e.gh.Vault.Credential(t.Context(), domain.SecretGitHubWebhookSecret); err != nil || sec.Reveal() != hookSecret {
		t.Fatalf("webhook secret: %v", err)
	}
	e.wantNoLeaks(t)
	// A redelivery does not use the code again.
	if err := e.gh.HandleManifestExchange(t.Context(), d); err != nil || len(e.api.calls) != 1 {
		t.Fatalf("redelivery: %v %v", err, e.api.calls)
	}
}

func TestManifestIsOwnerOnlyAndAvailable(t *testing.T) {
	t.Parallel()
	e := newManifestEnv(t)
	member := auth.Principal{UserID: "bob1", Login: "bob"}
	if _, err := e.gh.StartManifest(t.Context(), member, startInput(0)); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("start: %v", err)
	}
	if _, err := e.gh.LeaveForGitHub(t.Context(), member, sessA, "x"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("leave: %v", err)
	}
	if _, err := e.gh.ReturnFromGitHub(t.Context(), member, sessA, ghCode, "s"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("return: %v", err)
	}
	if _, err := e.gh.Manifest(t.Context(), member); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("view: %v", err)
	}
	if err := e.gh.CancelManifest(t.Context(), member); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("cancel: %v", err)
	}
	in := startInput(0)
	in.SessionHash = nil
	if _, err := e.gh.StartManifest(t.Context(), owner, in); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("no session: %v", err)
	}
	// GitHub Enterprise Server and the demo lead to the manual way.
	e.gh.Manifests.WebURL, e.gh.Manifests.Reason = "", "enterprise"
	if _, err := e.gh.StartManifest(t.Context(), owner, startInput(0)); !errors.Is(err, domain.ErrManifestUnavailable) {
		t.Fatalf("enterprise: %v", err)
	}
	if v, err := e.gh.Manifest(t.Context(), owner); err != nil || v.Available || v.Reason != "enterprise" {
		t.Fatalf("view: %+v %v", v, err)
	}
}

// AC: a connected App is never replaced without naming it, and not when another one was connected meanwhile.
func TestManifestNeverReplacesAnAppSilently(t *testing.T) {
	t.Parallel()
	e := newManifestEnv(t)
	configure := func(id string) {
		if _, err := e.gh.ConfigureGitHub(t.Context(), owner, app.GitHubInput{AppID: id, PrivateKey: testKeyPEM(), WebhookSecret: hookSecret}); err != nil {
			t.Fatal(err)
		}
	}
	configure("42")
	for _, id := range []int64{0, 41} {
		if _, err := e.gh.StartManifest(t.Context(), owner, startInput(id)); !errors.Is(err, domain.ErrAppConnected) {
			t.Fatalf("replace %d: %v", id, err)
		}
	}
	d := e.toExchange(t, 42)
	configure("43") // by hand, while the Owner was on GitHub
	e.accept(t)
	if err := e.gh.HandleManifestExchange(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	if a, _ := e.store.GitHubApp(t.Context()); a.AppID != 43 || e.flows.m.Code != domain.ManifestAppChanged {
		t.Fatalf("app %d, flow %+v", a.AppID, e.flows.m)
	}
	// Confirmed: the new App replaces it, and without a webhook the old secret goes too.
	e.api.conv.WebhookSecret = domain.Secret{}
	if err := e.gh.HandleManifestExchange(t.Context(), e.toExchange(t, 43)); err != nil {
		t.Fatal(err)
	}
	if a, _ := e.store.GitHubApp(t.Context()); a.AppID != 77 {
		t.Fatalf("app = %d", a.AppID)
	}
	if _, err := e.gh.Vault.Credential(t.Context(), domain.SecretGitHubWebhookSecret); !errors.Is(err, domain.ErrSecretNotSet) {
		t.Fatalf("the replaced App's webhook secret stays: %v", err)
	}
	e.wantNoLeaks(t)
}

// AC: failure paths — expired code, outage, unusable answer — end with a code the Owner can act on.
func TestManifestExchangeFailures(t *testing.T) {
	t.Parallel()
	t.Run("expired or used code", func(t *testing.T) {
		t.Parallel()
		e := newManifestEnv(t)
		d := e.toExchange(t, 0)
		e.api.convErr = domain.ErrGitHubNotFound
		if err := e.gh.HandleManifestExchange(t.Context(), d); err != nil || e.flows.m.Code != domain.ManifestCodeRefused {
			t.Fatalf("%v %+v", err, e.flows.m)
		}
		e.wantNoLeaks(t)
	})
	t.Run("unusable answer", func(t *testing.T) {
		t.Parallel()
		e := newManifestEnv(t)
		d := e.toExchange(t, 0)
		e.api.convErr = errors.New("bad_response")
		if err := e.gh.HandleManifestExchange(t.Context(), d); err != nil || e.flows.m.Code != domain.ManifestBadAnswer {
			t.Fatalf("%v %+v", err, e.flows.m)
		}
		e.wantNoLeaks(t)
	})
	t.Run("outage is retried, then fails", func(t *testing.T) {
		t.Parallel()
		e := newManifestEnv(t)
		d := e.toExchange(t, 0)
		e.api.convErr = domain.ErrGitHubUnavailable
		err := e.gh.HandleManifestExchange(t.Context(), d)
		if err == nil || messaging.IsPermanent(err) || e.flows.m.Status != domain.ManifestExchanging {
			t.Fatalf("%v %+v", err, e.flows.m)
		}
		if _, err := e.gh.StartManifest(t.Context(), owner, startInput(0)); !errors.Is(err, domain.ErrManifestBusy) {
			t.Fatalf("start during an exchange: %v", err)
		}
		if err := e.gh.CancelManifest(t.Context(), owner); !errors.Is(err, domain.ErrManifestBusy) {
			t.Fatalf("cancel during an exchange: %v", err)
		}
		if err := e.gh.ManifestExchangeDead(t.Context(), d, err); err != nil || e.flows.m.Code != domain.ManifestUnreachable {
			t.Fatalf("dead: %v %+v", err, e.flows.m)
		}
		e.wantNoLeaks(t)
	})
	t.Run("the database is busy after the exchange", func(t *testing.T) {
		t.Parallel()
		e := newManifestEnv(t)
		d := e.toExchange(t, 0)
		e.gh.Tx = &busyTx{fail: 2}
		if err := e.gh.HandleManifestExchange(t.Context(), d); err != nil {
			t.Fatal(err)
		}
		if a, err := e.store.GitHubApp(t.Context()); err != nil || a.AppID != 77 || len(e.api.calls) != 1 {
			t.Fatalf("the App was lost: %v, GitHub calls %v", err, e.api.calls)
		}
	})
	t.Run("not dropped at the deadline while on the wire", func(t *testing.T) {
		t.Parallel()
		e := newManifestEnv(t)
		d := e.toExchange(t, 0)
		e.api.during = func() {
			e.now = e.now.Add(domain.ManifestExchangeTTL + time.Second)
			if err := e.gh.CancelManifest(t.Context(), owner); !errors.Is(err, domain.ErrManifestBusy) {
				t.Errorf("cancel: %v", err)
			}
		}
		if err := e.gh.HandleManifestExchange(t.Context(), d); err != nil || e.flows.m.Status != domain.ManifestDone {
			t.Fatalf("%v %+v", err, e.flows.m)
		}
	})
	t.Run("superseded while on the wire", func(t *testing.T) {
		t.Parallel()
		e := newManifestEnv(t)
		d := e.toExchange(t, 0)
		e.api.during = func() {
			m := *e.flows.m
			m.ID, m.Status = "newer", domain.ManifestOpen
			e.flows.m = &m
		}
		if err := e.gh.HandleManifestExchange(t.Context(), d); err != nil {
			t.Fatal(err)
		}
		if _, err := e.store.GitHubApp(t.Context()); !errors.Is(err, domain.ErrNotConfigured) || e.flows.m.Status != domain.ManifestOpen {
			t.Fatalf("a superseded App was connected: %v %+v", err, e.flows.m)
		}
	})
	t.Run("overdue exchange", func(t *testing.T) {
		t.Parallel()
		e := newManifestEnv(t)
		d := e.toExchange(t, 0)
		e.now = e.now.Add(domain.ManifestExchangeTTL)
		if err := e.gh.HandleManifestExchange(t.Context(), d); err != nil || len(e.api.calls) != 0 || e.flows.m.Code != domain.ManifestUnreachable {
			t.Fatalf("%v %v %+v", err, e.api.calls, e.flows.m)
		}
		e.wantNoLeaks(t)
	})
	t.Run("answered just after the deadline", func(t *testing.T) {
		t.Parallel()
		e := newManifestEnv(t)
		d := e.toExchange(t, 0)
		e.api.during = func() { e.now = e.now.Add(domain.ManifestExchangeTTL) }
		if err := e.gh.HandleManifestExchange(t.Context(), d); err != nil {
			t.Fatal(err)
		}
		if a, err := e.store.GitHubApp(t.Context()); err != nil || a.AppID != 77 || e.flows.m.Status != domain.ManifestDone {
			t.Fatalf("the key cannot be fetched again, keep it: %v %+v", err, e.flows.m)
		}
		e.wantNoLeaks(t)
	})
}

// AC: cancelled on GitHub — the Owner never returns: the flow expires, can be dropped, and a late return is refused.
func TestManifestCancelledOnGitHub(t *testing.T) {
	t.Parallel()
	e := newManifestEnv(t)
	m, err := e.gh.StartManifest(t.Context(), owner, startInput(0))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.gh.LeaveForGitHub(t.Context(), owner, sessA, m.ID); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(domain.ManifestTTL + time.Second)
	if v, err := e.gh.Manifest(t.Context(), owner); err != nil || v.Flow.Status != domain.ManifestFailed || v.Flow.Code != domain.ManifestExpired {
		t.Fatalf("view: %+v %v", v.Flow, err)
	}
	if _, err := e.gh.ReturnFromGitHub(t.Context(), owner, sessA, ghCode, "state-1"); !errors.Is(err, domain.ErrManifestState) {
		t.Fatalf("late return: %v", err)
	}
	if !strings.Contains(e.audit.dump(), app.KindGitHubManifestRejected) {
		t.Fatal("a refused return must be audited")
	}
	if err := e.gh.CancelManifest(t.Context(), owner); err != nil || e.flows.m != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := e.gh.StartManifest(t.Context(), owner, startInput(0)); err != nil {
		t.Fatalf("start again: %v", err)
	}
}

// AC: created but not installed, and permissions waiting for approval, are visible after the App test.
func TestAppTestReadsInstallations(t *testing.T) {
	t.Parallel()
	e := newManifestEnv(t)
	refreshed := 0
	e.gh.InstallationsRead = func(context.Context) error { refreshed++; return nil }
	if err := e.gh.HandleManifestExchange(t.Context(), e.toExchange(t, 0)); err != nil {
		t.Fatal(err)
	}
	test := func() domain.GitHubApp {
		a, _ := e.store.GitHubApp(t.Context())
		if err := e.gh.HandleGitHubCheck(t.Context(), messaging.Delivery{Payload: []byte(`{"checkId":"` + a.Check.ID + `"}`)}); err != nil {
			t.Fatal(err)
		}
		a, _ = e.store.GitHubApp(t.Context())
		return a
	}
	e.api.check = domain.CheckResult{OK: true, Detail: "kindevai-x"}
	if a := test(); a.Installations == nil || len(a.Installations) != 0 || refreshed != 1 || e.api.forgotten != 1 {
		t.Fatalf("not installed: %+v refreshed=%d", a, refreshed)
	}
	e.api.installations = []domain.Installation{{ID: 7, Account: "acme", Permissions: map[string]string{"contents": "write",
		"checks": "read", "metadata": "read"}}}
	if _, err := e.gh.CheckGitHub(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	if a := test(); len(a.Installations) != 1 || len(a.Installations[0].Missing) != 1 || a.Installations[0].Missing[0] != "pull_requests" {
		t.Fatalf("pending approval: %+v", a.Installations)
	}
	e.api.installErr = domain.ErrGitHubUnavailable
	if _, err := e.gh.CheckGitHub(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	if a := test(); a.Check.Status != domain.CheckFailed || a.Check.Code != "unavailable" || len(a.Installations) != 1 || refreshed != 2 {
		t.Fatalf("a failed read keeps the last state: %+v", a)
	}
	e.api.installErr = domain.ErrGitHubAnswerTooLarge // our limit, not an outage (KIN-347)
	if _, err := e.gh.CheckGitHub(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	if a := test(); a.Check.Code != "too_large" {
		t.Fatalf("an answer over our limit: %+v", a.Check)
	}
}

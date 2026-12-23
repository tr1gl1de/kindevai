package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	ghrunnersdb "github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/sqlite"
	ghrunnersapp "github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	ghrunners "github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
)

// twoAccounts is GitHub with the App installed on acme (7, repository 5) and beta (8, repository 6).
type twoAccounts struct {
	mu        sync.Mutex
	suspended bool // acme suspended the App
	stale     bool // ... after the list of installations was read
	outage    bool // beta's repositories cannot be read
	betaName  string
	refusal   *ghRefusal    // acme's installation is refused this way
	ttl       time.Duration // of installation tokens; 0: long enough to be cached
}

// ghRefusal is how GitHub refuses one call of acme's installation: minting its token, or listing its repositories.
type ghRefusal struct {
	atToken    bool
	status     int
	message    string
	retryAfter string
	everyone   bool // beta's installation is refused the same way
	bare       bool // no JSON answer: something between the server and GitHub
}

func (g *twoAccounts) set(f func(*twoAccounts)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f(g)
}

func (g *twoAccounts) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	refuse := func() {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"This installation has been suspended"}`))
	}
	bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if x := g.refusal; x != nil && (x.atToken && (r.URL.Path == "/app/installations/7/access_tokens" ||
		x.everyone && r.URL.Path == "/app/installations/8/access_tokens") ||
		!x.atToken && r.URL.Path == "/installation/repositories" && (bearer == "ghs_7" || x.everyone)) {
		if x.retryAfter != "" {
			w.Header().Set("Retry-After", x.retryAfter)
		}
		w.WriteHeader(x.status)
		if x.bare {
			_, _ = w.Write([]byte("<html>Forbidden</html>"))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"message": x.message})
		return
	}
	switch r.URL.Path {
	case "/app/installations":
		at := "null"
		if g.suspended && !g.stale {
			at = `"2026-12-20T10:00:00Z"`
		}
		_, _ = fmt.Fprintf(w, `[{"id":7,"account":{"login":"Acme"},"suspended_at":%s},{"id":8,"account":{"login":"beta"}}]`, at)
	case "/app/installations/7/access_tokens", "/app/installations/8/access_tokens":
		if g.suspended && strings.Contains(r.URL.Path, "/7/") {
			refuse()
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"token":"ghs_%s","expires_at":%q}`, strings.Split(r.URL.Path, "/")[3],
			time.Now().Add(cmp.Or(g.ttl, time.Hour)).UTC().Format(time.RFC3339))
	case "/installation/repositories":
		switch {
		case bearer == "ghs_7" && g.suspended:
			refuse()
		case bearer == "ghs_7":
			_, _ = w.Write([]byte(`{"total_count":1,"repositories":[{"id":5,"full_name":"acme/ci","private":true}]}`))
		case g.outage:
			w.WriteHeader(http.StatusBadGateway)
		default:
			_, _ = fmt.Fprintf(w, `{"total_count":1,"repositories":[{"id":6,"full_name":%q,"private":true}]}`, g.betaName)
		}
	case "/repos/acme/ci/actions/runners":
		_, _ = w.Write([]byte(`{"total_count":1,"runners":[{"id":55,"name":"kdv-r1"}]}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

type shownInstallation struct {
	Suspended bool
	Refusal   string
}

// twoAccountsSync is the module against twoAccounts after a first sync, with a registered runner r1 on acme's
// repository.
type twoAccountsSync struct {
	store     *ghrunnersdb.Repository
	sync      func() error
	deliver   func() int
	shown     func() shownInstallation
	unchanged func()
	picker    func() pickerView
	dead      func() []messaging.DeadMessage
}

// pickerView is what the deploy form is given.
type pickerView struct {
	Repositories []struct {
		ID      int64  `json:"id"`
		Blocked string `json:"blocked"`
	} `json:"repositories"`
	Installations []struct {
		Account string `json:"account"`
		Reason  string `json:"reason"`
	} `json:"installations"`
}

func newTwoAccountsSync(t *testing.T, gh *twoAccounts) twoAccountsSync {
	t.Helper()
	ctx := t.Context()
	inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: newDataDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	addOwner(t, inst)
	srv := httptest.NewServer(gh)
	t.Cleanup(srv.Close)
	logger := slog.New(slog.DiscardHandler)
	msg, audit := newMessaging(inst, logger), newAudit(inst, logger)
	integ := newIntegrations(inst, msg, audit, srv.URL, logger)
	module := wireGHRunners(inst, msg, audit, integ, runnersapp.NewHub(), nil, &runnersgw.Handler{}, nil, logger)
	if _, err := integ.GitHub.ConfigureGitHub(ctx, ownerP, integrationsapp.GitHubInput{AppID: "42",
		PrivateKey: rsaKeyPEM(t), WebhookSecret: acceptHookToken}); err != nil {
		t.Fatal(err)
	}
	store := ghrunnersdb.New(inst.DB)
	sync := func() error {
		integ.GitHub.API.(interface{ ForgetRepositories() }).ForgetRepositories()
		return module.Service.HandleSync(ctx, messaging.Delivery{})
	}
	if err := sync(); err != nil {
		t.Fatal(err)
	}
	if _, err := inst.DB.ExecContext(ctx, `INSERT INTO runners(id, public_key, fingerprint, hostname, os, arch, status,
		enrollment_token_id, enrolled_at, approved_at) VALUES ('n1', ?, 'f', 'box', 'linux', 'amd64', 'approved', 't',
		'2026-12-10T12:00:00Z', '2026-12-10T12:00:00Z')`, []byte(strings.Repeat("k", 32))); err != nil {
		t.Fatal(err)
	}
	repo, err := store.Repository(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveNode(ctx, ghrunners.Node{ID: "n1"}); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRunner(ctx, ghrunners.Runner{ID: "r1", NodeID: "n1", Repo: repo, Name: "kdv-r1",
		Desired: ghrunners.DesiredEnabled, Spec: ghrunners.Spec{Labels: []string{"x"}, Image: ghrunnersapp.DefaultImage,
			DockerMode: ghrunners.ModeDind, Resources: ghrunners.Resources{CPUMillis: 1000, MemoryBytes: 1 << 30, CPUWeight: 100},
			Priority: 50, DrainTimeoutSec: 60}, Registration: ghrunners.RegistrationRegistered, GitHubRunnerID: 55,
		CreatedBy: ownerP.UserID, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	// The delivery through the outbox: what counts for the shared "github" circuit.
	deliver := func() int {
		t.Helper()
		integ.GitHub.API.(interface{ ForgetRepositories() }).ForgetRepositories()
		if err := module.Service.SyncRepositories(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := msg.Outbox.Poll(ctx); err != nil {
			t.Fatal(err)
		}
		return msg.Outbox.Health().Status("github").ConsecutiveFailures
	}
	mux := http.NewServeMux()
	module.HTTP.Register(mux)
	shown := func() shownInstallation {
		t.Helper()
		req := httptest.NewRequestWithContext(auth.WithPrincipal(ctx, ownerP), http.MethodGet, "/api/ghrunners/r1", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var v struct {
			Suspended *bool  `json:"installationSuspended"`
			Refusal   string `json:"installationRefusal"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != http.StatusOK || v.Suspended == nil {
			t.Fatalf("%d %s %v", rec.Code, rec.Body, err)
		}
		return shownInstallation{Suspended: *v.Suspended, Refusal: v.Refusal}
	}
	unchanged := func() {
		t.Helper()
		got, err := store.Repository(ctx, 5)
		if err != nil || got.Gone || got.InstallationID != 7 {
			t.Fatalf("the suspended installation's repository: %+v %v", got, err)
		}
		r, err := store.Runner(ctx, "r1")
		if err != nil || r.Desired != ghrunners.DesiredEnabled || r.Registration != ghrunners.RegistrationRegistered || r.Repo.Gone {
			t.Fatalf("its runner: %+v %v", r, err)
		}
	}
	picker := func() pickerView {
		t.Helper()
		req := httptest.NewRequestWithContext(auth.WithPrincipal(ctx, ownerP), http.MethodGet, "/api/github/repositories", nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		var v pickerView
		if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %s %v", rec.Code, rec.Body, err)
		}
		return v
	}
	dead := func() []messaging.DeadMessage {
		t.Helper()
		out, err := msg.Outbox.Dead(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	return twoAccountsSync{store: store, sync: sync, deliver: deliver, shown: shown, unchanged: unchanged, picker: picker, dead: dead}
}

// KIN-621: an installation GitHub refuses with a lasting 403 is left out like a suspended one, and the person is told
// why. A rate limit, also a 403, still fails the sync with its waiting time.
func TestSyncPastARefusedInstallation(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		refusal ghRefusal
		want    string
	}{
		"IP allow list": {ghRefusal{status: http.StatusForbidden, message: "Although you appear to have the correct " +
			"authorization credentials, the `acme` organization has an IP allow list enabled, and your IP address is not " +
			"permitted to access this resource."}, "ip_allow_list"},
		"permissions not accepted": {ghRefusal{atToken: true, status: http.StatusUnprocessableEntity,
			message: "The permissions requested are not granted to this installation."}, "permission_missing"},
		"blocked account": {ghRefusal{atToken: true, status: http.StatusForbidden, message: "This account is blocked"}, "forbidden"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			gh := &twoAccounts{betaName: "beta/app", ttl: time.Second} // every sync asks for a token
			h := newTwoAccountsSync(t, gh)

			gh.set(func(g *twoAccounts) { g.refusal, g.betaName = &c.refusal, "beta/renamed" })
			if err := h.sync(); err != nil {
				t.Fatalf("one refused installation stopped the sync: %v", err)
			}
			h.unchanged()
			if got, err := h.store.Repository(ctx, 6); err != nil || got.FullName != "beta/renamed" {
				t.Fatalf("the other installation was not synced: %+v %v", got, err)
			}
			if failures, shown := h.deliver(), h.shown(); failures != 0 || shown != (shownInstallation{Refusal: c.want}) {
				t.Fatalf("%d failures, the runner shows %+v", failures, shown)
			}

			gh.set(func(g *twoAccounts) { g.outage = true })
			if err := h.sync(); err == nil || h.deliver() == 0 {
				t.Fatalf("an outage beside a refused installation is no success: %v", err)
			}
			h.unchanged()

			gh.set(func(g *twoAccounts) { g.outage, g.refusal = false, nil })
			if err := h.sync(); err != nil {
				t.Fatal(err)
			}
			h.unchanged()
			if shown := h.shown(); shown != (shownInstallation{}) {
				t.Fatalf("still shown as %+v", shown)
			}
		})
	}

	t.Run("nothing can be read", func(t *testing.T) {
		t.Parallel()
		gh := &twoAccounts{betaName: "beta/app", ttl: time.Second}
		h := newTwoAccountsSync(t, gh)
		gh.set(func(g *twoAccounts) {
			g.refusal = &ghRefusal{atToken: true, everyone: true, status: http.StatusForbidden, message: "This account is blocked"}
		})
		err := h.sync()
		if !errors.Is(err, ghrunnersapp.ErrGitHubNothingRead) || !messaging.IsPermanent(err) || !strings.Contains(err.Error(), "Acme (forbidden)") {
			t.Fatalf("a sync that read nothing: %v", err)
		}
		h.unchanged()
		v := h.picker()
		if fmt.Sprint(v.Installations) != "[{Acme forbidden} {beta forbidden}]" || fmt.Sprint(v.Repositories) != "[{5 forbidden} {6 forbidden}]" {
			t.Fatalf("the deploy form is told %+v", v)
		}
		if failures := h.deliver(); failures != 0 || len(h.dead()) != 1 {
			t.Fatalf("%d failures towards the circuit, dead %+v", failures, h.dead())
		}
		// KIN-630: the periodic sync keeps failing: still one record; a different cause is a second one.
		h.deliver()
		h.deliver()
		if d := h.dead(); len(d) != 1 || d[0].Attempts != 3 {
			t.Fatalf("the same refusal again: %+v", d)
		}
		gh.set(func(g *twoAccounts) {
			g.refusal.message = "The permissions requested are not granted to this installation."
		})
		gh.set(func(g *twoAccounts) { g.refusal.status = http.StatusUnprocessableEntity })
		h.deliver()
		if d := h.dead(); len(d) != 2 {
			t.Fatalf("another refusal: %+v", d)
		}
		gh.set(func(g *twoAccounts) { g.refusal = nil })
		if h.deliver(); len(h.dead()) != 0 {
			t.Fatalf("a sync that works leaves dead letters: %+v", h.dead())
		}
		if err := h.sync(); err != nil {
			t.Fatal(err)
		}
		if v := h.picker(); len(v.Installations) != 0 || fmt.Sprint(v.Repositories) != "[{5 } {6 }]" {
			t.Fatalf("after the refusal: %+v", v)
		}
	})

	for name, refusal := range map[string]ghRefusal{
		"a 403 not from GitHub": {status: http.StatusForbidden, bare: true},
		"abuse detection":       {atToken: true, status: http.StatusForbidden, message: "You have triggered an abuse detection mechanism."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			gh := &twoAccounts{betaName: "beta/app", ttl: time.Second}
			h := newTwoAccountsSync(t, gh)
			gh.set(func(g *twoAccounts) { g.refusal = &refusal })
			want := ghrunnersapp.ErrGitHubUnavailable
			if !refusal.bare {
				want = ghrunnersapp.ErrGitHubRateLimited
			}
			if err := h.sync(); !errors.Is(err, want) {
				t.Fatalf("%v", err)
			}
			h.unchanged()
			if shown := h.shown(); shown != (shownInstallation{}) || h.deliver() == 0 {
				t.Fatalf("shown as %+v, or not counted for the circuit", shown)
			}
		})
	}

	t.Run("rate limit", func(t *testing.T) {
		t.Parallel()
		gh := &twoAccounts{betaName: "beta/app"}
		h := newTwoAccountsSync(t, gh)
		gh.set(func(g *twoAccounts) {
			g.refusal = &ghRefusal{status: http.StatusForbidden, message: "You have exceeded a secondary rate limit.", retryAfter: "3600"}
		})
		err := h.sync()
		if !errors.Is(err, ghrunnersapp.ErrGitHubRateLimited) || !strings.Contains(err.Error(), "retry in ") {
			t.Fatalf("a rate limit: %v", err)
		}
		h.unchanged()
		if shown := h.shown(); shown != (shownInstallation{}) {
			t.Fatalf("shown as %+v", shown)
		}
		if h.deliver() == 0 {
			t.Fatal("a rate limit does not count for the circuit")
		}
	})
}

// KIN-619: a suspended installation is skipped, its repositories and runners stay, the others sync, and it all
// comes back by itself. A real outage still fails the sync.
func TestSyncPastASuspendedInstallation(t *testing.T) {
	t.Parallel()
	for name, stale := range map[string]bool{"listed as suspended": false, "suspended during the sync": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			gh := &twoAccounts{stale: stale, betaName: "beta/app"}
			h := newTwoAccountsSync(t, gh)
			store, sync, deliver, unchanged := h.store, h.sync, h.deliver, h.unchanged
			shownSuspended := func() bool { return h.shown().Suspended }

			gh.set(func(g *twoAccounts) { g.suspended, g.betaName = true, "beta/renamed" })
			if err := sync(); err != nil {
				t.Fatalf("one suspended installation stopped the sync: %v", err)
			}
			unchanged()
			if got, err := store.Repository(ctx, 6); err != nil || got.FullName != "beta/renamed" {
				t.Fatalf("the other installation was not synced: %+v %v", got, err)
			}
			if failures := deliver(); failures != 0 || !shownSuspended() {
				t.Fatalf("suspension counted as %d failures, or the runner does not show it", failures)
			}

			gh.set(func(g *twoAccounts) { g.outage = true })
			if err := sync(); err == nil {
				t.Fatal("an outage beside a suspended installation is no success")
			}
			if deliver() == 0 {
				t.Fatal("an outage does not count for the circuit")
			}
			unchanged()

			gh.set(func(g *twoAccounts) { g.outage, g.suspended, g.betaName = false, false, "beta/again" })
			if err := sync(); err != nil {
				t.Fatal(err)
			}
			unchanged()
			if shownSuspended() {
				t.Fatal("still shown as suspended")
			}
			if got, err := store.Repository(ctx, 6); err != nil || got.FullName != "beta/again" {
				t.Fatalf("after the suspension: %+v %v", got, err)
			}
		})
	}
}

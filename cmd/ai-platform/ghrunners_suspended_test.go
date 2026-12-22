package main

import (
	"encoding/json"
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
			time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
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

// KIN-619: a suspended installation is skipped, its repositories and runners stay, the others sync, and it all
// comes back by itself. A real outage still fails the sync.
func TestSyncPastASuspendedInstallation(t *testing.T) {
	t.Parallel()
	for name, stale := range map[string]bool{"listed as suspended": false, "suspended during the sync": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := t.Context()
			inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: newDataDir(t)})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = inst.Close() })
			addOwner(t, inst)
			gh := &twoAccounts{stale: stale, betaName: "beta/app"}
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
			shownSuspended := func() bool {
				t.Helper()
				req := httptest.NewRequestWithContext(auth.WithPrincipal(ctx, ownerP), http.MethodGet, "/api/ghrunners/r1", nil)
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, req)
				var v struct {
					InstallationSuspended *bool `json:"installationSuspended"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != http.StatusOK || v.InstallationSuspended == nil {
					t.Fatalf("%d %s %v", rec.Code, rec.Body, err)
				}
				return *v.InstallationSuspended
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

package main

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	ghrunnersdb "github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/sqlite"
	ghrunnersapp "github.com/tr1gl1de/kindevai/internal/ghrunners/app"
	ghrunners "github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	integrationsdb "github.com/tr1gl1de/kindevai/internal/integrations/adapters/sqlite"
	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	runnersgw "github.com/tr1gl1de/kindevai/internal/runners/adapters/gateway"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
)

// twoApps is GitHub with the Apps 42 and 43, neither installed anywhere.
func twoApps(w http.ResponseWriter, r *http.Request) {
	var claims struct {
		Iss string `json:"iss"`
	}
	if parts := strings.Split(r.Header.Get("Authorization"), "."); len(parts) == 3 {
		b, _ := base64.RawURLEncoding.DecodeString(parts[1])
		_ = json.Unmarshal(b, &claims)
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/app":
		_, _ = fmt.Fprintf(w, `{"slug":"app-%s"}`, claims.Iss)
	case "/app/installations":
		_, _ = w.Write([]byte(`[]`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// addOwner stores the account that credentials name as their author.
func addOwner(t *testing.T, inst *bootstrap.Installation) {
	t.Helper()
	if _, err := inst.DB.ExecContext(t.Context(), `INSERT INTO users(id, login, password_hash, platform_role, created_at)
		VALUES (?, 'candidate-owner', 'h', 'owner', '2026-12-10T12:00:00Z')`, ownerP.UserID); err != nil {
		t.Fatal(err)
	}
}

// KIN-613: the repositories GitHub Actions runners serve count as losses, and follow the App that takes over.
func TestAnotherAppMindsTheGitHubRunners(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	inst, err := bootstrap.Run(ctx, bootstrap.Options{DataDir: newDataDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	addOwner(t, inst)
	srv := httptest.NewServer(http.HandlerFunc(twoApps))
	t.Cleanup(srv.Close)
	logger := slog.New(slog.DiscardHandler)
	msg, audit := newMessaging(inst, logger), newAudit(inst, logger)
	integ := newIntegrations(inst, msg, audit, srv.URL, logger)
	wireGHRunners(inst, msg, audit, integ, runnersapp.NewHub(), nil, &runnersgw.Handler{}, nil, logger)

	if _, err := inst.DB.ExecContext(ctx, `INSERT INTO runners(id, public_key, fingerprint, hostname, os, arch, status,
		enrollment_token_id, enrolled_at, approved_at) VALUES ('n1', ?, 'f', 'box', 'linux', 'amd64', 'approved', 't', '2026-12-10T12:00:00Z',
		'2026-12-10T12:00:00Z')`, []byte(strings.Repeat("k", 32))); err != nil {
		t.Fatal(err)
	}
	store := ghrunnersdb.New(inst.DB)
	repo := ghrunners.Repository{ID: 5, InstallationID: 7, FullName: "acme/ci", Private: true, SyncedAt: time.Now()}
	if err := store.SaveNode(ctx, ghrunners.Node{ID: "n1"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveRepository(ctx, repo); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateRunner(ctx, ghrunners.Runner{ID: "r1", NodeID: "n1", Repo: repo, Name: "kdv-r1", Desired: ghrunners.DesiredEnabled,
		Spec: ghrunners.Spec{Labels: []string{"x"}, Image: ghrunnersapp.DefaultImage, DockerMode: ghrunners.ModeDind,
			Resources: ghrunners.Resources{CPUMillis: 1000, MemoryBytes: 1 << 30, CPUWeight: 100}, Priority: 50, DrainTimeoutSec: 60},
		Registration: ghrunners.RegistrationRegistered, GitHubRunnerID: 55, CreatedBy: ownerP.UserID, CreatedAt: time.Now(), UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	enter := func(id string) {
		t.Helper()
		if _, err := integ.GitHub.ConfigureGitHub(ctx, ownerP, integrationsapp.GitHubInput{AppID: id, PrivateKey: rsaKeyPEM(t), WebhookSecret: acceptHookToken}); err != nil {
			t.Fatal(err)
		}
	}
	poll := func() {
		t.Helper()
		if _, err := msg.Outbox.Poll(ctx); err != nil {
			t.Fatal(err)
		}
	}
	enter("42")
	if err := store.SaveRepository(ctx, repo); err != nil { // the first sync of 42
		t.Fatal(err)
	}
	enter("43")
	poll()
	v, err := integ.GitHub.GitHub(ctx, ownerP)
	if err != nil || v.App.AppID != 42 || v.Candidate == nil || len(v.Candidate.Losing) != 1 || v.Candidate.Losing[0].FullName != "acme/ci" {
		t.Fatalf("the runners' repository is not named: %+v %v", v, err)
	}
	if _, err := integ.GitHub.UseGitHubCandidate(ctx, ownerP, 43, []integrations.AcceptedLoss{{FullName: "acme/ci", Reason: integrations.LossNotInstalled}}); err != nil {
		t.Fatal(err)
	}
	poll()
	if v, err := integ.GitHub.GitHub(ctx, ownerP); err != nil || v.App.AppID != 43 {
		t.Fatalf("%+v %v", v, err)
	}
	if got, err := store.Repository(ctx, 5); err != nil || got.InstallationID != 0 {
		t.Fatalf("the runners keep installation %d of the replaced App: %v", got.InstallationID, err)
	}
}

// The test of a new App asks about every repository: the dispatcher gives it the time the Owner was told.
func TestTheTestOfANewAppHasItsTime(t *testing.T) {
	t.Parallel()
	inst, err := bootstrap.Run(t.Context(), bootstrap.Options{DataDir: newDataDir(t)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = inst.Close() })
	msg := newMessaging(inst, slog.New(slog.DiscardHandler))
	var had time.Duration
	msg.Outbox.Handle(integrationsapp.TopicGitHubCandidateCheck, func(ctx context.Context, _ messaging.Delivery) error {
		at, _ := ctx.Deadline()
		had = time.Until(at)
		return nil
	})
	if err := msg.Outbox.Enqueue(t.Context(), messaging.Message{Adapter: integrationsapp.AdapterGitHubCandidate,
		Topic: integrationsapp.TopicGitHubCandidateCheck, Key: "k", Payload: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := msg.Outbox.Poll(t.Context()); err != nil || had < integrations.CheckTimeout {
		t.Fatalf("the test has %v: %v", had, err)
	}
}

// The served platform deletes the key of a new App whose time is over, although no message and no page asks for it.
func TestServedPlatformDeletesAnExpiredKey(t *testing.T) {
	t.Parallel()
	dir := newDataDir(t)
	inst, err := bootstrap.Run(t.Context(), bootstrap.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	addOwner(t, inst)
	logger := slog.New(slog.DiscardHandler)
	integ := newIntegrations(inst, newMessaging(inst, logger), newAudit(inst, logger), "", logger)
	store := integrationsdb.New(inst.DB)
	long := time.Now().Add(-integrations.CandidateWait - time.Hour)
	c := integrations.GitHubCandidate{App: integrations.NewGitHubApp(43, long)}
	c.App.Check = integrations.Check{Status: integrations.CheckOK, ID: "c1", CheckedAt: &long}
	c.Wait(long)
	key, err := integrations.NewPrivateKey(rsaKeyPEM(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(store.SaveGitHubApp(t.Context(), integrations.NewGitHubApp(42, long)), store.SaveGitHubCandidate(t.Context(), c),
		integ.Service.Vault.Put(t.Context(), integrations.SecretGitHubCandidateKey, key, ownerP.UserID), inst.Close()); err != nil {
		t.Fatal(err)
	}
	_, stop := startServe(t, dir)
	defer stop()
	d, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db", "platform.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for deadline := time.Now().Add(e2eWait); ; time.Sleep(20 * time.Millisecond) {
		var left int
		if err := d.QueryRowContext(t.Context(), "SELECT COUNT(*) FROM integration_secrets WHERE name = ?", string(integrations.SecretGitHubCandidateKey)).Scan(&left); err != nil {
			t.Fatal(err)
		}
		if left == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the expired key is still stored")
		}
	}
}

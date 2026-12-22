package app_test

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

var testKeyPEM = sync.OnceValue(func() string {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
})

const hookSecret = "whsec-0123456789abcdef"

// githubAPI is a fake app.GitHubAPI.
type githubAPI struct {
	mu     sync.Mutex
	check  domain.CheckResult
	read   domain.SyncResult
	calls  []string
	prBody string // of the last OpenPullRequest
	tokens int
	runs   []domain.CheckRun   // KIN-37: check runs of any commit
	status domain.CommitStatus // KIN-436: the combined commit status of any commit
	// KIN-436: an App installed before it asked for "statuses: read" gets no token for them.
	statusTokenErr error
	pr             domain.PullRequestState // KIN-37: the pull request read before a merge
	// KIN-301: the answer to a merge, and what the pull request looks like after it.
	mergeErr     error
	prAfterMerge domain.PullRequestState
	workflows    string // KIN-291: the branch that holds workflow files
	// KIN-280
	installations []domain.Installation
	installErr    error
	reaches       map[string]int64 // KIN-613: "owner/name" → the installation of the App under test
	reachErr      error
	checked       []app.AppCredentials
	checkTimeout  time.Duration // the time the last CheckApp had, by its context
	tokenOf       []int64       // App ID and installation of the last token
	forgotten     int
	conv          domain.AppConversion
	convErr       error
	made          domain.BranchCreation
	during        func()            // runs while a conversion is "on the wire"
	contains      map[string]bool   // KIN-477: "owner/name@branch:sha" on the branch
	messages      map[string]string // KIN-477: "owner/name:sha" → commit message
}

func (g *githubAPI) CommitMessage(_ context.Context, _ domain.Secret, owner, name, sha string) (string, bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	m, ok := g.messages[owner+"/"+name+":"+sha]
	return m, ok, nil
}

func (g *githubAPI) ContainsCommit(_ context.Context, tok domain.Secret, owner, name, branch, sha string) (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, "contains "+owner+"/"+name+"@"+branch+":"+sha+" "+tok.Reveal())
	return g.contains[owner+"/"+name+"@"+branch+":"+sha], nil
}

func (g *githubAPI) Installations(context.Context, app.AppCredentials) ([]domain.Installation, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.installations, g.installErr
}

func (g *githubAPI) RepositoryInstallation(_ context.Context, _ app.AppCredentials, owner, name string) (int64, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.reachErr != nil {
		return 0, g.reachErr
	}
	if id := g.reaches[owner+"/"+name]; id != 0 {
		return id, nil
	}
	return 0, domain.ErrNotInstalled
}

func (g *githubAPI) ForgetRepositories() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.forgotten++
}

func (g *githubAPI) ConvertManifest(_ context.Context, code domain.Secret) (domain.AppConversion, error) {
	if g.during != nil {
		g.during()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, "convert "+code.Reveal())
	return g.conv, g.convErr
}

func (g *githubAPI) CheckApp(ctx context.Context, c app.AppCredentials) domain.CheckResult {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, "check")
	g.checked = append(g.checked, c)
	if at, ok := ctx.Deadline(); ok {
		g.checkTimeout = time.Until(at)
	}
	if c.PrivateKey.IsZero() {
		return domain.CheckResult{Code: "no key"}
	}
	return g.check
}

func (g *githubAPI) ReadRepository(_ context.Context, _ app.AppCredentials, owner, name, branch string) domain.SyncResult {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, "read "+owner+"/"+name+" "+branch)
	return g.read
}

func (g *githubAPI) CreateBranch(_ context.Context, _ domain.Secret, owner, name, branch string) domain.BranchCreation {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, "create "+owner+"/"+name+" "+branch)
	return g.made
}

func (g *githubAPI) InstallationToken(_ context.Context, c app.AppCredentials, inst int64, repo string) (domain.Secret, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tokens++
	g.tokenOf = []int64{c.AppID, inst}
	g.calls = append(g.calls, "token "+repo)
	return domain.NewSecret("ghs_token-for-" + repo)
}

func (g *githubAPI) StatusToken(_ context.Context, _ app.AppCredentials, _ int64, repo string) (domain.Secret, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, "status token "+repo)
	if g.statusTokenErr != nil {
		return domain.Secret{}, g.statusTokenErr
	}
	return domain.NewSecret("ghs_statuses-for-" + repo)
}

func (g *githubAPI) ReadToken(_ context.Context, _ app.AppCredentials, _ int64, repo string) (domain.Secret, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, "read token "+repo)
	return domain.NewSecret("ghs_read-only-for-" + repo)
}

// inbox is a fake app.Inbox deduplicating by delivery id.
type inbox struct {
	mu     sync.Mutex
	events []messaging.InboundEvent
}

func (in *inbox) Receive(_ context.Context, e messaging.InboundEvent) (bool, error) {
	in.mu.Lock()
	defer in.mu.Unlock()
	for _, o := range in.events {
		if o.Source == e.Source && o.DeliveryID == e.DeliveryID {
			return false, nil
		}
	}
	in.events = append(in.events, e)
	return true, nil
}

type ghEnv struct {
	*env
	gh   *app.GitHubService
	api  *githubAPI
	in   *inbox
	seen []string
}

func newGitHubEnv(t *testing.T) *ghEnv {
	t.Helper()
	e := &ghEnv{env: newEnv(t), api: &githubAPI{}, in: &inbox{}}
	e.gh = &app.GitHubService{
		Vault: e.svc.Vault, Store: e.store, Projects: projects{}, Tx: tx{}, Audit: e.audit, Outbox: e.out,
		Inbox: e.in, API: e.api, Now: e.svc.Now, NewID: e.svc.NewID, Logger: e.svc.Logger,
		Handlers: []app.GitHubEventHandler{func(_ context.Context, r domain.Repository, ev domain.GitHubEvent) error {
			e.seen = append(e.seen, r.ProjectID+" "+ev.Event+" "+ev.Repository)
			return nil
		}},
	}
	e.svc.RepositoryAdded = e.gh.RepositoryAdded
	return e
}

func (e *ghEnv) configure(t *testing.T) {
	t.Helper()
	if _, err := e.gh.ConfigureGitHub(t.Context(), owner, app.GitHubInput{AppID: "42", PrivateKey: testKeyPEM(), WebhookSecret: hookSecret}); err != nil {
		t.Fatal(err)
	}
}

func (e *ghEnv) addRepo(t *testing.T, project, ownerName, name string) domain.Repository {
	t.Helper()
	r, err := e.svc.AddRepository(t.Context(), owner, project, app.RepositoryInput{Owner: ownerName, Name: name})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (e *ghEnv) deliver(t *testing.T, topic string) {
	t.Helper()
	e.out.mu.Lock()
	msgs := slices.Clone(e.out.msgs)
	e.out.mu.Unlock()
	for _, m := range msgs {
		if m.Topic != topic {
			continue
		}
		var err error
		switch topic {
		case app.TopicGitHubCheck:
			err = e.gh.HandleGitHubCheck(t.Context(), messaging.Delivery{Topic: topic, Key: m.Key, Payload: m.Payload})
		case app.TopicRepositorySync:
			err = e.gh.HandleRepositorySync(t.Context(), messaging.Delivery{Topic: topic, Key: m.Key, Payload: m.Payload})
		case app.TopicBranchCreate:
			err = e.gh.HandleBranchCreate(t.Context(), messaging.Delivery{Topic: topic, Key: m.Key, Payload: m.Payload})
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestConfigureGitHubStoresCredentialsEncryptedAndWriteOnly(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	ctx := t.Context()
	if _, err := e.gh.ConfigureGitHub(ctx, bob, app.GitHubInput{AppID: "42"}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-owner: %v", err)
	}
	for name, in := range map[string]app.GitHubInput{
		"no key":    {AppID: "42", WebhookSecret: hookSecret},
		"no secret": {AppID: "42", PrivateKey: testKeyPEM()},
		"bad key":   {AppID: "42", PrivateKey: "nope", WebhookSecret: hookSecret},
		"bad id":    {AppID: "x", PrivateKey: testKeyPEM(), WebhookSecret: hookSecret},
	} {
		var ve *domain.ValidationError
		if _, err := e.gh.ConfigureGitHub(ctx, owner, in); !errors.As(err, &ve) {
			t.Errorf("%s: %v", name, err)
		}
	}
	v, err := e.gh.ConfigureGitHub(ctx, owner, app.GitHubInput{AppID: "42", PrivateKey: testKeyPEM(), WebhookSecret: hookSecret})
	if err != nil {
		t.Fatal(err)
	}
	if v.App.AppID != 42 || !v.PrivateKey.Set || !v.WebhookSecret.Set {
		t.Fatalf("view: %+v", v)
	}
	for name, st := range e.store.secrets {
		if strings.Contains(string(st.ciphertext), "PRIVATE KEY") || strings.Contains(string(st.ciphertext), hookSecret) {
			t.Fatalf("%s stored in plaintext", name)
		}
	}
	if got, err := e.svc.Vault.Credential(ctx, domain.SecretGitHubWebhookSecret); err != nil || got.Reveal() != hookSecret {
		t.Fatalf("webhook secret round trip: %v", err)
	}
	for what, out := range map[string]string{"audit": e.audit.dump(), "logs": e.logs.String()} {
		if strings.Contains(out, "PRIVATE KEY") || strings.Contains(out, hookSecret) {
			t.Fatalf("%s leaks a credential: %s", what, out)
		}
	}
	// Another App needs its own key; the stored secrets are kept when fields are empty.
	var ve *domain.ValidationError
	if _, err := e.gh.ConfigureGitHub(ctx, owner, app.GitHubInput{AppID: "43"}); !errors.As(err, &ve) || ve.Code != "key_required_for_app" {
		t.Fatalf("new app id without key: %v", err)
	}
	if v, err := e.gh.ConfigureGitHub(ctx, owner, app.GitHubInput{AppID: "42"}); err != nil || !v.WebhookSecret.Set {
		t.Fatalf("keep credentials: %+v %v", v, err)
	}
	if err := e.gh.DisconnectGitHub(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if v, err := e.gh.GitHub(ctx, owner); err != nil || v != nil || len(e.store.secrets) != 0 {
		t.Fatalf("after disconnect: %+v %v %d", v, err, len(e.store.secrets))
	}
	if !slices.Contains(e.audit.kinds(), app.KindGitHubDisconnected) {
		t.Fatal("disconnect not audited")
	}
}

func TestCheckGitHubRunsThroughOutbox(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	if _, err := e.gh.CheckGitHub(t.Context(), owner); !errors.Is(err, domain.ErrNotConfigured) {
		t.Fatalf("unconfigured: %v", err)
	}
	e.configure(t)
	e.api.check = domain.CheckResult{OK: true, Detail: "kindev-bot"}
	v, err := e.gh.CheckGitHub(t.Context(), owner)
	if err != nil || v.App.Check.Status != domain.CheckPending || len(e.api.calls) != 0 {
		t.Fatalf("check must only be enqueued: %+v %v %v", v.App.Check, err, e.api.calls)
	}
	e.deliver(t, app.TopicGitHubCheck)
	v2, _ := e.gh.GitHub(t.Context(), owner)
	if v2.App.Check.Status != domain.CheckOK || v2.App.Check.Detail != "kindev-bot" {
		t.Fatalf("after delivery: %+v", v2.App.Check)
	}
	e.deliver(t, app.TopicGitHubCheck) // redelivery of a finished check is a no-op
	if n := len(e.api.calls); n != 1 {
		t.Fatalf("API calls = %d", n)
	}
}

// KIN-282: whether a newly chosen integration branch exists is read at once; other changes read nothing.
func TestChangedIntegrationBranchIsReadFromGitHub(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	e.configure(t)
	r := e.addRepo(t, "p1", "acme", "api")
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7}}
	e.deliver(t, app.TopicRepositorySync)
	cmd := "make test"
	got, err := e.svc.UpdateRepository(t.Context(), owner, "p1", r.ID, app.RepositoryChange{IntegrationBranch: "dev", TestCommand: &cmd})
	if err != nil || got.GitHub.Sync.Status != domain.CheckOK {
		t.Fatalf("same branch: %+v %v", got.GitHub, err)
	}
	if got, err = e.svc.UpdateRepository(t.Context(), owner, "p1", r.ID, app.RepositoryChange{IntegrationBranch: "develop"}); err != nil || got.GitHub.Sync.Status != domain.CheckPending {
		t.Fatalf("new branch: %+v %v", got.GitHub, err)
	}
	e.deliver(t, app.TopicRepositorySync)
	if last := e.api.calls[len(e.api.calls)-1]; last != "read acme/api develop" {
		t.Fatalf("last read: %q", last)
	}
}

func TestRepositoryReadFromGitHub(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	before := e.addRepo(t, "p1", "acme", "early") // before the App: nothing to read yet
	if before.GitHub.Sync.Status != domain.CheckNone {
		t.Fatalf("repository added before the app: %+v", before.GitHub)
	}
	e.configure(t) // configuring the App reads every registered repository
	r := e.addRepo(t, "p1", "acme", "api")
	if r.GitHub.Sync.Status != domain.CheckPending {
		t.Fatalf("new repository not read: %+v", r.GitHub)
	}
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7,
		DefaultBranch: "main", BranchMissing: true, Branches: []domain.BranchProtection{{Branch: "main", Exists: true}, {Branch: "master"}}}}
	e.deliver(t, app.TopicRepositorySync)
	pi, err := e.svc.ProjectIntegrations(t.Context(), owner, "p1")
	if err != nil {
		t.Fatal(err)
	}
	for _, got := range pi.Repositories {
		if got.GitHub.InstallationID != 7 || !got.GitHub.BranchMissing || got.GitHub.DefaultBranch != "main" || got.GitHub.Protection != domain.ProtectionUnprotected ||
			!slices.Equal(got.GitHub.Unprotected, []string{"main"}) {
			t.Fatalf("%s: %+v", got.FullName(), got.GitHub)
		}
	}
	if !slices.Contains(e.audit.kinds(), app.KindRepositorySynced) {
		t.Fatal("read not audited")
	}
	// The Owner reads it again; another project cannot reach the repository.
	if _, err := e.gh.SyncRepository(t.Context(), owner, "p2", r.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross-project sync: %v", err)
	}
	if _, err := e.gh.SyncRepository(t.Context(), bob, "p1", r.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("non-owner sync: %v", err)
	}
	if got, err := e.gh.SyncRepository(t.Context(), owner, "p1", r.ID); err != nil || got.GitHub.Sync.Status != domain.CheckPending {
		t.Fatalf("sync: %+v %v", got.GitHub, err)
	}
}

func signBody(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return "sha256=" + hex.EncodeToString(m.Sum(nil))
}

func TestReceiveWebhook(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	ctx := t.Context()
	body := []byte(`{"ref":"refs/heads/feature/x","after":"abc","repository":{"full_name":"Acme/API"},"installation":{"id":7},"pusher":{"name":"x"}}`)
	d := app.WebhookDelivery{ID: "d-1", Event: "push", Signature: signBody(hookSecret, body), Body: body}
	if _, err := e.gh.ReceiveWebhook(ctx, d); !errors.Is(err, domain.ErrNotConfigured) {
		t.Fatalf("without secret: %v", err)
	}
	e.configure(t)
	for name, bad := range map[string]app.WebhookDelivery{
		"no signature":  {ID: "d-1", Event: "push", Body: body},
		"wrong secret":  {ID: "d-1", Event: "push", Signature: signBody("another-secret-123", body), Body: body},
		"tampered body": {ID: "d-1", Event: "push", Signature: d.Signature, Body: append(slices.Clone(body), ' ')},
	} {
		if _, err := e.gh.ReceiveWebhook(ctx, bad); !errors.Is(err, domain.ErrBadSignature) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if out, err := e.gh.ReceiveWebhook(ctx, d); err != nil || out != app.WebhookIgnored {
		t.Fatalf("unregistered repository: %s %v", out, err)
	}
	r := e.addRepo(t, "p1", "acme", "api")
	if out, err := e.gh.ReceiveWebhook(ctx, d); err != nil || out != app.WebhookAccepted {
		t.Fatalf("registered: %s %v", out, err)
	}
	if out, err := e.gh.ReceiveWebhook(ctx, d); err != nil || out != app.WebhookDuplicate {
		t.Fatalf("redelivery: %s %v", out, err)
	}
	// Once read from GitHub, the repository belongs to its installation: a delivery from another one is ignored.
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 8}}
	e.deliver(t, app.TopicRepositorySync)
	if out, err := e.gh.ReceiveWebhook(ctx, app.WebhookDelivery{ID: "d-9", Event: "push", Signature: d.Signature, Body: body}); err != nil || out != app.WebhookIgnored {
		t.Fatalf("other installation: %s %v", out, err)
	}
	issues := []byte(`{"action":"opened","repository":{"full_name":"acme/api"}}`)
	if out, err := e.gh.ReceiveWebhook(ctx, app.WebhookDelivery{ID: "d-2", Event: "issues", Signature: signBody(hookSecret, issues), Body: issues}); err != nil || out != app.WebhookIgnored {
		t.Fatalf("unsupported event: %s %v", out, err)
	}
	var ve *domain.ValidationError
	if _, err := e.gh.ReceiveWebhook(ctx, app.WebhookDelivery{Event: "push", Signature: d.Signature, Body: body}); !errors.As(err, &ve) {
		t.Fatalf("missing delivery id: %v", err)
	}
	if len(e.in.events) != 1 {
		t.Fatalf("inbox events = %d", len(e.in.events))
	}
	ev := e.in.events[0]
	if ev.Source != app.SourceGitHub || ev.DeliveryID != "d-1" || ev.Topic != app.TopicGitHubEvent || strings.Contains(string(ev.Payload), "pusher") {
		t.Fatalf("stored event: %+v %s", ev, ev.Payload)
	}

	// Processing hands the event to the handlers and records the delivery.
	if err := e.gh.HandleGitHubEvent(ctx, ev); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(e.seen, []string{"p1 push Acme/API"}) {
		t.Fatalf("handlers saw %v", e.seen)
	}
	v, _ := e.gh.GitHub(ctx, owner)
	if v.App.LastEvent != "push" || v.App.LastDeliveryAt == nil {
		t.Fatalf("delivery not recorded: %+v", v.App)
	}
	if err := e.svc.RemoveRepository(ctx, owner, "p1", r.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.gh.HandleGitHubEvent(ctx, ev); err != nil || len(e.seen) != 1 {
		t.Fatalf("event of a removed repository: %v %v", err, e.seen)
	}
	if err := e.gh.HandleGitHubEvent(ctx, messaging.InboundEvent{Payload: []byte(`{`)}); err == nil {
		t.Fatal("malformed event accepted")
	}
}

func TestPingNeedsNoRepository(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	e.configure(t)
	body := []byte(`{"zen":"Design for failure.","hook_id":1}`)
	out, err := e.gh.ReceiveWebhook(t.Context(), app.WebhookDelivery{ID: "p-1", Event: "ping", Signature: signBody(hookSecret, body), Body: body})
	if err != nil || out != app.WebhookAccepted {
		t.Fatalf("ping: %s %v", out, err)
	}
	if err := e.gh.HandleGitHubEvent(t.Context(), e.in.events[0]); err != nil || len(e.seen) != 0 {
		t.Fatalf("ping processing: %v %v", err, e.seen)
	}
}

func TestRepositoryTokenIsProjectScoped(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	e.configure(t)
	e.addRepo(t, "p1", "acme", "api")
	ctx := t.Context()
	if _, err := e.gh.RepositoryToken(ctx, "p1", "acme/api"); !errors.Is(err, domain.ErrInstallationUnknown) {
		t.Fatalf("before the read: %v", err)
	}
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7, DefaultBranch: "dev"}}
	e.deliver(t, app.TopicRepositorySync)
	// Cross-project: p2 never gets a token for p1's repository; unregistered repositories are unknown.
	for _, tc := range [][2]string{{"p2", "acme/api"}, {"p1", "acme/unknown"}, {"p1", "other/api"}} {
		if _, err := e.gh.RepositoryToken(ctx, tc[0], tc[1]); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%v: %v", tc, err)
		}
	}
	if e.api.tokens != 0 {
		t.Fatalf("tokens minted for refused requests: %d", e.api.tokens)
	}
	tok, err := e.gh.RepositoryToken(ctx, "p1", "ACME/api")
	if err != nil || tok.Reveal() != "ghs_token-for-api" {
		t.Fatalf("token: %v", err)
	}
	js, _ := json.Marshal(tok)
	if strings.Contains(string(js), "ghs_") {
		t.Fatal("token marshals in clear")
	}
}

// KIN-262: while the read that finds the installation is pending the App is not "not installed", which callers give
// up on; it is once the read says so, or when the read never finished within its timeout.
func TestInstallationIsUnknownOnlyWhileTheReadIsPending(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	token := func(e *ghEnv) error {
		_, err := e.gh.RepositoryToken(ctx, "p1", "acme/api")
		return err
	}
	t.Run("the read finds no installation", func(t *testing.T) {
		t.Parallel()
		e := newGitHubEnv(t)
		e.configure(t)
		e.addRepo(t, "p1", "acme", "api")
		if err := token(e); !errors.Is(err, domain.ErrInstallationUnknown) || errors.Is(err, domain.ErrNotInstalled) {
			t.Fatalf("pending read: %v", err)
		}
		e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{Code: "not_installed"}}
		e.deliver(t, app.TopicRepositorySync)
		if err := token(e); !errors.Is(err, domain.ErrNotInstalled) || errors.Is(err, domain.ErrInstallationUnknown) {
			t.Fatalf("after the read: %v", err)
		}
	})
	t.Run("the read times out", func(t *testing.T) {
		t.Parallel()
		e := newGitHubEnv(t)
		e.configure(t)
		e.addRepo(t, "p1", "acme", "api")
		e.now = e.now.Add(domain.CheckTimeout + time.Second)
		if err := token(e); !errors.Is(err, domain.ErrNotInstalled) {
			t.Fatalf("timed out read: %v", err)
		}
	})
}

// KIN-29: the runner's checkout source is the registered repository's integration branch plus a token for it
// alone; an uninstalled App still gives the branch (public repositories), other projects get nothing.
func TestCheckoutSource(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	e.configure(t)
	e.addRepo(t, "p1", "acme", "api")
	ctx := t.Context()
	src, err := e.gh.CheckoutSource(ctx, "p1", "acme/api")
	if err != nil || src.Branch != "dev" || !src.Token.IsZero() {
		t.Fatalf("not installed: %+v %v", src, err)
	}
	if _, err := e.gh.CheckoutSource(ctx, "p2", "acme/api"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("other project: %v", err)
	}
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7, DefaultBranch: "dev"}}
	e.deliver(t, app.TopicRepositorySync)
	src, err = e.gh.CheckoutSource(ctx, "p1", "acme/api")
	if err != nil || src.Branch != "dev" || src.Token.Reveal() != "ghs_token-for-api" {
		t.Fatalf("installed: %+v %v", src, err)
	}
}

// Review of KIN-438: the checkout source names the GitHub App's bot as a commit identity (the runner's fallback when
// its operator has none); without a known slug there is none.
func TestCheckoutSourceNamesTheAppsBot(t *testing.T) {
	t.Parallel()
	e := newGitHubEnv(t)
	e.configure(t)
	e.addRepo(t, "p1", "acme", "api")
	src, err := e.gh.CheckoutSource(t.Context(), "p1", "acme/api")
	if err != nil || src.BotName != "" || src.BotEmail != "" {
		t.Fatalf("without a slug: %+v %v", src, err)
	}
	e.store.mu.Lock()
	e.store.gh.Slug = "acme-dev"
	e.store.mu.Unlock()
	src, err = e.gh.CheckoutSource(t.Context(), "p1", "acme/api")
	if err != nil || src.BotName != "acme-dev[bot]" || src.BotEmail != "acme-dev[bot]@users.noreply.github.com" {
		t.Fatalf("with a slug: %+v %v", src, err)
	}
}

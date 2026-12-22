package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

const newHookSecret = "whsec-new-0123456789abcdef"

var full = map[string]string{"contents": "write", "pull_requests": "write", "checks": "read", "metadata": "read", "administration": "write"}

// workingApp is an environment whose App 42 GitHub accepted, with acme/api of p1 read through installation 7.
func workingApp(t *testing.T) *ghEnv {
	t.Helper()
	e := newGitHubEnv(t)
	e.configure(t)
	e.api.check = domain.CheckResult{OK: true, Detail: "old-app"}
	e.api.installations = []domain.Installation{{ID: 7, Account: "acme", Permissions: full}}
	if _, err := e.gh.CheckGitHub(t.Context(), owner); err != nil {
		t.Fatal(err)
	}
	e.deliver(t, app.TopicGitHubCheck)
	e.addRepo(t, "p1", "acme", "api")
	e.api.read = domain.SyncResult{CheckResult: domain.CheckResult{OK: true}, State: domain.RepoState{InstallationID: 7, DefaultBranch: "main"}}
	e.deliver(t, app.TopicRepositorySync)
	return e
}

func (e *ghEnv) enter(t *testing.T, appID, hook string) app.GitHubView {
	t.Helper()
	v, err := e.gh.ConfigureGitHub(t.Context(), owner, app.GitHubInput{AppID: appID, PrivateKey: testKeyPEM(), WebhookSecret: hook})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// testNew hands the last queued test of a candidate to its handler.
func (e *ghEnv) testNew(t *testing.T) {
	t.Helper()
	for _, m := range slices.Backward(e.out.msgs) {
		if m.Topic == app.TopicGitHubCandidateCheck {
			if m.Adapter != app.AdapterGitHubCandidate {
				t.Fatalf("adapter %q", m.Adapter)
			}
			if err := e.gh.HandleGitHubCandidateCheck(t.Context(), messaging.Delivery{Payload: m.Payload, Attempt: 1}); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatal("no test queued")
}

// accept has GitHub accept the App under test.
func (e *ghEnv) accept(t *testing.T) {
	t.Helper()
	e.api.check = domain.CheckResult{OK: true, Detail: "new-app"}
	e.testNew(t)
}

func (e *ghEnv) view(t *testing.T) *app.GitHubView {
	t.Helper()
	v, err := e.gh.GitHub(t.Context(), owner)
	if err != nil || v == nil {
		t.Fatalf("view: %+v %v", v, err)
	}
	return v
}

func (e *ghEnv) appInUse(t *testing.T, id int64, hook string) {
	t.Helper()
	c, err := e.gh.AppCredentials(t.Context())
	if err != nil || c.AppID != id || c.PrivateKey.IsZero() {
		t.Fatalf("App in use %d %v, want %d", c.AppID, err, id)
	}
	if got, err := e.gh.Vault.Credential(t.Context(), domain.SecretGitHubWebhookSecret); err != nil || got.Reveal() != hook {
		t.Fatalf("webhook secret in use: as expected %v, %v", got.Reveal() == hook, err)
	}
}

func (e *ghEnv) noCandidateSecrets(t *testing.T) {
	t.Helper()
	for _, n := range []domain.SecretName{domain.SecretGitHubCandidateKey, domain.SecretGitHubCandidateWebhookSecret} {
		if _, err := e.gh.Vault.Credential(t.Context(), n); !errors.Is(err, domain.ErrSecretNotSet) {
			t.Fatalf("%s was kept: %v", n, err)
		}
	}
}

func (e *ghEnv) noKeyLeak(t *testing.T) {
	t.Helper()
	view, _ := json.Marshal(e.view(t))
	msgs, _ := json.Marshal(e.out.msgs)
	for what, out := range map[string]string{"view": string(view), "audit": e.audit.dump(), "logs": e.logs.String(), "outbox": string(msgs)} {
		for _, secret := range []string{"PRIVATE KEY", hookSecret, newHookSecret} {
			if strings.Contains(out, secret) {
				t.Fatalf("%s leaks a credential", what)
			}
		}
	}
}

func (e *ghEnv) installation(t *testing.T) int64 {
	t.Helper()
	r, err := e.store.RepositoryByFullName(t.Context(), "acme/api")
	if err != nil {
		t.Fatal(err)
	}
	return r.GitHub.InstallationID
}

// AC 1 and 2: a wrong key (or App ID) leaves the working App alone, is deleted and says why. AC 3: it is write only.
func TestRefusedGitHubKeyLeavesTheWorkingApp(t *testing.T) {
	t.Parallel()
	for _, id := range []string{"42", "43"} {
		t.Run(id, func(t *testing.T) {
			t.Parallel()
			e := workingApp(t)
			calls := len(e.api.calls)
			v := e.enter(t, id, newHookSecret)
			if len(e.api.calls) != calls {
				t.Fatal("the use case called GitHub directly")
			}
			if v.App.AppID != 42 || v.App.Check.Status != domain.CheckOK || v.Candidate == nil || v.Candidate.State() != domain.CandidateTesting || !v.Candidate.WebhookSecret {
				t.Fatalf("view %+v %+v", v, v.Candidate)
			}
			e.appInUse(t, 42, hookSecret)
			queued := len(e.out.msgs) // the page asks for a test after each save: it waits for the one on its way
			if _, err := e.gh.CheckGitHub(t.Context(), owner); err != nil || len(e.out.msgs) != queued {
				t.Fatalf("a second test was queued: %v", err)
			}
			e.api.check = domain.CheckResult{Code: "unauthorized", Detail: "HTTP 401 Bearer ghs_0123456789012345678901234567890123456789"}
			e.testNew(t)
			e.appInUse(t, 42, hookSecret)
			if got := e.view(t); got.App.Check.Status != domain.CheckOK || got.Candidate == nil || got.Candidate.State() != domain.CandidateRefused ||
				got.Candidate.App.Check.Code != "unauthorized" || strings.Contains(got.Candidate.App.Check.Detail, "ghs_") {
				t.Fatalf("after the refusal: %+v", got.Candidate)
			}
			e.noCandidateSecrets(t)
			e.noKeyLeak(t)
			if e.installation(t) != 7 {
				t.Fatal("the repository lost its installation")
			}
			// Testing the App in use again puts the refusal away.
			if v, err := e.gh.CheckGitHub(t.Context(), owner); err != nil || v.Candidate != nil || v.App.Check.Status != domain.CheckPending {
				t.Fatalf("next test: %+v %v", v, err)
			}
		})
	}
}

func TestAcceptedGitHubKeyReplacesTheOldOne(t *testing.T) {
	t.Parallel()
	e := workingApp(t)
	refreshed, healthy := 0, &recovered{}
	e.gh.InstallationsRead = func(context.Context) error { refreshed++; return nil }
	e.gh.Health = healthy
	e.enter(t, "42", newHookSecret)
	forgotten := e.api.forgotten
	e.accept(t)
	e.appInUse(t, 42, newHookSecret)
	e.noCandidateSecrets(t)
	v := e.view(t)
	if v.Candidate != nil || v.App.Check.Status != domain.CheckOK || v.App.Slug != "new-app" || v.PrivateKey.UpdatedBy != owner.UserID {
		t.Fatalf("view %+v", v)
	}
	if refreshed != 1 || e.api.forgotten <= forgotten || !slices.Equal(healthy.ok, []string{app.AdapterGitHub}) {
		t.Fatalf("what belongs to the old key stays: refreshed %d, health %v", refreshed, healthy.ok)
	}
	if r, _ := e.store.RepositoryByFullName(t.Context(), "acme/api"); r.GitHub.Sync.Status != domain.CheckPending || r.GitHub.InstallationID != 7 {
		t.Fatalf("repository %+v", r.GitHub)
	}
	// The change is audited with the person's name, and what the system did with the request.
	requested := e.audit.entries[slices.Index(e.audit.kinds(), app.KindGitHubChangeRequested)]
	configured := e.audit.entries[len(e.audit.entries)-2]
	if requested.Actor.ID != owner.UserID || configured.Kind != app.KindGitHubConfigured || configured.Details["requestedBy"] != owner.UserID {
		t.Fatalf("audit %+v %+v", requested, configured)
	}
	e.noKeyLeak(t)
}

type recovered struct{ ok []string }

func (h *recovered) Success(adapter string) { h.ok = append(h.ok, adapter) }

// Another App that reaches everything takes over by itself, with its own installations at once.
func TestAnotherAppWithTheSameAccessTakesOver(t *testing.T) {
	t.Parallel()
	e := workingApp(t)
	e.enter(t, "43", "")
	e.api.installations = []domain.Installation{{ID: 70, Account: "acme", Permissions: full}}
	e.api.reaches = map[string]int64{"acme/api": 70}
	e.accept(t)
	e.appInUse(t, 43, hookSecret) // an empty field keeps the stored secret
	if e.view(t).Candidate != nil || e.installation(t) != 70 {
		t.Fatalf("installation %d", e.installation(t))
	}
	if tok, err := e.gh.RepositoryToken(t.Context(), "p1", "acme/api"); err != nil || tok.IsZero() {
		t.Fatalf("no token right after the switch: %v", err)
	}
}

// An App that would take repositories away waits and names them with the reason.
func TestAnAppThatLosesRepositoriesWaitsForTheOwner(t *testing.T) {
	t.Parallel()
	limited := map[string]string{"contents": "write", "checks": "read", "metadata": "read"}
	noAdmin := map[string]string{"contents": "write", "pull_requests": "write", "checks": "read", "metadata": "read"}
	for name, tc := range map[string]struct {
		installations []domain.Installation
		reachErr      error
		want          app.LosingRepository
	}{
		"not installed": {want: app.LosingRepository{Reason: domain.LossNotInstalled}},
		"suspended":     {installations: []domain.Installation{{ID: 70, Suspended: true, Permissions: full}}, want: app.LosingRepository{Reason: domain.LossSuspended}},
		"permission": {installations: []domain.Installation{{ID: 70, Permissions: limited}},
			want: app.LosingRepository{Reason: domain.LossPermission, Missing: []string{"pull_requests", "administration"}}},
		"runners":   {installations: []domain.Installation{{ID: 70, Permissions: noAdmin}}, want: app.LosingRepository{Reason: domain.LossRunners}},
		"renamed":   {installations: []domain.Installation{{ID: 70, Permissions: full}}, reachErr: domain.ErrGitHubRepositoryRenamed, want: app.LosingRepository{Reason: domain.LossUnchecked}},
		"forbidden": {installations: []domain.Installation{{ID: 70, Permissions: full}}, reachErr: domain.ErrGitHubForbidden, want: app.LosingRepository{Reason: domain.LossUnchecked}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := workingApp(t)
			e.gh.RunnerRepositories = func(context.Context) ([]domain.AppUse, error) {
				return []domain.AppUse{{FullName: "Acme/API", InstallationID: 7, Runners: true}}, nil
			}
			e.enter(t, "43", newHookSecret)
			e.api.installations, e.api.reachErr = tc.installations, tc.reachErr
			if len(tc.installations) > 0 {
				e.api.reaches = map[string]int64{"acme/api": 70}
			}
			e.accept(t)
			e.appInUse(t, 42, hookSecret)
			tc.want.FullName, tc.want.Project = "acme/api", "Alpha"
			c := e.view(t).Candidate
			if c == nil || c.State() != domain.CandidateWaiting || len(c.Losing) != 1 || c.Losing[0].Reason != tc.want.Reason ||
				c.Losing[0].FullName != tc.want.FullName || c.Losing[0].Project != tc.want.Project || !slices.Equal(c.Losing[0].Missing, tc.want.Missing) {
				t.Fatalf("%+v", c)
			}
			// Testing the App in use does not touch the one that waits.
			if v, err := e.gh.CheckGitHub(t.Context(), owner); err != nil || v.Candidate == nil || v.App.Check.Status != domain.CheckPending {
				t.Fatalf("%+v %v", v, err)
			}
			e.noKeyLeak(t)
		})
	}
}

// A repository whose first read has no answer yet may be one the App in use reaches: the new App does not take over
// silently, and agreeing to "not confirmed" is no consent to a loss that is found later.
func TestARepositoryThatWasNeverReadIsNotLostSilently(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		read     *domain.SyncResult // nil: still pending
		reaches  bool               // the new App is installed there
		switches bool
	}{
		"pending":                  {},
		"failed":                   {read: &domain.SyncResult{CheckResult: domain.CheckResult{Code: "unreachable"}}},
		"not installed":            {read: &domain.SyncResult{CheckResult: domain.CheckResult{Code: "not_installed"}}, switches: true},
		"pending, nothing to lose": {reaches: true, switches: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := workingApp(t)
			e.addRepo(t, "p2", "acme", "web")
			if tc.read != nil {
				e.api.read = *tc.read
				e.deliver(t, app.TopicRepositorySync)
			}
			e.enter(t, "43", newHookSecret)
			e.api.installations = []domain.Installation{{ID: 70, Account: "acme", Permissions: full}}
			e.api.reaches = map[string]int64{"acme/api": 70}
			if tc.reaches {
				e.api.reaches["acme/web"] = 70
			}
			e.accept(t)
			if tc.switches {
				e.appInUse(t, 43, newHookSecret)
				return
			}
			e.appInUse(t, 42, hookSecret)
			c := e.view(t).Candidate
			if c == nil || len(c.Losing) != 1 || c.Losing[0].FullName != "acme/web" || c.Losing[0].Reason != domain.LossUnchecked {
				t.Fatalf("%+v", c)
			}
			if _, err := e.gh.UseGitHubCandidate(t.Context(), owner, 43, nil); !errors.Is(err, domain.ErrCandidateChanged) {
				t.Fatalf("without consent to it: %v", err)
			}
			// Agreed while it was not confirmed; then the read answers that the App in use does reach it.
			e.use(t, domain.AcceptedLoss{FullName: "acme/web", Reason: domain.LossUnchecked})
			for id, r := range e.store.repos {
				if r.Name == "web" {
					r.GitHub.InstallationID, r.GitHub.Sync.Status = 7, domain.CheckOK
					e.store.repos[id] = r
				}
			}
			e.accept(t)
			e.appInUse(t, 42, hookSecret)
			if c := e.view(t).Candidate; c == nil || !c.Outdated() || len(c.Losing) != 1 || c.Losing[0].Reason != domain.LossNotInstalled {
				t.Fatalf("after the read: %+v", c)
			}
		})
	}
}

// Repositories that only GitHub Actions runners serve count too; what the App in use lacks itself is not a loss.
func TestLossesAreMeasuredAgainstTheAppInUse(t *testing.T) {
	t.Parallel()
	e := workingApp(t)
	e.gh.RunnerRepositories = func(context.Context) ([]domain.AppUse, error) {
		return []domain.AppUse{{FullName: "acme/ci", InstallationID: 7, Runners: true}}, nil
	}
	e.store.gh.Installations[0].Missing = []string{"pull_requests"}
	e.enter(t, "43", "")
	e.api.installations = []domain.Installation{{ID: 70, Permissions: map[string]string{"contents": "write", "checks": "read", "metadata": "read"}}}
	e.api.reaches = map[string]int64{"acme/api": 70}
	e.accept(t)
	if c := e.view(t).Candidate; c == nil || len(c.Losing) != 1 || c.Losing[0].FullName != "acme/ci" || c.Losing[0].Project != "" {
		t.Fatalf("%+v", c)
	}
}

// waiting is a working App with App 43 waiting: it is installed nowhere.
func waiting(t *testing.T) *ghEnv {
	t.Helper()
	e := workingApp(t)
	e.enter(t, "43", newHookSecret)
	e.api.installations = nil
	e.accept(t)
	if c := e.view(t).Candidate; c == nil || c.State() != domain.CandidateWaiting {
		t.Fatalf("%+v", c)
	}
	return e
}

func TestInstallingTheWaitingAppLetsItTakeOver(t *testing.T) {
	t.Parallel()
	e := waiting(t)
	ctx := t.Context()
	if _, err := e.gh.CheckGitHubCandidate(ctx, bob, 43); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	if _, err := e.gh.CheckGitHubCandidate(ctx, owner, 44); !errors.Is(err, domain.ErrCandidateChanged) {
		t.Fatalf("another App: %v", err)
	}
	// An outage does not cost the App its place; the losses stay visible while it is tested.
	v, err := e.gh.CheckGitHubCandidate(ctx, owner, 43)
	if err != nil || v.Candidate.State() != domain.CandidateTesting || len(v.Candidate.Losing) != 1 {
		t.Fatalf("%+v %v", v.Candidate, err)
	}
	e.api.check = domain.CheckResult{Code: "unavailable", Detail: "HTTP 502"}
	e.testNew(t)
	if c := e.view(t).Candidate; c.State() != domain.CandidateWaiting || c.App.Check.Code != "unavailable" || len(c.Losing) != 1 {
		t.Fatalf("after an outage: %+v", c)
	}
	if _, err := e.gh.CheckGitHubCandidate(ctx, owner, 43); err != nil {
		t.Fatal(err)
	}
	e.api.installations = []domain.Installation{{ID: 70, Permissions: full}}
	e.api.reaches = map[string]int64{"acme/api": 70}
	e.accept(t)
	e.appInUse(t, 43, newHookSecret)
	e.noCandidateSecrets(t)
}

func TestAKeyRevokedWhileWaitingIsRefused(t *testing.T) {
	t.Parallel()
	e := waiting(t)
	if _, err := e.gh.CheckGitHubCandidate(t.Context(), owner, 43); err != nil {
		t.Fatal(err)
	}
	e.api.check = domain.CheckResult{Code: "unauthorized"}
	e.testNew(t)
	if c := e.view(t).Candidate; c.State() != domain.CandidateRefused {
		t.Fatalf("%+v", c)
	}
	e.noCandidateSecrets(t)
	e.appInUse(t, 42, hookSecret)
}

// waitingForOne is App 43 waiting because it does not reach acme/api; it reaches acme/web.
func waitingForOne(t *testing.T) *ghEnv {
	t.Helper()
	e := workingApp(t)
	e.addRepo(t, "p2", "acme", "web")
	e.deliver(t, app.TopicRepositorySync)
	e.enter(t, "43", newHookSecret)
	e.api.installations = []domain.Installation{{ID: 70, Account: "acme", Permissions: full}}
	e.api.reaches = map[string]int64{"acme/web": 70}
	e.accept(t)
	if l := e.view(t).Candidate.Losing; len(l) != 1 || l[0].FullName != "acme/api" {
		t.Fatalf("losing %+v", l)
	}
	return e
}

func (e *ghEnv) use(t *testing.T, losses ...domain.AcceptedLoss) app.GitHubView {
	t.Helper()
	v, err := e.gh.UseGitHubCandidate(t.Context(), owner, 43, losses)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

var apiLost = domain.AcceptedLoss{FullName: "acme/api", Reason: domain.LossNotInstalled}

// The Owner agrees to the losses they were shown. The test behind that list may be a day old: a new one decides.
func TestUsingTheWaitingAppTestsItAgain(t *testing.T) {
	t.Parallel()
	e := waitingForOne(t)
	ctx := t.Context()
	if _, err := e.gh.UseGitHubCandidate(ctx, bob, 43, []domain.AcceptedLoss{apiLost}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("member: %v", err)
	}
	if _, err := e.gh.UseGitHubCandidate(ctx, owner, 43, nil); !errors.Is(err, domain.ErrCandidateChanged) {
		t.Fatalf("a loss the page did not show: %v", err)
	}
	e.api.reaches = nil // meanwhile the App was taken off acme/web, too
	if v := e.use(t, apiLost); v.App.AppID != 42 || v.Candidate == nil || v.Candidate.State() != domain.CandidateTesting || !v.Candidate.Switching() {
		t.Fatalf("switched on an old test: %+v", v)
	}
	e.appInUse(t, 42, hookSecret)
	e.accept(t)
	e.appInUse(t, 42, hookSecret)
	c := e.view(t).Candidate
	if c.State() != domain.CandidateWaiting || c.Switching() || !c.Outdated() || len(c.Losing) != 2 || c.Losing[0].New || !c.Losing[1].New || c.Losing[1].FullName != "acme/web" {
		t.Fatalf("what changed is not said: %+v", c)
	}
	// Tested once more without an answer from the Owner, it still does not switch and still says so.
	if _, err := e.gh.CheckGitHubCandidate(ctx, owner, 43); err != nil {
		t.Fatal(err)
	}
	e.accept(t)
	e.appInUse(t, 42, hookSecret)

	e.use(t, apiLost, domain.AcceptedLoss{FullName: "acme/web", Reason: domain.LossNotInstalled})
	agreed := e.audit.entries[len(e.audit.entries)-1]
	if agreed.Kind != app.KindGitHubChangeRequested || agreed.Actor.ID != owner.UserID || !strings.Contains(agreed.Details["losing"], "acme/web") {
		t.Fatalf("audit %+v", agreed)
	}
	e.accept(t)
	e.appInUse(t, 43, newHookSecret)
	e.noCandidateSecrets(t)
	if _, err := e.gh.RepositoryToken(ctx, "p1", "acme/api"); !errors.Is(err, domain.ErrInstallationUnknown) {
		t.Fatalf("a token of the old installation: %v", err)
	}
	i := slices.IndexFunc(e.audit.entries, func(x auditapp.Entry) bool {
		return x.Kind == app.KindGitHubConfigured && x.Details["acceptedBy"] != ""
	})
	if i < 0 || e.audit.entries[i].Details["acceptedBy"] != owner.UserID || !strings.Contains(e.audit.entries[i].Details["losing"], "acme/api") {
		t.Fatalf("audit %+v", e.audit.entries)
	}
}

func TestUseCoversFewerLossesButNotAnOutage(t *testing.T) {
	t.Parallel()
	e := waitingForOne(t)
	e.use(t, apiLost)
	e.api.check = domain.CheckResult{Code: "unavailable"}
	e.testNew(t)
	if c := e.view(t).Candidate; c.State() != domain.CandidateWaiting || c.Switching() || c.App.Check.Code != "unavailable" {
		t.Fatalf("after an outage: %+v", c)
	}
	e.appInUse(t, 42, hookSecret)
	e.api.reaches["acme/api"] = 70 // installed after all, on both: nothing is lost
	e.use(t, apiLost)
	e.accept(t)
	e.appInUse(t, 43, newHookSecret)
}

// Without an open page the server tests the waiting App every hour, so it takes over by itself.
func TestTheServerTestsTheWaitingAppAgain(t *testing.T) {
	t.Parallel()
	e := waitingForOne(t)
	queued := func() (n int) {
		for _, m := range e.out.msgs {
			if m.Topic == app.TopicGitHubCandidateCheck {
				n++
			}
		}
		return n
	}
	before := queued()
	e.now = e.now.Add(domain.CandidateRecheck - time.Second)
	if err := e.gh.ExpireGitHubCandidate(t.Context()); err != nil || queued() != before {
		t.Fatalf("too early: %d %v", queued(), err)
	}
	e.now = e.now.Add(2 * time.Second)
	for range 2 { // the second tick finds it running
		if err := e.gh.ExpireGitHubCandidate(t.Context()); err != nil || queued() != before+1 {
			t.Fatalf("%d tests, %v", queued()-before, err)
		}
	}
	e.api.reaches["acme/api"] = 70
	e.accept(t)
	e.appInUse(t, 43, newHookSecret)
}

// Missing permissions other than those shown are another loss.
func TestConsentNamesTheMissingPermissions(t *testing.T) {
	t.Parallel()
	e := workingApp(t)
	e.enter(t, "43", newHookSecret)
	e.api.installations = []domain.Installation{{ID: 70, Permissions: map[string]string{"metadata": "read", "checks": "read"}}}
	e.api.reaches = map[string]int64{"acme/api": 70}
	e.accept(t)
	loss := domain.AcceptedLoss{FullName: "acme/api", Reason: domain.LossPermission, Missing: []string{"pull_requests"}}
	if _, err := e.gh.UseGitHubCandidate(t.Context(), owner, 43, []domain.AcceptedLoss{loss}); !errors.Is(err, domain.ErrCandidateChanged) {
		t.Fatalf("fewer permissions shown: %v", err)
	}
	loss.Missing = e.view(t).Candidate.Losing[0].Missing
	if _, err := e.gh.UseGitHubCandidate(t.Context(), owner, 43, []domain.AcceptedLoss{loss}); err != nil || len(loss.Missing) != 2 {
		t.Fatalf("as shown (%v): %v", loss.Missing, err)
	}
}

func TestTheOwnerGivesTheWaitingAppUp(t *testing.T) {
	t.Parallel()
	e := waiting(t)
	if v, err := e.gh.DiscardGitHubCandidate(t.Context(), owner, 43); err != nil || v.Candidate != nil || v.App.AppID != 42 {
		t.Fatalf("%+v %v", v, err)
	}
	e.noCandidateSecrets(t)
	if last := e.audit.entries[len(e.audit.entries)-1]; last.Kind != app.KindGitHubChangeDiscarded || last.Actor.ID != owner.UserID {
		t.Fatalf("audit %+v", last)
	}
}

// The credentials go when the time is over, whether or not the message is ever delivered.
func TestGitHubCandidateExpires(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		make func(*testing.T) *ghEnv
		wait time.Duration
		code string
	}{
		"test": {func(t *testing.T) *ghEnv { e := workingApp(t); e.enter(t, "42", newHookSecret); return e }, domain.CheckTimeout, "timeout"},
		"wait": {waiting, domain.CandidateWait, "expired"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := tc.make(t)
			e.now = e.now.Add(tc.wait - time.Second)
			if err := e.gh.ExpireGitHubCandidate(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := e.gh.Vault.Credential(t.Context(), domain.SecretGitHubCandidateKey); err != nil {
				t.Fatalf("the key went too early: %v", err)
			}
			e.now = e.now.Add(2 * time.Second)
			if err := e.gh.ExpireGitHubCandidate(t.Context()); err != nil {
				t.Fatal(err)
			}
			e.noCandidateSecrets(t)
			e.appInUse(t, 42, hookSecret)
			if c := e.view(t).Candidate; c.State() != domain.CandidateRefused || c.App.Check.Code != tc.code {
				t.Fatalf("the Owner is not told: %+v", c)
			}
		})
	}
}

// slowGitHub answers "yes" after the time limit.
type slowGitHub struct {
	*githubAPI
	e *ghEnv
}

func (s slowGitHub) CheckApp(ctx context.Context, c app.AppCredentials) domain.CheckResult {
	s.e.now = s.e.now.Add(domain.CheckTimeout + time.Second)
	return s.githubAPI.CheckApp(ctx, c)
}

func TestSupersededAndLateGitHubTestsChangeNothing(t *testing.T) {
	t.Parallel()
	e := workingApp(t)
	ctx := t.Context()
	e.enter(t, "43", newHookSecret)
	first := e.out.msgs[len(e.out.msgs)-1]
	e.enter(t, "42", "") // replaces it, with its webhook secret
	if e.view(t).Candidate.WebhookSecret {
		t.Fatal("the webhook secret of the replaced candidate was kept")
	}
	calls := len(e.api.calls)
	if err := e.gh.HandleGitHubCandidateCheck(ctx, messaging.Delivery{Payload: first.Payload}); err != nil || len(e.api.calls) != calls {
		t.Fatalf("a superseded test ran: %v", err)
	}
	e.gh.API = slowGitHub{e.api, e}
	e.testNew(t)
	e.appInUse(t, 42, hookSecret)
	if c := e.view(t).Candidate; c.State() != domain.CandidateRefused || c.App.Check.Code != "timeout" {
		t.Fatalf("a late yes: %+v", c)
	}
	e.noCandidateSecrets(t)

	e.gh.API = e.api
	e.enter(t, "43", newHookSecret)
	if err := e.gh.DisconnectGitHub(ctx, owner); err != nil {
		t.Fatal(err)
	}
	e.testNew(t)
	if v, err := e.gh.GitHub(ctx, owner); err != nil || v != nil || len(e.store.secrets) != 0 {
		t.Fatalf("a test brought a disconnected App back: %+v %v", v, err)
	}
}

// An App known to be broken has nothing to protect; an outage does not make it one.
func TestOnlyABrokenAppIsReplacedAtOnce(t *testing.T) {
	t.Parallel()
	for code, atOnce := range map[string]bool{"unauthorized": true, "not_found": true, "bad_key": true, "unreachable": false, "timeout": false, "rate_limited": false} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			e := workingApp(t)
			e.store.gh.Check = domain.Check{Status: domain.CheckFailed, Code: code}
			v := e.enter(t, "43", newHookSecret)
			if (v.Candidate == nil) != atOnce || (v.App.AppID == 43) != atOnce {
				t.Fatalf("%+v", v)
			}
			if want := map[bool]int64{true: 0, false: 7}[atOnce]; e.installation(t) != want {
				t.Fatalf("installation %d of the old App", e.installation(t))
			}
		})
	}
}

// GitHub offers no test for a webhook secret: alone it applies at once, as before.
func TestAWebhookSecretAloneAppliesAtOnce(t *testing.T) {
	t.Parallel()
	e := workingApp(t)
	v, err := e.gh.ConfigureGitHub(t.Context(), owner, app.GitHubInput{AppID: "42", WebhookSecret: newHookSecret})
	if err != nil || v.Candidate != nil || v.App.Check.Status != domain.CheckOK {
		t.Fatalf("%+v %v", v, err)
	}
	e.appInUse(t, 42, newHookSecret)
}

// The App made in one click is installed nowhere: while repositories work with the old one it waits, with its key.
func TestManifestAppWaitsWhileTheOldOneWorks(t *testing.T) {
	t.Parallel()
	m := newManifestEnv(t)
	e := workingApp(t)
	e.gh.Manifests = m.gh.Manifests
	e.api.conv = m.api.conv
	e.api.conv.WebhookSecret = domain.Secret{}
	me := &manifestEnv{ghEnv: e, flows: m.flows}
	calls := len(e.api.checked)
	if err := e.gh.HandleManifestExchange(t.Context(), me.toExchange(t, 42)); err != nil {
		t.Fatal(err)
	}
	e.appInUse(t, 42, hookSecret)
	c := e.view(t).Candidate
	if c == nil || c.State() != domain.CandidateWaiting || c.App.AppID != 77 || c.App.Slug != "kindevai-x" || len(c.Losing) != 1 ||
		c.Losing[0].Reason != domain.LossNotInstalled || me.flows.m.Status != domain.ManifestDone || len(e.api.checked) != calls {
		t.Fatalf("%+v flow %+v", c, me.flows.m)
	}
	me.wantNoLeaks(t)
	last := e.audit.entries[slices.Index(e.audit.kinds(), app.KindGitHubChangeRequested)]
	if last.Actor.ID != owner.UserID || last.Actor.Label != owner.Login {
		t.Fatalf("the person is not the actor: %+v", last.Actor)
	}
	if _, err := e.gh.UseGitHubCandidate(t.Context(), owner, 77, []domain.AcceptedLoss{apiLost}); err != nil {
		t.Fatal(err)
	}
	e.api.installations = nil
	e.accept(t)
	if v := e.view(t); v.App.AppID != 77 || v.WebhookSecret.Set {
		t.Fatalf("the replaced App's webhook secret stays: %+v", v)
	}
}

// switchTx has another App take over right before the first transaction.
type switchTx struct{ during func() }

func (s *switchTx) InTx(ctx context.Context, fn func(context.Context) error) error {
	if do := s.during; do != nil {
		s.during = nil
		do()
	}
	return fn(ctx)
}

// The repository was loaded before the switch: its old installation must not meet the new key.
func TestATokenNeverMixesTwoApps(t *testing.T) {
	t.Parallel()
	e := workingApp(t)
	e.gh.Tx = &switchTx{during: func() {
		e.store.gh.AppID = 43
		for id, r := range e.store.repos {
			r.GitHub.InstallationID = 70
			e.store.repos[id] = r
		}
	}}
	if _, err := e.gh.RepositoryToken(t.Context(), "p1", "acme/api"); err != nil || !slices.Equal(e.api.tokenOf, []int64{43, 70}) {
		t.Fatalf("token of App and installation %v, %v", e.api.tokenOf, err)
	}
}

// A candidate does not outlive the App it would have replaced.
func TestReplacingABrokenAppDropsTheCandidate(t *testing.T) {
	t.Parallel()
	t.Run("by hand", func(t *testing.T) {
		t.Parallel()
		e := workingApp(t)
		e.enter(t, "43", newHookSecret)
		e.store.gh.Check = domain.Check{Status: domain.CheckFailed, Code: "unauthorized"}
		if v := e.enter(t, "44", newHookSecret); v.App.AppID != 44 || v.Candidate != nil {
			t.Fatalf("%+v", v)
		}
		e.noCandidateSecrets(t)
		e.accept(t) // the test of 43 is still on its way
		e.appInUse(t, 44, newHookSecret)
	})
	t.Run("manifest", func(t *testing.T) {
		t.Parallel()
		m := newManifestEnv(t)
		m.configure(t)
		m.enter(t, "43", newHookSecret) // no repository in use: the manifest App replaces 42 at once
		if err := m.gh.HandleManifestExchange(t.Context(), m.toExchange(t, 42)); err != nil {
			t.Fatal(err)
		}
		m.noCandidateSecrets(t)
		if m.view(t).Candidate != nil {
			t.Fatal("the candidate stayed")
		}
		m.accept(t)
		m.appInUse(t, 77, hookSecret)
	})
}

// The calls to GitHub get only what is left of the time the Owner was told.
func TestTheTestOfACandidateEndsInTime(t *testing.T) {
	t.Parallel()
	e := workingApp(t)
	e.enter(t, "43", "")
	e.now = e.now.Add(domain.CheckTimeout - 10*time.Second)
	e.testNew(t)
	if e.api.checkTimeout <= 0 || e.api.checkTimeout > 10*time.Second {
		t.Fatalf("the call had %v", e.api.checkTimeout)
	}
	e.enter(t, "43", "")
	e.now = e.now.Add(domain.CheckTimeout)
	calls := len(e.api.checked)
	e.testNew(t)
	if len(e.api.checked) != calls {
		t.Fatal("GitHub was asked after the time limit")
	}
}

// Another App takes over: whoever keeps installations of its own hears of it in the same transaction, on every way.
func TestInstallationsChangeWithTheApp(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		do   func(*testing.T, *ghEnv)
		want []int64
	}{
		"accepted": {func(t *testing.T, e *ghEnv) {
			e.enter(t, "43", "")
			e.api.installations = []domain.Installation{{ID: 70, Permissions: full}}
			e.api.reaches = map[string]int64{"acme/api": 70}
			e.accept(t)
		}, []int64{70, 0}},
		"broken App replaced": {func(t *testing.T, e *ghEnv) {
			e.store.gh.Check = domain.Check{Status: domain.CheckFailed, Code: "unauthorized"}
			e.enter(t, "43", "")
		}, []int64{0, 0}},
		"new key of the same App": {func(t *testing.T, e *ghEnv) { e.enter(t, "42", ""); e.accept(t) }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := workingApp(t)
			var got []int64
			e.gh.InstallationsChanged = func(_ context.Context, on func(string) int64) error {
				got = append(got, on("Acme/API"), on("acme/other"))
				return nil
			}
			tc.do(t, e)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("installations %v, want %v", got, tc.want)
			}
		})
	}
}

func TestAppIDAndKeyAreReadInOneTransaction(t *testing.T) {
	t.Parallel()
	e := workingApp(t)
	c := &countingTx{}
	e.gh.Tx = c
	e.appInUse(t, 42, hookSecret)
	if c.n != 1 {
		t.Fatalf("%d transactions", c.n)
	}
}

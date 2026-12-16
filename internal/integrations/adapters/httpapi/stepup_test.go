package httpapi

import (
	"net/http"
	"strings"
	"testing"
)

// refusedWithoutStepUp asserts 403 step_up_required with scope for the Owner and the plain refusal for a member.
func (e *env) refusedWithoutStepUp(t *testing.T, method, path string, body any, scope string) {
	t.Helper()
	w := e.do(t, "owner", method, path, body)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "step_up_required") ||
		!strings.Contains(w.Body.String(), `"scope":"`+scope+`"`) {
		t.Fatalf("%s %s without step-up = %d %s", method, path, w.Code, w.Body)
	}
	if w := e.do(t, "bob", method, path, body); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "step_up") {
		t.Fatalf("%s %s by a member = %d %s", method, path, w.Code, w.Body)
	}
}

func (e *env) count(t *testing.T, q string) int {
	t.Helper()
	var n int
	if err := e.db.QueryRowContext(t.Context(), q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// KIN-441 AC: the YouTrack token, the GitHub App credentials and disconnecting either need a fresh step-up; without
// one nothing is stored or removed, with one the action goes through.
func TestIntegrationSecretsAndRemovalNeedStepUp(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.refuse.Store(true)
	yt := YouTrackRequest{BaseURL: "https://a.youtrack.cloud", Token: token}
	gh := GitHubRequest{AppID: "42", PrivateKey: keyPEM(), WebhookSecret: whSecret}
	e.refusedWithoutStepUp(t, "PUT", "/api/integrations/youtrack", yt, YouTrackSecretScope)
	e.refusedWithoutStepUp(t, "PUT", "/api/integrations/github", gh, GitHubSecretScope)
	if n := e.count(t, "SELECT count(*) FROM integration_secrets"); n != 0 {
		t.Fatalf("%d secrets stored without a step-up", n)
	}
	e.refuse.Store(false)
	if w := e.do(t, "owner", "PUT", "/api/integrations/youtrack", yt); w.Code != http.StatusOK {
		t.Fatalf("youtrack with step-up = %d %s", w.Code, w.Body)
	}
	e.configureGitHub(t)

	e.refuse.Store(true)
	e.refusedWithoutStepUp(t, "DELETE", "/api/integrations/youtrack", nil, RemoveScope("youtrack"))
	e.refusedWithoutStepUp(t, "DELETE", "/api/integrations/github", nil, RemoveScope("github"))
	if w := e.do(t, "owner", "GET", "/api/integrations", nil); !strings.Contains(w.Body.String(), "a.youtrack.cloud") {
		t.Fatalf("youtrack gone after a refused disconnect: %s", w.Body)
	}
	e.refuse.Store(false)
	for _, path := range []string{"/api/integrations/youtrack", "/api/integrations/github"} {
		if w := e.do(t, "owner", "DELETE", path, nil); w.Code != http.StatusNoContent {
			t.Fatalf("DELETE %s with step-up = %d %s", path, w.Code, w.Body)
		}
	}
}

// KIN-441 AC: removing a repository from a project needs a fresh step-up bound to the project and the repository.
func TestRepositoryRemovalNeedsStepUp(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	w := e.do(t, "owner", "POST", "/api/projects/p1/repositories", RepositoryRequest{Owner: "acme", Name: "web"})
	if w.Code != http.StatusCreated {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	repo := decode[Repository](t, w)
	path := "/api/projects/p1/repositories/" + repo.ID
	e.refuse.Store(true)
	e.refusedWithoutStepUp(t, "DELETE", path, nil, RepositoryRemoveScope("p1", repo.ID))
	if n := e.count(t, "SELECT count(*) FROM project_repositories"); n != 1 {
		t.Fatalf("repositories after a refused removal = %d", n)
	}
	e.refuse.Store(false)
	if w := e.do(t, "owner", "DELETE", path, nil); w.Code != http.StatusNoContent {
		t.Fatalf("remove with step-up = %d %s", w.Code, w.Body)
	}
}

// KIN-441 AC: setting or removing the YouTrack webhook secret needs a fresh step-up.
func TestWebhookSecretNeedsStepUp(t *testing.T) {
	t.Parallel()
	e := newIntakeEnv(t)
	secret := WebhookSecretRequest{Secret: strings.Repeat("w", 40)}
	e.refuse.Store(true)
	e.refusedWithoutStepUp(t, "PUT", "/api/integrations/youtrack/webhook", secret, YouTrackWebhookSecretScope)
	if decode[IntakeSettings](t, e.do(t, "owner", "GET", "/api/integrations/youtrack/intake", nil)).WebhookSecret.Set {
		t.Fatal("webhook secret set without a step-up")
	}
	e.refuse.Store(false)
	if w := e.do(t, "owner", "PUT", "/api/integrations/youtrack/webhook", secret); w.Code != http.StatusOK {
		t.Fatalf("set with step-up = %d %s", w.Code, w.Body)
	}
	e.refuse.Store(true)
	e.refusedWithoutStepUp(t, "DELETE", "/api/integrations/youtrack/webhook", nil, YouTrackWebhookSecretScope)
	e.refuse.Store(false)
	if w := e.do(t, "owner", "DELETE", "/api/integrations/youtrack/webhook", nil); w.Code != http.StatusNoContent {
		t.Fatalf("remove with step-up = %d %s", w.Code, w.Body)
	}
}

// KIN-441 AC: without a step-up service every guarded integration action is refused (fail closed).
func TestIntegrationGuardsRefusedWithoutStepUpService(t *testing.T) {
	t.Parallel()
	e := newIntakeEnv(t)
	e.handler.StepUp, e.intakeHandler.StepUp = nil, nil
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"PUT", "/api/integrations/youtrack", YouTrackRequest{BaseURL: "https://a.youtrack.cloud", Token: token}},
		{"DELETE", "/api/integrations/youtrack", nil},
		{"PUT", "/api/integrations/github", GitHubRequest{AppID: "42", PrivateKey: keyPEM(), WebhookSecret: whSecret}},
		{"DELETE", "/api/integrations/github", nil},
		{"DELETE", "/api/projects/p1/repositories/x", nil},
		{"PUT", "/api/integrations/youtrack/webhook", WebhookSecretRequest{Secret: strings.Repeat("w", 40)}},
		{"DELETE", "/api/integrations/youtrack/webhook", nil},
	} {
		if w := e.do(t, "owner", c.method, c.path, c.body); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "step_up_required") {
			t.Errorf("%s %s without a step-up service = %d %s", c.method, c.path, w.Code, w.Body)
		}
	}
}

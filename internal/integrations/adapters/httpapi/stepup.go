package httpapi

import (
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
)

// KIN-441: integration secrets (the YouTrack token and webhook secret, the GitHub App credentials), disconnecting an
// integration and removing a repository from a project are dangerous Owner actions, each behind a fresh step-up.

const (
	// YouTrackSecretScope is the step-up scope of setting the YouTrack connection and token.
	YouTrackSecretScope = "integration_secret:youtrack"
	// YouTrackWebhookSecretScope is the step-up scope of setting or removing the YouTrack webhook secret.
	YouTrackWebhookSecretScope = "integration_secret:youtrack_webhook"
	// GitHubSecretScope is the step-up scope of setting the GitHub App credentials by hand.
	GitHubSecretScope = "integration_secret:github"
)

// RemoveScope is the step-up scope of disconnecting the integration kind ("youtrack" or "github").
func RemoveScope(kind string) string { return "integration_remove:" + kind }

// RepositoryRemoveScope is the step-up scope of removing repository id from project projectID.
func RepositoryRemoveScope(projectID, id string) string {
	return "repository_remove:" + projectID + "." + id
}

// stepUp returns the handler's step-up service (read per request: the wiring attaches it after Register).
func (h *Handler) stepUp() StepUpFunc { return h.StepUp }

func fixedScope(scope string) func(*http.Request) string {
	return func(*http.Request) string { return scope }
}

// guarded runs next after a fresh step-up for scope. Anyone but the Owner is refused first, without a step-up, and
// without a step-up service every call is refused (fail closed).
func guarded(stepUp func() StepUpFunc, scope func(*http.Request) string, fail func(http.ResponseWriter, error),
	next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, ok := principal(w, r)
		if !ok {
			return
		}
		if err := app.CheckOwner(p); err != nil {
			fail(w, err)
			return
		}
		su := stepUp()
		if su == nil {
			httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
			return
		}
		su(scope, next).ServeHTTP(w, r)
	}
}

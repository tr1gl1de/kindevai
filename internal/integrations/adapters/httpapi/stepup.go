package httpapi

import (
	"net/http"

	"github.com/tr1gl1de/kindevai/internal/platform/httpx"
	"github.com/tr1gl1de/kindevai/internal/platform/stepupscope"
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
	return "repository_remove:" + stepupscope.Target(projectID, id)
}

// RepositoryAddScope is the step-up scope of adding repositories (one or a batch) to project projectID.
func RepositoryAddScope(projectID string) string {
	return "repository_add:" + stepupscope.Target(projectID)
}

// RepositoryUpdateScope is the step-up scope of changing repository id of project projectID.
func RepositoryUpdateScope(projectID, id string) string {
	return "repository_update:" + stepupscope.Target(projectID, id)
}

// confirm runs next after a fresh step-up for scope. Callers answer every refusal of the use case first, so a
// refused request never uses up a grant; without a step-up service it refuses (fail closed).
func confirm(w http.ResponseWriter, r *http.Request, stepUp StepUpFunc, scope string, next http.HandlerFunc) {
	if stepUp == nil {
		httpx.WriteError(w, http.StatusForbidden, "step_up_required", "step-up confirmation is not available")
		return
	}
	stepUp(func(*http.Request) string { return scope }, next).ServeHTTP(w, r)
}

// KIN-452: the YouTrack settings. Linking a project to a YouTrack project (its issues then start agents), linking a
// YouTrack login to an account (its issues run with that account's permissions) and opening the board copy to the
// project's members are dangerous; the trigger tag, automatic planning and the state map are autonomy-like
// (sensitive, autonomy family). Unlinking a project, closing the board and turning planning off never ask.

// YouTrackBindScope is the step-up scope of linking project projectID to a (different) YouTrack project.
func YouTrackBindScope(projectID string) string {
	return "youtrack_bind:" + stepupscope.Target(projectID)
}

// BoardAccessScope is the step-up scope of showing project projectID's YouTrack board to all its members.
func BoardAccessScope(projectID string) string {
	return "board_access:" + stepupscope.Target(projectID)
}

// TriggerScope is the step-up scope of changing the trigger tag of project projectID.
func TriggerScope(projectID string) string {
	return "youtrack_trigger:" + stepupscope.Target(projectID)
}

// AutoPlanScope is the step-up scope of turning automatic planning of project projectID on.
func AutoPlanScope(projectID string) string {
	return "youtrack_autoplan:" + stepupscope.Target(projectID)
}

// StatesScope is the step-up scope of changing the YouTrack state map of project projectID.
func StatesScope(projectID string) string { return "youtrack_states:" + stepupscope.Target(projectID) }

// UserLinkScope is the step-up scope of linking a YouTrack login to account userID.
func UserLinkScope(userID string) string { return "youtrack_user_link:" + stepupscope.Target(userID) }

// UserUnlinkScope is the step-up scope of removing the YouTrack login of account userID.
func UserUnlinkScope(userID string) string {
	return "youtrack_user_unlink:" + stepupscope.Target(userID)
}

// confirmIf runs next at once when the request loosens nothing, or after a fresh step-up for scope when it does.
func confirmIf(w http.ResponseWriter, r *http.Request, stepUp StepUpFunc, loosens bool, scope string, next http.HandlerFunc) {
	if !loosens {
		next(w, r)
		return
	}
	confirm(w, r, stepUp, scope, next)
}

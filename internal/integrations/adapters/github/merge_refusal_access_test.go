package github_test

import (
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// KIN-528 review: a 403 or 404 of the merge call that retrying cannot lift is a refusal: "permission" where GitHub's
// text says so, else "forbidden" (cause unknown). A rate limit stays a temporary failure.
func TestALastingRefusalOfTheMergeCall(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		status  int
		message string
		want    domain.MergeRefusalReason
	}{
		"no right":  {403, "Resource not accessible by integration", domain.MergeRefusedPermission},
		"suspended": {403, "This installation has been suspended", domain.MergeRefusedPermission},
		"workflows": {403, "refusing to allow a GitHub App to create or update workflow `.github/workflows/ci.yml` without `workflows` permission", domain.MergeRefusedPermission},
		"archived":  {403, "Repository was archived so is read-only.", domain.MergeRefusedForbidden},
		"gone":      {404, "Not Found", domain.MergeRefusedForbidden},
		"limited":   {403, "You have exceeded a secondary rate limit.", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, cl := contractClient(t, contractAnswer{Method: "PUT", Path: "/repos/acme/api/pulls/5/merge", Status: c.status,
				Body: []byte(`{"message":"` + c.message + `"}`)})
			_, err := cl.MergePullRequest(t.Context(), refToken(t), "acme", "api", 5, contractSHA, "dev")
			ref, ok := domain.MergeRefusalOf(err)
			if c.want == "" {
				if ok || !errors.Is(err, domain.ErrGitHubRateLimited) {
					t.Fatalf("%v", err)
				}
				return
			}
			if !ok || ref.Reason != c.want {
				t.Fatalf("%v → %+v, want %s", err, ref, c.want)
			}
		})
	}
}

// KIN-528: a suspended installation is its own error, found by a token mint as by a read: it is lasting, while other
// 403s are not told apart from it.
func TestASuspendedInstallationIsItsOwnError(t *testing.T) {
	t.Parallel()
	body := []byte(`{"message":"This installation has been suspended"}`)
	_, cl := contractClient(t,
		contractAnswer{Method: "POST", Path: "/app/installations/77/access_tokens", Status: 403, Body: body},
		contractAnswer{Method: "GET", Path: "/repos/acme/api/commits/" + contractSHA + "/check-runs", Status: 403, Body: body})
	_, mint := cl.InstallationToken(t.Context(), creds(t), 77, "api")
	_, _, read := cl.CheckRuns(t.Context(), refToken(t), "acme", "api", contractSHA)
	for what, err := range map[string]error{"token": mint, "check runs": read} {
		if !errors.Is(err, domain.ErrGitHubSuspended) || !errors.Is(err, domain.ErrGitHubForbidden) {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, other := contractClient(t, contractAnswer{Method: "GET", Path: "/repos/acme/api/commits/" + contractSHA + "/check-runs",
		Status: 403, Body: []byte(`{"message":"Repository access blocked"}`)})
	if _, _, err := other.CheckRuns(t.Context(), refToken(t), "acme", "api", contractSHA); !errors.Is(err, domain.ErrGitHubForbidden) ||
		errors.Is(err, domain.ErrGitHubSuspended) {
		t.Errorf("another 403: %v", err)
	}
}

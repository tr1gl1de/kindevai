package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	integrationshttp "github.com/tr1gl1de/kindevai/internal/integrations/adapters/httpapi"
	projectshttp "github.com/tr1gl1de/kindevai/internal/projects/adapters/httpapi"
)

// KIN-445: the step-up bypass matrix. Every route the KIN-441 classification lists as guarded (guardedRoutes) is
// sent to the served Control Plane by the Owner without a grant and must answer 403 step_up_required with a scope
// registered in the step-up policy and that scope's tier, so no guarded route answers without a grant. Routes whose
// guard needs a state the served test binary cannot reach (an online runner, a release build, GitHub runner nodes, a
// Mini App session, a passwordless account, an L2/L3 plan) name the test that proves their guard instead, and that
// test must exist. The matrix fails when a guarded route has neither (a new sensitive route is classified first, see
// TestEveryStateChangingRouteIsClassified) and when a registered scope action is reached by no route (a registry
// entry without a guard).

// stepUpMatrixCase is one guarded request: what to send and the scope the step-up answer must name. setup, when
// set, prepares the state the request loosens (it may use a grant: the request itself is sent without one).
type stepUpMatrixCase struct {
	method, path string
	body         any
	scope        string
	hdr          map[string]string
	setup        func(t *testing.T)
}

// stepUpGuardedElsewhere are guarded routes whose guard is proved by handler tests ("<package dir> <TestName>",
// relative to the repository root) and the scope actions those tests prove. Each named test records what it covers
// with stepuptest.Covers(t, "METHOD /pattern", "<action>:<target>") right after its 403 assertion, and the matrix
// checks the recording in the test source (see TestStepUpBypassMatrixEndToEnd): the tests live in other packages,
// which run in other binaries, so only the source is common ground. A route needs a recording for each action.
var stepUpGuardedElsewhere = map[string]struct {
	tests   []string
	actions []string
}{
	"DELETE /api/auth/passkeys/{id}": {[]string{"internal/identity/adapters/httpapi TestPasskeyRevokeFromMiniAppNeedsStepUp"}, []string{"passkey"}},
	"DELETE /api/auth/sessions/{id}": {[]string{"internal/identity/adapters/httpapi TestSessionsRevokeFromMiniAppNeedsStepUp"}, []string{"sessions"}},
	"DELETE /api/telegram/link":      {[]string{"internal/identity/adapters/httpapi TestTelegramUnlinkNeedsStepUp"}, []string{"telegram"}},
	"POST /api/approvals/{id}/approve": {[]string{"internal/approvals/adapters/httpapi TestApprovingL2PlanNeedsStepUp",
		"internal/approvals/adapters/httpapi TestApprovingL3PlanNeedsItsOwnStepUp"}, []string{"approval", "approval_critical"}},
	"POST /api/auth/passkeys/register/begin": {[]string{"internal/identity/adapters/httpapi TestPasskeyRegistrationAcceptsAStepUpGrant"}, []string{"passkey"}},
	"POST /api/auth/password":                {[]string{"cmd/ai-platform TestSignInSecurityStepUpAndLastMethodGuard"}, []string{"account"}},
	"POST /api/auth/sessions/revoke-others":  {[]string{"internal/identity/adapters/httpapi TestSessionsRevokeFromMiniAppNeedsStepUp"}, []string{"sessions"}},
	"POST /api/ghrunners": {[]string{"internal/ghrunners/adapters/httpapi TestPublicDindAPI", "internal/ghrunners/adapters/httpapi TestDeployAndOversubscription"},
		[]string{"ghrunners_host_socket", "ghrunners_public_dind"}},
	"POST /api/ghrunners/{id}/{op}": {[]string{"internal/ghrunners/adapters/httpapi TestPublicDindAPI", "internal/ghrunners/adapters/httpapi TestOperationsLockAndStepUp"},
		[]string{"ghrunner_force_stop", "ghrunner_public_dind"}},
	"POST /api/projects/{id}/agent-settings/approvals": {[]string{"internal/agentsettings/adapters/httpapi TestApproveIsGuardedByAStepUpOfItsScope"},
		[]string{"agent_settings_widen"}},
	"POST /api/provisioning/jobs/{id}/confirm":  {[]string{"cmd/ai-platform TestProvisioningEndToEndKeepsSecretsOut"}, []string{"provision"}},
	"POST /api/runners/agent-update":            {[]string{"internal/runners/adapters/httpapi TestAgentUpdateBulkAPI"}, []string{"agent_update"}},
	"POST /api/runners/{id}/agent-update":       {[]string{"internal/runners/adapters/httpapi TestAgentUpdateAPI"}, []string{"agent_update"}},
	"POST /api/runners/{id}/clis/{cli}/install": {[]string{"internal/runners/adapters/httpapi TestCLIInstallAPI"}, []string{"cli_install"}},
	"POST /api/runners/{id}/mirrors/prune": {[]string{"internal/runners/adapters/httpapi TestPruneMirrorsAPINeedsOwnerOnlineRunnerAndStepUp"},
		[]string{"mirrors_prune"}},
	"POST /api/tasks/{id}/merge-without-ci": {[]string{"internal/workflow/adapters/httpapi TestMergeWithoutCINeedsStepUp"}, []string{"merge_without_ci"}},
	"POST /api/telegram/link/web":           {[]string{"internal/identity/adapters/httpapi TestLinkTelegramFromWebsiteWithStepUpGrant"}, []string{"telegram"}},
}

// stepUpActionsWithoutRoute are registered actions that guard no state-changing route, with the test of their guard.
var stepUpActionsWithoutRoute = map[string]string{
	"terminal": "cmd/ai-platform TestRunnerTerminalEndToEnd", // a WebSocket upgrade (GET)
}

// stepUpMaintenanceRoute runs last: maintenance mode pauses every other change.
const stepUpMaintenanceRoute = "PUT /api/maintenance"

// stepUpMatrixFixture is the served Control Plane with the objects the guarded routes act on.
type stepUpMatrixFixture struct {
	s                                              *secServer
	project, repo, runner, pending, token, carolID string
	task, invitation, profile                      string
}

func newStepUpMatrixFixture(t *testing.T) *stepUpMatrixFixture {
	t.Helper()
	s := startSecServer(t, false)
	f := &stepUpMatrixFixture{s: s}
	f.project = s.owner.must(201, "POST", "/api/projects", map[string]string{"name": "Web", "slug": "web"}).body["id"].(string)
	f.repo = s.owner.must(201, "POST", "/api/projects/"+f.project+"/repositories", map[string]string{"owner": "acme", "name": "web"}).body["id"].(string)
	f.carolID, _ = s.user(t, "carol")
	s.owner.must(200, "PUT", "/api/projects/"+f.project+"/members/carol", map[string]string{"role": "member"})
	f.runner, f.pending = f.enroll(t, "box"), f.enroll(t, "spare")
	f.token = s.owner.must(201, "POST", "/api/runners/enrollment-tokens", nil).body["enrollmentToken"].(map[string]any)["id"].(string)
	f.invitation = nestedID(t, s.owner.must(201, "POST", "/api/invitations", map[string]string{"projectId": f.project, "role": "member"}), "invitation")
	f.profile = s.owner.must(201, "POST", "/api/network/profiles", map[string]string{"name": "Corp"}).body["id"].(string)
	// The state the loosening direction needs: an approved runner with its critical-apps mark set, a CLI stopped
	// globally and one turned off in the project, YouTrack and GitHub connected, the project bound to YouTrack.
	// Maintenance (it pauses every other change) is switched on just before its own case.
	s.owner.must(200, "POST", "/api/runners/"+f.runner+"/approve", map[string]any{"projectIds": []string{f.project}})
	s.owner.must(200, "PUT", "/api/runners/"+f.runner+"/critical-apps", map[string]bool{"criticalApps": true})
	s.owner.must(200, "POST", "/api/agents/switches/codex/emergency-stop", nil)
	s.owner.must(204, "PUT", "/api/projects/"+f.project+"/agents/switches/claude", map[string]bool{"enabled": false})
	s.owner.must(200, "PUT", "/api/integrations/youtrack", map[string]string{"baseUrl": "https://acme.youtrack.cloud", "token": "perm:x.y.z"})
	s.owner.must(200, "PUT", "/api/integrations/github", map[string]string{"appId": "1", "privateKey": testGitHubKey(t), "webhookSecret": strings.Repeat("g", 40)})
	s.owner.must(200, "PUT", "/api/projects/"+f.project+"/integrations/youtrack", map[string]string{"shortName": "WEB"})
	f.task = nestedID(t, s.owner.must(201, "POST", "/api/tasks", map[string]string{"projectId": f.project, "title": "Matrix task"}), "task")
	return f
}

// enroll registers a runner with a fresh enrolment token; it stays pending until approved.
func (f *stepUpMatrixFixture) enroll(t *testing.T, host string) string {
	t.Helper()
	tok := f.s.owner.must(201, "POST", "/api/runners/enrollment-tokens", nil).body["token"].(string)
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	return f.s.client(t).must(201, "POST", "/api/runners/enroll", map[string]string{"token": tok,
		"publicKey": base64.StdEncoding.EncodeToString(pub), "hostname": host, "os": "linux", "arch": "amd64",
		"version": "0.1.0"}).body["runnerId"].(string)
}

// testGitHubKey is a GitHub App private key in the PEM format GitHub hands out.
func testGitHubKey(t *testing.T) string {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
}

// nestedID is the "id" of the object under key in r's body.
func nestedID(t *testing.T, r secResp, key string) string {
	t.Helper()
	obj, _ := r.body[key].(map[string]any)
	id, _ := obj["id"].(string)
	if id == "" {
		t.Fatalf("no %s.id in %s", key, r.raw)
	}
	return id
}

// cases are requests to the guarded routes, in the shape that asks for a step-up (the loosening direction where only
// that asks). A key may carry "#variant" for a second action of the same route.
func (f *stepUpMatrixFixture) cases() map[string]stepUpMatrixCase {
	p, r, run, carol, owner := f.project, f.repo, f.runner, f.carolID, f.s.owner
	return map[string]stepUpMatrixCase{
		"DELETE /api/agents/bindings/{role}": {method: "DELETE", path: "/api/agents/bindings/reviewer", scope: "agent_binding:reviewer"},
		"DELETE /api/ghrunners/{id}":         {method: "DELETE", path: "/api/ghrunners/nope", scope: "ghrunner_remove:nope"},
		"POST /api/ghrunners/bulk": {method: "POST", path: "/api/ghrunners/bulk",
			body: map[string]any{"ids": []string{"nope"}, "op": "remove"}, scope: "ghrunners_bulk:remove"},
		"DELETE /api/integrations/github":                  {method: "DELETE", path: "/api/integrations/github", scope: "integration_remove:github"},
		"DELETE /api/integrations/youtrack":                {method: "DELETE", path: "/api/integrations/youtrack", scope: "integration_remove:youtrack"},
		"DELETE /api/integrations/youtrack/users/{user}":   {method: "DELETE", path: "/api/integrations/youtrack/users/" + carol, scope: "youtrack_user_unlink:" + carol},
		"DELETE /api/integrations/youtrack/webhook":        {method: "DELETE", path: "/api/integrations/youtrack/webhook", scope: "integration_secret:youtrack_webhook"},
		"DELETE /api/network/profiles/{id}":                {method: "DELETE", path: "/api/network/profiles/" + f.profile, scope: "network_profile_delete:" + f.profile},
		"DELETE /api/projects/{id}/agents/bindings/{role}": {method: "DELETE", path: "/api/projects/" + p + "/agents/bindings/reviewer", scope: "agent_binding:" + p + ".reviewer"},
		"DELETE /api/projects/{id}/members/{login}":        {method: "DELETE", path: "/api/projects/" + p + "/members/carol", scope: "member_role:" + p + ".carol"},
		"DELETE /api/projects/{id}/repositories/{repo}":    {method: "DELETE", path: "/api/projects/" + p + "/repositories/" + r, scope: "repository_remove:" + p + "." + r},
		"POST /api/audit/review/revoke": {method: "POST", path: "/api/audit/review/revoke",
			body:  map[string]any{"items": []map[string]string{{"type": "invitation", "id": f.invitation}, {"type": "enrollment_token", "id": f.token}}},
			scope: auditapp.ScopeReviewRevokeAll},
		// One item asks for the step-up of its own page (KIN-445 regression: it used to need none).
		"POST /api/audit/review/revoke#one": {method: "POST", path: "/api/audit/review/revoke",
			body: map[string]any{"items": []map[string]string{{"type": "invitation", "id": f.invitation}}}, scope: "invitation_revoke:" + f.invitation},
		"POST /api/integrations/github/manifest": {method: "POST", path: "/api/integrations/github/manifest", body: map[string]any{"replaceAppId": 1},
			hdr: map[string]string{"Origin": f.s.base}, scope: integrationshttp.ManifestScope},
		"POST /api/integrations/youtrack/users": {method: "POST", path: "/api/integrations/youtrack/users",
			body: map[string]string{"login": "carol", "youtrackLogin": "carol"}, scope: "youtrack_user_link:" + carol},
		"POST /api/invitations":             {method: "POST", path: "/api/invitations", body: map[string]string{"projectId": p, "role": "member"}, scope: "invitation_create:" + p},
		"POST /api/invitations/{id}/revoke": {method: "POST", path: "/api/invitations/" + f.invitation + "/revoke", scope: "invitation_revoke:" + f.invitation},
		"POST /api/member-starts/notice": {method: "POST", path: "/api/member-starts/notice",
			body: map[string]any{"projects": []string{p}, "allow": true}, scope: projectshttp.MemberStartsNoticeScope([]string{p})},
		"POST /api/network/profiles":           {method: "POST", path: "/api/network/profiles", body: map[string]string{"name": "Other"}, scope: "network_profile:new"},
		"POST /api/projects/{id}/repositories": {method: "POST", path: "/api/projects/" + p + "/repositories", body: map[string]string{"owner": "acme", "name": "api"}, scope: "repository_add:" + p},
		"POST /api/projects/{id}/repositories/batch": {method: "POST", path: "/api/projects/" + p + "/repositories/batch",
			body: map[string]any{"repositories": []map[string]string{{"owner": "acme", "name": "api"}}}, scope: "repository_add:" + p},
		"POST /api/runners/enrollment-tokens":             {method: "POST", path: "/api/runners/enrollment-tokens", scope: "enrollment_token:create"},
		"POST /api/runners/enrollment-tokens/{id}/revoke": {method: "POST", path: "/api/runners/enrollment-tokens/" + f.token + "/revoke", scope: "enrollment_token_revoke:" + f.token},
		"POST /api/runners/{id}/approve": {method: "POST", path: "/api/runners/" + f.pending + "/approve",
			body: map[string]any{"projectIds": []string{p}}, scope: "runner_approve:" + f.pending},
		"POST /api/runners/{id}/revoke":       {method: "POST", path: "/api/runners/" + run + "/revoke", scope: "runner_revoke:" + run},
		"POST /api/users":                     {method: "POST", path: "/api/users", body: map[string]string{"login": "dave"}, scope: "user_create:new"},
		"POST /api/users/{id}/disable":        {method: "POST", path: "/api/users/" + carol + "/disable", scope: "user_disable:" + carol},
		"POST /api/users/{id}/enable":         {method: "POST", path: "/api/users/" + carol + "/enable", scope: "user_enable:" + carol},
		"POST /api/users/{id}/reset-password": {method: "POST", path: "/api/users/" + carol + "/reset-password", scope: "user_password_reset:" + carol},
		"PUT /api/agents/bindings/{role}": {method: "PUT", path: "/api/agents/bindings/implementer",
			body: map[string]any{"primary": map[string]string{"agent": "claude"}}, scope: "agent_binding:implementer"},
		"PUT /api/agents/switches/{agent}": {method: "PUT", path: "/api/agents/switches/codex", body: map[string]bool{"enabled": true}, scope: "agent_resume:codex"},
		"PUT /api/integrations/github": {method: "PUT", path: "/api/integrations/github",
			body: map[string]string{"appId": "2", "privateKey": testGitHubKey(f.s.owner.t), "webhookSecret": strings.Repeat("g", 40)}, scope: "integration_secret:github"},
		"PUT /api/integrations/youtrack": {method: "PUT", path: "/api/integrations/youtrack",
			body: map[string]string{"baseUrl": "https://acme.youtrack.cloud", "token": "perm:x.y.z"}, scope: "integration_secret:youtrack"},
		"PUT /api/integrations/youtrack/webhook": {method: "PUT", path: "/api/integrations/youtrack/webhook",
			body: map[string]string{"secret": strings.Repeat("w", 40)}, scope: "integration_secret:youtrack_webhook"},
		stepUpMaintenanceRoute: {method: "PUT", path: "/api/maintenance", body: map[string]any{"enabled": false}, scope: "maintenance:off",
			setup: func(*testing.T) {
				owner.must(200, "PUT", "/api/maintenance", map[string]any{"enabled": true, "reason": "matrix"})
			}},
		"PUT /api/network/assignments": {method: "PUT", path: "/api/network/assignments",
			body: map[string]string{"level": "project", "target": p, "profileId": f.profile}, scope: "network_assignment:project." + p},
		"PUT /api/network/profiles/{id}": {method: "PUT", path: "/api/network/profiles/" + f.profile, body: map[string]string{"name": "Corp 2"}, scope: "network_profile:" + f.profile},
		"PUT /api/network/runner-checks/{id}": {method: "PUT", path: "/api/network/runner-checks/" + run,
			body: map[string]string{"mode": "skip"}, scope: "egress_skip:" + run},
		"PUT /api/network/runner-checks/{id}#unskip": {method: "PUT", path: "/api/network/runner-checks/" + run,
			body: map[string]string{"mode": "check"}, scope: "egress_unskip:" + run,
			setup: func(*testing.T) {
				owner.must(200, "PUT", "/api/network/runner-checks/"+run, map[string]string{"mode": "skip"})
			}},
		"PUT /api/projects/{id}/agents/bindings/{role}": {method: "PUT", path: "/api/projects/" + p + "/agents/bindings/reviewer",
			body: map[string]any{"primary": map[string]string{"agent": "claude"}}, scope: "agent_binding:" + p + ".reviewer"},
		"PUT /api/projects/{id}/agents/switches/{agent}": {method: "PUT", path: "/api/projects/" + p + "/agents/switches/claude",
			body: map[string]bool{"enabled": true}, scope: "agent_switch:" + p + ".claude"},
		"PUT /api/projects/{id}/autonomy": {method: "PUT", path: "/api/projects/" + p + "/autonomy",
			body:  map[string]any{"project": map[string]bool{"start": true, "merge": true}, "acknowledged": []string{"unknown_visibility", "external_tracker"}},
			scope: "autonomy:" + p},
		"PUT /api/projects/{id}/integrations/youtrack": {method: "PUT", path: "/api/projects/" + p + "/integrations/youtrack",
			body: map[string]string{"shortName": "OTHER"}, scope: "youtrack_bind:" + p},
		"PUT /api/projects/{id}/integrations/youtrack/autoplan": {method: "PUT", path: "/api/projects/" + p + "/integrations/youtrack/autoplan",
			body: map[string]bool{"autoPlan": true}, scope: "youtrack_autoplan:" + p},
		"PUT /api/projects/{id}/integrations/youtrack/states": {method: "PUT", path: "/api/projects/" + p + "/integrations/youtrack/states",
			body: map[string]any{"states": map[string]string{"RUNNING": "In Progress"}}, scope: "youtrack_states:" + p},
		"PUT /api/projects/{id}/integrations/youtrack/trigger": {method: "PUT", path: "/api/projects/" + p + "/integrations/youtrack/trigger",
			body: map[string]string{"triggerTag": "go"}, scope: "youtrack_trigger:" + p},
		"PUT /api/projects/{id}/member-starts": {method: "PUT", path: "/api/projects/" + p + "/member-starts", body: map[string]bool{"enabled": true}, scope: "member_starts:" + p},
		"PUT /api/projects/{id}/members/{login}": {method: "PUT", path: "/api/projects/" + p + "/members/carol",
			body: map[string]string{"role": "project_admin"}, scope: "member_role:" + p + ".carol"},
		"PUT /api/projects/{id}/read-access": {method: "PUT", path: "/api/projects/" + p + "/read-access", body: map[string]any{"enabled": true}, scope: "read_access:" + p},
		"PUT /api/projects/{id}/repositories/{repo}": {method: "PUT", path: "/api/projects/" + p + "/repositories/" + r,
			body: map[string]string{"integrationBranch": "next"}, scope: "repository_update:" + p + "." + r},
		"PUT /api/projects/{id}/risk-policy": {method: "PUT", path: "/api/projects/" + p + "/risk-policy", body: map[string]any{"rules": []map[string]any{
			{"category": "paths", "risk": "L3", "patterns": []string{"billing/**"}}}}, scope: "risk_policy:" + p},
		"PUT /api/projects/{id}/youtrack/board/access": {method: "PUT", path: "/api/projects/" + p + "/youtrack/board/access",
			body: map[string]string{"access": "members"}, scope: "board_access:" + p},
		"PUT /api/runners/{id}/resource-policy": {method: "PUT", path: "/api/runners/" + run + "/resource-policy", body: map[string]any{}, scope: "ghrunners_policy:" + run},
		"PUT /api/runners/{id}/critical-apps": {method: "PUT", path: "/api/runners/" + run + "/critical-apps",
			body: map[string]bool{"criticalApps": false}, scope: "ghrunners_critical_apps:" + run},
		"PUT /api/runners/{id}/projects": {method: "PUT", path: "/api/runners/" + run + "/projects", body: map[string]any{"projectIds": []string{p}}, scope: "runner_projects:" + run},
		"PUT /api/tasks/{id}/autonomy":   {method: "PUT", path: "/api/tasks/" + f.task + "/autonomy", body: map[string]bool{"askMe": false}, scope: "autonomy_task:" + f.task},
		"PUT /api/telegram/settings": {method: "PUT", path: "/api/telegram/settings",
			body: map[string]string{"botUsername": "kindev_bot", "appShortName": "app", "botToken": secBotToken}, scope: "integration_secret:telegram"},
	}
}

// AC (KIN-445): every guarded route refuses the Owner without a grant, end to end, with a registered scope and its
// tier; together with the routes guarded elsewhere the matrix covers every guarded route and every registered action.
func TestStepUpBypassMatrixEndToEnd(t *testing.T) {
	t.Parallel()
	f := newStepUpMatrixFixture(t)
	cases := f.cases()
	reached := map[string]bool{}
	covered := map[string]bool{}
	for route := range cases {
		route, _, _ = strings.Cut(route, "#")
		covered[route] = true
		if _, ok := guardedRoutes[route]; !ok {
			t.Errorf("matrix case %q is not a guarded route: remove it", route)
		}
	}
	tests := map[string]map[string]*ast.FuncDecl{}
	testFunc := func(ref string) *ast.FuncDecl {
		dir, name, _ := strings.Cut(ref, " ")
		if tests[dir] == nil {
			tests[dir] = testFuncs(t, filepath.Join(repoRoot(t), filepath.FromSlash(dir)))
		}
		return tests[dir][name]
	}
	testExists := func(ref string) bool { return testFunc(ref) != nil }
	for route, e := range stepUpGuardedElsewhere {
		if covered[route] {
			t.Errorf("route %q is in the matrix and guarded elsewhere: keep one", route)
		}
		if _, ok := guardedRoutes[route]; !ok {
			t.Errorf("route %q guarded elsewhere is not a guarded route: remove it", route)
		}
		recorded := map[string]map[string]bool{} // route -> action -> recorded by one of the tests
		for _, ref := range e.tests {
			fn := testFunc(ref)
			if fn == nil {
				t.Errorf("route %q: test %s does not exist", route, ref)
				continue
			}
			for r, actions := range coversCalls(t, fn) {
				if recorded[r] == nil {
					recorded[r] = map[string]bool{}
				}
				for _, a := range actions {
					recorded[r][a] = true
					if o, ok := stepUpGuardedElsewhere[r]; !ok || !slices.Contains(o.tests, ref) || !slices.Contains(o.actions, a) {
						t.Errorf("test %s records %q with action %q, which stepUpGuardedElsewhere does not list for it", ref, r, a)
					}
				}
			}
		}
		// The tests must record what they prove (KIN-462): a stepuptest.Covers call for this route and each action.
		for _, a := range e.actions {
			if !recorded[route][a] {
				t.Errorf("route %q: none of %v records stepuptest.Covers(t, %q, \"%s:…\")", route, e.tests, route, a)
			}
		}
		covered[route] = true
		for _, a := range e.actions {
			reached[a] = true
		}
	}
	// A Covers call anywhere must name a guarded route that this matrix covers (a typo would otherwise pass unseen).
	for _, c := range allCoversCalls(t) {
		if _, ok := guardedRoutes[c.route]; !ok {
			t.Errorf("%s: stepuptest.Covers names %q, which is not a guarded route", c.pos, c.route)
		}
	}
	for _, route := range slices.Sorted(maps.Keys(guardedRoutes)) {
		if !covered[route] {
			t.Errorf("guarded route %q has no case in the step-up matrix and no test named in stepUpGuardedElsewhere", route)
		}
	}

	// Order matters, because the cases share one server and a setup hook changes its state for the rest of the run:
	// the cases run sorted by key, so a "#variant" runs right after its base case (the base sees the state before the
	// variant's setup, e.g. "runner-checks/{id}" is refused before "#unskip" sets the skip with a grant), and the
	// maintenance case runs last because switching maintenance on pauses every other change. A setup hook may use a
	// grant (must confirms and retries); the case's own request is still sent without one. Only a dangerous grant, which
	// the setup's request uses up, so none is left over: a sensitive grant would stay reusable for 5 minutes and
	// cover the later cases of its family.
	keys := slices.DeleteFunc(slices.Sorted(maps.Keys(cases)), func(k string) bool { return k == stepUpMaintenanceRoute })
	for _, key := range append(keys, stepUpMaintenanceRoute) {
		c := cases[key]
		sc, err := identity.NewStepUpScope(c.scope)
		if err != nil {
			t.Errorf("%s: expected scope %q is not registered: %v", key, c.scope, err)
			continue
		}
		reached[sc.Action()] = true
		if c.setup != nil {
			c.setup(t)
		}
		client := f.s.owner
		if c.hdr != nil {
			client = &secClient{t: t, base: client.base, c: client.c, hdr: c.hdr}
		}
		r := client.call(c.method, c.path, c.body)
		methods, _ := r.body["methods"].([]any)
		if r.code != 403 || r.body["error"] != "step_up_required" || r.body["scope"] != c.scope ||
			r.body["tier"] != string(sc.Tier()) || len(methods) == 0 {
			t.Errorf("%s (%s %s) without a grant = %d %s, want 403 step_up_required %s (%s)", key, c.method, c.path,
				r.code, r.raw, c.scope, sc.Tier())
		}
	}

	for _, action := range identity.StepUpActions() {
		if reached[action] {
			continue
		}
		ref, ok := stepUpActionsWithoutRoute[action]
		switch {
		case !ok:
			t.Errorf("registered step-up action %q guards no route of the matrix", action)
		case !testExists(ref):
			t.Errorf("step-up action %q: test %s does not exist", action, ref)
		}
	}
}

// repoRoot is the module root (the directory with go.mod), found upwards from the test's working directory.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the working directory")
		}
		dir = parent
	}
}

// testFuncs are the Test functions of the _test.go files in dir, by name.
func testFuncs(t *testing.T, dir string) map[string]*ast.FuncDecl {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no test files in %s: %v", dir, err)
	}
	out := map[string]*ast.FuncDecl{}
	for _, name := range files {
		for _, fn := range parseTestFile(t, name).Decls {
			if fn, ok := fn.(*ast.FuncDecl); ok && fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test") {
				out[fn.Name.Name] = fn
			}
		}
	}
	return out
}

func parseTestFile(t *testing.T, name string) *ast.File {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// coverCall is one stepuptest.Covers(t, route, scope) call in a test source.
type coverCall struct{ route, action, pos string }

// coversIn lists the Covers calls under n. Their route and scope must be string literals: a computed argument
// cannot be checked statically, so it is reported as an error.
func coversIn(t *testing.T, fset *token.FileSet, n ast.Node) []coverCall {
	t.Helper()
	var out []coverCall
	ast.Inspect(n, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "Covers" {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "stepuptest" {
			return true
		}
		pos := fset.Position(call.Pos()).String()
		lit := func(i int) string {
			if len(call.Args) != 3 {
				return ""
			}
			b, ok := call.Args[i].(*ast.BasicLit)
			if !ok || b.Kind != token.STRING {
				return ""
			}
			s, _ := strconv.Unquote(b.Value)
			return s
		}
		route, scope := lit(1), lit(2)
		if route == "" || scope == "" {
			t.Errorf("%s: stepuptest.Covers needs the route and the scope as string literals", pos)
			return true
		}
		action, _, _ := strings.Cut(scope, ":")
		out = append(out, coverCall{route, action, pos})
		return true
	})
	return out
}

// coversCalls are the actions a test function records, by route.
func coversCalls(t *testing.T, fn *ast.FuncDecl) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	// fn comes from a file parsed with its own FileSet, so positions are not needed here.
	for _, c := range coversIn(t, token.NewFileSet(), fn) {
		out[c.route] = append(out[c.route], c.action)
	}
	return out
}

// allCoversCalls are the Covers calls of every test file of the module.
func allCoversCalls(t *testing.T) []coverCall {
	t.Helper()
	root := repoRoot(t)
	var out []coverCall
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(src), "stepuptest.Covers") {
				return err
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			out = append(out, coversIn(t, fset, f)...)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

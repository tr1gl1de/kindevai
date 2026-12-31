package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/pem"
	"fmt"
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

	identityhttp "github.com/tr1gl1de/kindevai/internal/identity/adapters/httpapi"

	approvalsdomain "github.com/tr1gl1de/kindevai/internal/approvals/domain"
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
// relative to the repository root) and the scope actions those tests prove; reason says why the served matrix cannot
// reach the guard. Each named test sends the request without a grant and passes the answer to stepuptest.Covers, which
// asserts 403 step_up_required with the exact scope; the matrix checks the call in the test source (see
// TestStepUpBypassMatrixEndToEnd): the tests live in other packages, which run in other binaries, so only the source
// is common ground. A route needs a recording for each action.
var stepUpGuardedElsewhere = map[string]struct {
	tests   []string
	actions []string
	reason  string
}{
	"DELETE /api/auth/passkeys/{id}": {[]string{"internal/identity/adapters/httpapi TestPasskeyRevokeFromMiniAppNeedsStepUp"}, []string{"passkey"},
		"asks only a Telegram Mini App session, which the served binary cannot open (it has no Telegram bot)"},
	"DELETE /api/auth/sessions/{id}": {[]string{"internal/identity/adapters/httpapi TestSessionsRevokeFromMiniAppNeedsStepUp"}, []string{"sessions"},
		"asks only a Telegram Mini App session, which the served binary cannot open (it has no Telegram bot)"},
	"DELETE /api/telegram/link": {[]string{"internal/identity/adapters/httpapi TestTelegramUnlinkNeedsStepUp"}, []string{"telegram"},
		"needs a linked Telegram account (a Telegram bot)"},
	"POST /api/approvals/{id}/approve": {[]string{"internal/approvals/adapters/httpapi TestApprovingL2PlanNeedsStepUp",
		"internal/approvals/adapters/httpapi TestApprovingL3PlanNeedsItsOwnStepUp"}, []string{"approval", "approval_critical"},
		"needs an L2/L3 plan awaiting approval, which an agent run submits"},
	"POST /api/tasks/{id}/decisions/{decision}/answer": {[]string{"internal/workflow/adapters/httpapi TestAnsweringADecisionOfAnL2TaskNeedsStepUp"},
		[]string{"decision", "decision_critical"}, "needs an L2/L3 task whose agent asked for a decision, which a runner's report submits"},
	"POST /api/auth/passkeys/register/begin": {[]string{"internal/identity/adapters/httpapi TestPasskeyRegistrationAcceptsAStepUpGrant"}, []string{"passkey"},
		"asks only once the sign-in is older than the recent-sign-in window, which needs a controlled clock"},
	"POST /api/auth/password": {[]string{"cmd/ai-platform TestSignInSecurityStepUpAndLastMethodGuard"}, []string{"account"},
		"asks only a passwordless account (two passkeys and a WebAuthn authenticator): its own served test builds that"},
	"POST /api/auth/sessions/revoke-others": {[]string{"internal/identity/adapters/httpapi TestSessionsRevokeFromMiniAppNeedsStepUp"}, []string{"sessions"},
		"asks only a Telegram Mini App session, which the served binary cannot open (it has no Telegram bot)"},
	"POST /api/ghrunners": {[]string{"internal/ghrunners/adapters/httpapi TestPublicDindAPI", "internal/ghrunners/adapters/httpapi TestDeployAndOversubscription"},
		[]string{"ghrunners_host_socket", "ghrunners_public_dind"}, "the public-repository dind scope needs a public GitHub repository and GitHub runner nodes"},
	"POST /api/ghrunners/{id}/{op}": {[]string{"internal/ghrunners/adapters/httpapi TestPublicDindAPI", "internal/ghrunners/adapters/httpapi TestOperationsLockAndStepUp"},
		[]string{"ghrunner_force_stop", "ghrunner_public_dind"}, "the public-repository dind scope needs a public GitHub repository and GitHub runner nodes"},
	"POST /api/provisioning/jobs/{id}/confirm": {[]string{"cmd/ai-platform TestProvisioningEndToEndKeepsSecretsOut"}, []string{"provision"},
		"needs a job awaiting confirmation on an SSH host: its own served test runs a fake host"},
	"POST /api/runners/agent-update": {[]string{"internal/runners/adapters/httpapi TestAgentUpdateBulkAPI"}, []string{"agent_update"},
		"a development build has no release to update to and refuses first"},
	"POST /api/runners/{id}/agent-update": {[]string{"internal/runners/adapters/httpapi TestAgentUpdateAPI"}, []string{"agent_update"},
		"a development build has no release to update to and refuses first"},
	"POST /api/runners/{id}/clis/{cli}/install": {[]string{"internal/runners/adapters/httpapi TestCLIInstallAPI"}, []string{"cli_install"},
		"needs a runner that is online and reports the cli-install capability"},
	"POST /api/runners/{id}/mirrors/prune": {[]string{"internal/runners/adapters/httpapi TestPruneMirrorsAPINeedsOwnerOnlineRunnerAndStepUp"},
		[]string{"mirrors_prune"}, "needs an online runner"},
	"POST /api/telegram/link/web": {[]string{"internal/identity/adapters/httpapi TestLinkTelegramFromWebsiteWithStepUpGrant"}, []string{"telegram"},
		"needs a passwordless account and a Telegram bot"},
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
	mergeTask                                      string // blocked on CI by the case that needs it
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
	f.mergeTask = nestedID(t, s.owner.must(201, "POST", "/api/tasks", map[string]string{"projectId": f.project, "title": "Blocked on CI"}), "task")
	return f
}

// blockOnCI puts the task into the state merge-without-ci acts on (BLOCKED on CI), which the API reaches only through
// a real CI run: the served test binary has none, so the row is set directly.
func (f *stepUpMatrixFixture) blockOnCI(t *testing.T, task string) {
	t.Helper()
	d, err := sql.Open("sqlite", "file:"+filepath.Join(f.s.dir, "db", "platform.db")+"?_pragma=busy_timeout(10000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Close() }()
	if _, err := d.ExecContext(t.Context(), "UPDATE tasks SET state = 'BLOCKED', block_reason = 'ci', blocked_from = 'VERIFYING' WHERE id = ?", task); err != nil {
		t.Fatal(err)
	}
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
		"POST /api/tasks/{id}/merge-without-ci": {method: "POST", path: "/api/tasks/" + f.mergeTask + "/merge-without-ci", body: map[string]bool{"confirm": true},
			scope: "merge_without_ci:" + f.mergeTask, setup: func(t *testing.T) { f.blockOnCI(t, f.mergeTask) }},
		"POST /api/mcp/tokens": {method: "POST", path: "/api/mcp/tokens",
			body: map[string]any{"name": "laptop", "mode": "act", "allProjects": true}, scope: identityhttp.MCPTokenScope},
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
		"PUT /api/projects/{id}/risk-policy": {method: "PUT", path: "/api/projects/" + p + "/risk-policy", body: map[string]any{"version": approvalsdomain.DefaultPolicy().Version(false), "rules": []map[string]any{
			{"category": "paths", "risk": "L3", "patterns": []string{"billing/**"}}}}, scope: "risk_policy:" + p},
		"POST /api/projects/{id}/risk-policy/reset": {method: "POST", path: "/api/projects/" + p + "/risk-policy/reset",
			body: map[string]string{"version": approvalsdomain.DefaultPolicy().Version(false), "defaultsVersion": approvalsdomain.DefaultPolicy().Version(false)}, scope: "risk_policy:" + p},
		"PUT /api/projects/{id}/youtrack/board/access": {method: "PUT", path: "/api/projects/" + p + "/youtrack/board/access",
			body: map[string]string{"access": "members"}, scope: "board_access:" + p},
		"PUT /api/runners/{id}/resource-policy": {method: "PUT", path: "/api/runners/" + run + "/resource-policy", body: map[string]any{}, scope: "ghrunners_policy:" + run},
		"PUT /api/runners/{id}/critical-apps": {method: "PUT", path: "/api/runners/" + run + "/critical-apps",
			body: map[string]bool{"criticalApps": false}, scope: "ghrunners_critical_apps:" + run},
		"PUT /api/runners/{id}/projects": {method: "PUT", path: "/api/runners/" + run + "/projects", body: map[string]any{"projectIds": []string{p}}, scope: "runner_projects:" + run},
		"PUT /api/tasks/{id}/autonomy":   {method: "PUT", path: "/api/tasks/" + f.task + "/autonomy", body: map[string]bool{"askMe": false}, scope: "autonomy_task:" + f.task},
		"PUT /api/telegram/connection": {method: "PUT", path: "/api/telegram/connection",
			body: map[string]string{"updateMode": "always", "proxyUrl": "socks5://proxy.example:1080"}, scope: "integration_secret:telegram"},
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
	seen := map[string]bool{}
	report := func(format string, args ...any) {
		if msg := fmt.Sprintf(format, args...); !seen[msg] {
			seen[msg] = true
			t.Error(msg)
		}
	}
	tests := map[string]map[string]testFn{}
	testFunc := func(ref string) (testFn, bool) {
		dir, name, _ := strings.Cut(ref, " ")
		if tests[dir] == nil {
			tests[dir] = testFuncs(t, filepath.Join(repoRoot(t), filepath.FromSlash(dir)))
		}
		fn, ok := tests[dir][name]
		return fn, ok
	}
	testExists := func(ref string) bool { _, ok := testFunc(ref); return ok }
	for route, e := range stepUpGuardedElsewhere {
		if covered[route] {
			t.Errorf("route %q is in the matrix and guarded elsewhere: keep one", route)
		}
		if _, ok := guardedRoutes[route]; !ok {
			t.Errorf("route %q guarded elsewhere is not a guarded route: remove it", route)
		}
		if strings.TrimSpace(e.reason) == "" {
			report("route %q guarded elsewhere has no reason: say why the matrix cannot reach its guard", route)
		}
		recorded := map[string]map[string]bool{} // route -> action -> recorded by one of the tests
		for _, ref := range e.tests {
			fn, ok := testFunc(ref)
			if !ok {
				t.Errorf("route %q: test %s does not exist", route, ref)
				continue
			}
			for r, calls := range coversCalls(report, fn) {
				if recorded[r] == nil {
					recorded[r] = map[string]bool{}
				}
				for _, c := range calls {
					recorded[r][c.action] = true
					if o, ok := stepUpGuardedElsewhere[r]; !ok || !slices.Contains(o.tests, ref) || !slices.Contains(o.actions, c.action) {
						report("%s: test %s records %q with action %q, which stepUpGuardedElsewhere does not list for it", c.pos, ref, r, c.action)
					}
				}
			}
		}
		// The tests must record what they prove (KIN-462): a stepuptest.Covers call for this route and each action.
		for _, a := range e.actions {
			if !recorded[route][a] {
				report("route %q (%s): none of %v records stepuptest.Covers(t, %q, \"%s:…\", …)", route, e.reason, e.tests, route, a)
			}
		}
		covered[route] = true
		for _, a := range e.actions {
			reached[a] = true
		}
	}
	// A Covers call anywhere must name a guarded route that this matrix covers (a typo would otherwise pass unseen).
	for _, c := range allCoversCalls(t, report) {
		if _, ok := guardedRoutes[c.route]; !ok {
			report("%s: stepuptest.Covers names %q, which is not a guarded route", c.pos, c.route)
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

// reporter records a problem found while reading the sources; the same one is reported once.
type reporter func(format string, args ...any)

// testFn is a Test function with the file set its positions belong to.
type testFn struct {
	decl *ast.FuncDecl
	fset *token.FileSet
}

// testFuncs are the Test functions of the _test.go files in dir, by name. A name declared twice (the package and its
// external test package may both declare one) is ambiguous for "<dir> <Name>" and fails.
func testFuncs(t *testing.T, dir string) map[string]testFn {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*_test.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no test files in %s: %v", dir, err)
	}
	out := map[string]testFn{}
	for _, name := range files {
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			if fn, ok := d.(*ast.FuncDecl); ok && isTestFunc(fn) {
				if prev, dup := out[fn.Name.Name]; dup {
					t.Errorf("%s: test %s is declared twice (also at %s): a hatch reference to it is ambiguous", dir,
						fn.Name.Name, prev.fset.Position(prev.decl.Pos()))
				}
				out[fn.Name.Name] = testFn{fn, fset}
			}
		}
	}
	return out
}

func isTestFunc(fn *ast.FuncDecl) bool {
	return fn.Recv == nil && strings.HasPrefix(fn.Name.Name, "Test")
}

// coverCall is one stepuptest.Covers / CoversError call in a test source.
type coverCall struct{ route, action, pos string }

func isCovers(n ast.Node) (*ast.CallExpr, bool) {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return nil, false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || (sel.Sel.Name != "Covers" && sel.Sel.Name != "CoversError") {
		return nil, false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return call, ok && pkg.Name == "stepuptest"
}

// scopeAction is the action of a scope argument: a string literal "<action>:<target>", or a concatenation that starts
// with the literal "<action>:" (the target is computed). Anything else cannot be read statically.
func scopeAction(e ast.Expr) (string, bool) {
	for {
		b, ok := e.(*ast.BinaryExpr)
		if !ok || b.Op != token.ADD {
			break
		}
		e = b.X
		if _, isLit := e.(*ast.BasicLit); isLit {
			l, _ := strconv.Unquote(e.(*ast.BasicLit).Value)
			a, ok := strings.CutSuffix(l, ":")
			return a, ok && a != ""
		}
	}
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	l, _ := strconv.Unquote(lit.Value)
	a, target, found := strings.Cut(l, ":")
	return a, found && a != "" && target != ""
}

// coversIn lists the Covers calls of one function. In a Test function only calls that are statements of its body or of
// a t.Run body count, and not when the function skips: a call under an if/for/switch, in a closure that may never run
// or after a skip would record coverage nothing proved. Every other call is reported once, with its position.
func coversIn(report reporter, fset *token.FileSet, fn *ast.FuncDecl) []coverCall {
	valid := map[*ast.CallExpr]bool{}
	skips := false
	var scan func(stmts []ast.Stmt)
	scan = func(stmts []ast.Stmt) {
		for _, st := range stmts {
			es, ok := st.(*ast.ExprStmt)
			if !ok {
				continue
			}
			call, ok := es.X.(*ast.CallExpr)
			if !ok {
				continue
			}
			if _, ok := isCovers(call); ok {
				valid[call] = true
			}
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Run" && len(call.Args) == 2 {
				if lit, ok := call.Args[1].(*ast.FuncLit); ok {
					scan(lit.Body.List)
				}
			}
		}
	}
	if isTestFunc(fn) && fn.Body != nil {
		scan(fn.Body.List)
	}
	ast.Inspect(fn, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && (sel.Sel.Name == "Skip" || sel.Sel.Name == "Skipf" || sel.Sel.Name == "SkipNow") {
				skips = true
			}
		}
		return true
	})
	var out []coverCall
	ast.Inspect(fn, func(n ast.Node) bool {
		call, ok := isCovers(n)
		if !ok {
			return true
		}
		pos := fset.Position(call.Pos()).String()
		want := 5
		if call.Fun.(*ast.SelectorExpr).Sel.Name == "CoversError" {
			want = 6
		}
		var route string
		if len(call.Args) == want {
			if b, ok := call.Args[1].(*ast.BasicLit); ok && b.Kind == token.STRING {
				route, _ = strconv.Unquote(b.Value)
			}
		}
		action, okScope := "", false
		if len(call.Args) == want {
			action, okScope = scopeAction(call.Args[2])
		}
		switch {
		case !valid[call]:
			report("%s: stepuptest.Covers must be a statement of the test function or of a t.Run body (not under if/for/switch or in a helper)", pos)
		case skips:
			report("%s: stepuptest.Covers in a test that calls Skip: the call may never run", pos)
		case route == "" || !okScope:
			report("%s: stepuptest.Covers needs the route as a string literal and the scope as a literal or \"action:\" + expression", pos)
		default:
			out = append(out, coverCall{route, action, pos})
		}
		return true
	})
	return out
}

// coversCalls are the calls a test function records, by route.
func coversCalls(report reporter, fn testFn) map[string][]coverCall {
	out := map[string][]coverCall{}
	for _, c := range coversIn(report, fn.fset, fn.decl) {
		out[c.route] = append(out[c.route], c)
	}
	return out
}

// allCoversCalls are the Covers calls of every test file of the module (any function, so a call in a helper is seen).
func allCoversCalls(t *testing.T, report reporter) []coverCall {
	t.Helper()
	root := repoRoot(t)
	var out []coverCall
	for _, top := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
				return err
			}
			if filepath.Base(filepath.Dir(path)) == "stepuptest" { // the helper's own tests call it with bad answers on purpose
				return nil
			}
			src, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(src), "stepuptest.") {
				return err
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			for _, d := range f.Decls {
				if fn, ok := d.(*ast.FuncDecl); ok && fn.Body != nil {
					out = append(out, coversIn(report, fset, fn)...)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

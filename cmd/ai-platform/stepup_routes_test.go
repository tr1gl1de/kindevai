package main

import (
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
)

// KIN-441: every state-changing route of the Control Plane is either guarded by a step-up (guardedRoutes) or
// explicitly allowed without one (unguardedRoutes, with the reason). A new POST/PUT/PATCH/DELETE route, or one
// registered without a method, fails TestEveryStateChangingRouteIsClassified until someone decides which it is.

// guardedRoutes ask for a step-up (always, or under the condition named).
var guardedRoutes = map[string]string{
	"DELETE /api/agents/bindings/{role}":                    "agent_binding, sensitive (KIN-452)",
	"DELETE /api/auth/passkeys/{id}":                        "Mini App session: passkey:revoke (KIN-177)",
	"DELETE /api/auth/sessions/{id}":                        "Mini App session: sessions:revoke (KIN-176)",
	"DELETE /api/ghrunners/{id}":                            "ghrunner_remove (KIN-214)",
	"DELETE /api/integrations/github":                       "integration_remove (KIN-441)",
	"DELETE /api/integrations/youtrack":                     "integration_remove (KIN-441)",
	"DELETE /api/integrations/youtrack/users/{user}":        "youtrack_user_unlink (KIN-452)",
	"DELETE /api/integrations/youtrack/webhook":             "integration_secret (KIN-441)",
	"DELETE /api/network/profiles/{id}":                     "network_profile_delete (KIN-452)",
	"DELETE /api/projects/{id}/agents/bindings/{role}":      "agent_binding, sensitive (KIN-452)",
	"DELETE /api/projects/{id}/members/{login}":             "member_role (KIN-441)",
	"DELETE /api/projects/{id}/repositories/{repo}":         "repository_remove (KIN-441)",
	"DELETE /api/telegram/link":                             "telegram:unlink (KIN-452)",
	"POST /api/approvals/{id}/approve":                      "approval / approval_critical at L2/L3 (KIN-441)",
	"POST /api/audit/review/revoke":                         "review:revoke_all (KIN-199)",
	"POST /api/auth/passkeys/register/begin":                "password or passkey:register (KIN-171)",
	"POST /api/auth/password":                               "first password: account:password (KIN-170)",
	"POST /api/auth/sessions/revoke-others":                 "Mini App session: sessions:revoke (KIN-176)",
	"POST /api/ghrunners":                                   "host-socket / public dind deploy (KIN-214)",
	"POST /api/ghrunners/bulk":                              "bulk force-stop/remove (KIN-214)",
	"POST /api/ghrunners/{id}/{op}":                         "force-stop, public dind start (KIN-214)",
	"POST /api/integrations/github/manifest":                "github_app (KIN-280)",
	"POST /api/integrations/youtrack/users":                 "youtrack_user_link (KIN-452)",
	"POST /api/invitations":                                 "invitation_create (KIN-451/452)",
	"POST /api/invitations/{id}/revoke":                     "invitation_revoke (KIN-451/452)",
	"POST /api/member-starts/notice":                        "member_starts_notice (KIN-384)",
	"POST /api/network/profiles":                            "network_profile:new (KIN-452)",
	"POST /api/projects/{id}/agent-settings/approvals":      "agent_settings_widen (KIN-425)",
	"POST /api/projects/{id}/repositories":                  "repository_add (KIN-441)",
	"POST /api/projects/{id}/repositories/batch":            "repository_add (KIN-441)",
	"POST /api/provisioning/jobs/{id}/confirm":              "provision (KIN-210)",
	"POST /api/runners/agent-update":                        "agent_update (KIN-232)",
	"POST /api/runners/enrollment-tokens":                   "enrollment_token (KIN-441)",
	"POST /api/runners/enrollment-tokens/{id}/revoke":       "enrollment_token_revoke (KIN-441)",
	"POST /api/runners/{id}/agent-update":                   "agent_update (KIN-232)",
	"POST /api/runners/{id}/approve":                        "runner_approve (KIN-441)",
	"POST /api/runners/{id}/clis/{cli}/install":             "cli_install (KIN-290)",
	"POST /api/runners/{id}/mirrors/prune":                  "mirrors_prune (KIN-168)",
	"POST /api/runners/{id}/revoke":                         "runner_revoke (KIN-441)",
	"POST /api/tasks/{id}/merge-without-ci":                 "merge_without_ci (KIN-441)",
	"POST /api/telegram/link/web":                           "passwordless account: telegram:link (KIN-173)",
	"POST /api/users":                                       "user_create (KIN-441)",
	"POST /api/users/{id}/disable":                          "user_disable (KIN-441)",
	"POST /api/users/{id}/enable":                           "user_enable (KIN-441)",
	"POST /api/users/{id}/reset-password":                   "user_password_reset (KIN-441)",
	"PUT /api/agents/bindings/{role}":                       "agent_binding, sensitive (KIN-452)",
	"PUT /api/agents/switches/{agent}":                      "agent_resume when turning on (lifts an emergency stop) (KIN-452)",
	"PUT /api/integrations/github":                          "integration_secret (KIN-441)",
	"PUT /api/integrations/youtrack":                        "integration_secret (KIN-441)",
	"PUT /api/integrations/youtrack/webhook":                "integration_secret (KIN-441)",
	"PUT /api/maintenance":                                  "maintenance:off when lifting (KIN-452)",
	"PUT /api/network/assignments":                          "network_assignment (KIN-452)",
	"PUT /api/network/profiles/{id}":                        "network_profile (KIN-452)",
	"PUT /api/network/runner-checks/{id}":                   "egress_skip / egress_unskip (KIN-289)",
	"PUT /api/projects/{id}/agents/bindings/{role}":         "agent_binding, sensitive (KIN-452)",
	"PUT /api/projects/{id}/agents/switches/{agent}":        "agent_switch when turning on, sensitive (KIN-452)",
	"PUT /api/projects/{id}/autonomy":                       "autonomy when loosening (KIN-291)",
	"PUT /api/projects/{id}/integrations/youtrack":          "youtrack_bind when linking, board_access when opening the board (KIN-452)",
	"PUT /api/projects/{id}/integrations/youtrack/autoplan": "youtrack_autoplan when turning on, sensitive (KIN-452)",
	"PUT /api/projects/{id}/integrations/youtrack/states":   "youtrack_states, sensitive (KIN-452)",
	"PUT /api/projects/{id}/integrations/youtrack/trigger":  "youtrack_trigger when changed, sensitive (KIN-452)",
	"PUT /api/projects/{id}/member-starts":                  "member_starts when allowing (KIN-384)",
	"PUT /api/projects/{id}/members/{login}":                "member_role (KIN-441)",
	"PUT /api/projects/{id}/read-access":                    "read_access (KIN-329)",
	"PUT /api/projects/{id}/repositories/{repo}":            "repository_update (KIN-441)",
	"PUT /api/projects/{id}/risk-policy":                    "risk_policy (KIN-441)",
	"PUT /api/projects/{id}/youtrack/board/access":          "board_access when opening to members (KIN-452)",
	"PUT /api/runners/{id}/resource-policy":                 "ghrunners_policy when it weakens the protection, sensitive (KIN-452)",
	"PUT /api/runners/{id}/critical-apps":                   "ghrunners_critical_apps when clearing a set mark (KIN-452)",
	"PUT /api/runners/{id}/projects":                        "runner_projects (KIN-441)",
	"PUT /api/tasks/{id}/autonomy":                          "autonomy_task when loosening (KIN-291)",
	"PUT /api/telegram/settings":                            "integration_secret with a new bot token (KIN-441)",
}

// unguardedRoutes change state without a step-up: sign-in, setup and confirmation flows, routine work on tasks and
// issues, authenticated machine endpoints, settings that only narrow, the emergency stop and capacity settings
// (KIN-452: each with its reason).
var unguardedRoutes = map[string]string{
	"/":                            "no method: sign-in, setup or static routing",
	"/.well-known/":                "no method: sign-in, setup or static routing",
	"/.well-known/change-password": "no method: sign-in, setup or static routing",
	"/api/":                        "no method: sign-in, setup or static routing",
	"/api/auth/login":              "no method: sign-in, setup or static routing",
	"/api/auth/logout":             "no method: sign-in, setup or static routing",
	"/api/auth/me":                 "no method: sign-in, setup or static routing",
	"/api/auth/session":            "no method: sign-in, setup or static routing",
	"/api/auth/step-up":            "no method: sign-in, setup or static routing",
	"/api/auth/step-up/{id}":       "no method: sign-in, setup or static routing",
	"/api/health":                  "no method: sign-in, setup or static routing",
	"/api/setup":                   "no method: sign-in, setup or static routing",
	"/api/setup/status":            "no method: sign-in, setup or static routing",
	"DELETE /api/auth/password":    "routine",
	"DELETE /api/integrations/github/manifest":                "routine",
	"DELETE /api/issues/{key}":                                "routine",
	"DELETE /api/issues/{key}/attachments/{id}":               "routine",
	"DELETE /api/issues/{key}/comments/{commentId}":           "routine",
	"DELETE /api/issues/{key}/links":                          "routine",
	"DELETE /api/projects/{id}/labels/{labelId}":              "routine",
	"DELETE /api/runners/{id}/terminal/sessions/{session}":    "routine",
	"DELETE /api/tasks/{id}/artifacts/{art}":                  "routine",
	"DELETE /api/tasks/{id}/artifacts/{art}/shares/{share}":   "routine",
	"DELETE /api/tasks/{id}/discussion/attachments/{att}":     "routine",
	"DELETE /api/tasks/{id}/files/{att}":                      "routine",
	"PATCH /api/auth/passkeys/{id}":                           "routine",
	"PATCH /api/ghrunners/{id}":                               "routine",
	"PATCH /api/issues/{key}":                                 "routine",
	"PATCH /api/issues/{key}/comments/{commentId}":            "routine",
	"PATCH /api/projects/{id}/labels/{labelId}":               "routine",
	"POST /api/agents/cooldowns/{runner}/{agent}/ready":       "routine",
	"POST /api/agents/switches/{agent}/emergency-stop":        "safety brake: it only stops a CLI and must never wait for a step-up; turning the CLI on again is guarded (KIN-452)",
	"POST /api/alerts/{id}/analysis-task":                     "routine",
	"POST /api/alerts/{id}/{action}":                          "routine",
	"POST /api/approvals/{id}/reject":                         "routine",
	"POST /api/auth/passkeys/login/begin":                     "routine",
	"POST /api/auth/passkeys/login/finish":                    "routine",
	"POST /api/auth/passkeys/register/finish":                 "routine",
	"POST /api/auth/recover":                                  "routine",
	"POST /api/auth/recover/preview":                          "routine",
	"POST /api/auth/recover/passkey/begin":                    "recovery link from the host shell (KIN-443)",
	"POST /api/auth/recover/passkey/finish":                   "recovery link from the host shell (KIN-443)",
	"POST /api/auth/telegram-web/login":                       "routine",
	"POST /api/ghrunners/{id}/logs":                           "routine",
	"POST /api/github/repositories/refresh":                   "routine",
	"POST /api/integrations/github/check":                     "routine",
	"POST /api/integrations/github/manifest/return":           "routine",
	"POST /api/integrations/youtrack/check":                   "routine",
	"POST /api/integrations/youtrack/projects/refresh":        "routine",
	"POST /api/invitations/accept":                            "routine",
	"POST /api/invitations/preview":                           "routine",
	"POST /api/issues/{key}/attachments":                      "routine",
	"POST /api/issues/{key}/comments":                         "routine",
	"POST /api/issues/{key}/links":                            "routine",
	"POST /api/issues/{key}/move":                             "routine",
	"POST /api/issues/{key}/run":                              "routine",
	"POST /api/messaging/{box}/dead/{id}/retry":               "routine",
	"POST /api/network/runner-checks/{id}/recheck":            "routine",
	"POST /api/network/tests":                                 "routine",
	"POST /api/projects":                                      "routine",
	"POST /api/projects/{id}/agent-settings/approvals/revoke": "revoking an approval only narrows (KIN-425)",
	"POST /api/projects/{id}/issues":                          "routine",
	"POST /api/projects/{id}/labels":                          "routine",
	"POST /api/projects/{id}/repositories/{repo}/branch":      "routine",
	"POST /api/projects/{id}/repositories/{repo}/sync":        "routine",
	"POST /api/projects/{id}/tracker/import/cancel":           "routine",
	"POST /api/projects/{id}/tracker/import/preview":          "routine",
	"POST /api/projects/{id}/tracker/import/start":            "routine",
	"POST /api/projects/{id}/youtrack/board/refresh":          "routine",
	"POST /api/projects/{id}/youtrack/issues/{issue}/move":    "routine",
	"POST /api/projects/{id}/youtrack/issues/{issue}/run":     "routine",
	"POST /api/projects/{id}/youtrack/runs":                   "routine",
	"POST /api/provisioning/hostkey":                          "routine",
	"POST /api/provisioning/jobs":                             "routine",
	"POST /api/provisioning/jobs/{id}/cancel":                 "routine",
	"POST /api/provisioning/known-hosts":                      "routine",
	"POST /api/provisioning/known-hosts/forget":               "routine",
	"POST /api/runners/{id}/disable":                          "routine",
	"POST /api/runners/{id}/enable":                           "routine",
	"POST /api/runners/{id}/usage/refresh":                    "routine",
	"POST /api/setup/guide/dismiss":                           "routine",
	"POST /api/setup/sample-task":                             "routine",
	"POST /api/tasks":                                         "routine",
	"POST /api/tasks/{id}/artifacts/{art}/shares":             "routine",
	"POST /api/tasks/{id}/cancel":                             "routine",
	"POST /api/tasks/{id}/chat/messages":                      "routine",
	"POST /api/tasks/{id}/chat/messages/{msg}/cancel":         "routine",
	"POST /api/tasks/{id}/chat/messages/{msg}/retry":          "routine",
	"POST /api/tasks/{id}/discussion/attachments":             "routine",
	"POST /api/tasks/{id}/discussion/messages":                "routine",
	"POST /api/tasks/{id}/discussion/messages/{msg}/retry":    "routine",
	"POST /api/tasks/{id}/discussion/messages/{msg}/cancel":   "routine",
	"POST /api/tasks/{id}/files":                              "routine",
	"POST /api/tasks/{id}/mock-run":                           "routine",
	"POST /api/tasks/{id}/notes":                              "routine",
	"POST /api/tasks/{id}/plan":                               "routine",
	"POST /api/tasks/{id}/resume":                             "routine",
	"POST /api/tasks/{id}/retry":                              "routine",
	"POST /api/tasks/{id}/retry-merge":                        "routine",
	"POST /api/telegram/link":                                 "routine",
	"POST /api/telegram/link/cancel":                          "routine",
	"POST /api/telegram/link/complete":                        "routine",
	"POST /api/telegram/link/confirm":                         "routine",
	"POST /api/telegram/link/preview":                         "routine",
	"POST /api/telegram/login":                                "routine",
	"POST /api/webhooks/github":                               "routine",
	"POST {EnrollPath}":                                       "routine",
	"POST {WebhookPath}":                                      "routine",
	"POST {{app}.SharePath}{token}":                           "routine",
	"POST {{protocol}.OutputsPath}":                           "routine",
	"PUT /api/ghrunners/{id}/schedule":                        "routine",
	"PUT /api/integrations/youtrack/intake":                   "poll interval only: no access, secrets or trust (KIN-452)",
	"PUT /api/notifications/preferences":                      "routine",
	"PUT /api/plan-discussion/limits":                         "routine",
	"PUT /api/projects/{id}/autonomy/pause":                   "routine",
	"PUT /api/projects/{id}/tracker":                          "routine",
	"PUT /api/runners/{id}/max-parallel-steps":                "capacity only: no access, secrets or trust (KIN-452)",
	"PUT /api/runners/{id}/schedule":                          "routine",
}

// stateChangingRoutes walks the Control Plane sources (not tests, not the runner daemon or the fake YouTrack server)
// and returns every route pattern registered with HandleFunc/Handle that is not a GET or HEAD: "METHOD /path", "/path"
// without a method, and a pattern built from a constant as "METHOD {Name}". A pattern the walker cannot read — a
// function call, an index, a variable as the whole pattern — is returned as "{?}…" / "{Name}…" so that
// TestEveryStateChangingRouteIsClassified fails on it instead of silently skipping a route (KIN-445).
//
// A path-only pattern ("/api/auth/login") is registered for every method; such routes are the sign-in, setup and
// static endpoints that must answer before a session (and so before any step-up) exists, and each restricts its
// methods itself (httpx.Allow). They are listed in unguardedRoutes with that reason; a new one still fails the
// classification until someone lists it.
// routeWalkerSkips are the directories under internal/ whose routes are not the Control Plane's: the runner daemon
// and the fake YouTrack server used by tests and demos.
var routeWalkerSkips = []string{"runner", "integrations/adapters/youtrack/youtracktest"}

func stateChangingRoutes(t *testing.T, root string) map[string]string {
	t.Helper()
	var render func(ast.Expr) string
	render = func(e ast.Expr) string {
		switch x := e.(type) {
		case *ast.BasicLit:
			s, _ := strconv.Unquote(x.Value)
			return s
		case *ast.BinaryExpr:
			return render(x.X) + render(x.Y)
		case *ast.Ident:
			return "{" + x.Name + "}"
		case *ast.SelectorExpr:
			return "{" + render(x.X) + "." + x.Sel.Name + "}"
		}
		return "{?}"
	}
	found := map[string]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			// testdata is never compiled; the other two are not the Control Plane's routes.
			rel, _ := filepath.Rel(root, path)
			if d.Name() == "testdata" || slices.Contains(routeWalkerSkips, filepath.ToSlash(rel)) {
				return filepath.SkipDir
			}
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			c, ok := n.(*ast.CallExpr)
			if !ok || len(c.Args) != 2 {
				return true
			}
			if s, ok := c.Fun.(*ast.SelectorExpr); !ok || (s.Sel.Name != "HandleFunc" && s.Sel.Name != "Handle") {
				return true
			}
			route := render(c.Args[0])
			method, _, _ := strings.Cut(route, " ")
			computed := strings.HasPrefix(route, "{") // the method and path are not literal: cannot be classified
			if computed || strings.HasPrefix(route, "/") || slices.Contains([]string{"POST", "PUT", "PATCH", "DELETE"}, method) {
				found[route] = fset.Position(c.Pos()).String()
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestEveryStateChangingRouteIsClassified(t *testing.T) {
	t.Parallel()
	found := stateChangingRoutes(t, filepath.Join("..", "..", "internal"))
	if len(found) < 150 { // guards the walker itself
		t.Fatalf("found only %d state-changing routes", len(found))
	}
	for route, where := range found {
		_, g := guardedRoutes[route]
		_, u := unguardedRoutes[route]
		switch {
		case g && u:
			t.Errorf("route %q is listed as guarded and as unguarded", route)
		case !g && !u:
			t.Errorf("state-changing route %q (%s) is not classified: guard it with a step-up and add it to guardedRoutes, "+
				"or add it to unguardedRoutes with the reason", route, where)
		}
	}
	for _, list := range []map[string]string{guardedRoutes, unguardedRoutes} {
		for _, route := range slices.Sorted(maps.Keys(list)) {
			if _, ok := found[route]; !ok {
				t.Errorf("listed route %q no longer exists: remove it", route)
			}
		}
	}
}

// The walker sees a new state-changing route in each shape a handler registers one, and skips reads.
func TestRouteWalkerFindsNewRoutes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := `package x

import (
	"fmt"
	"net/http"
)

const Path = "/api/x/hook"

func register(mux *http.ServeMux, h http.HandlerFunc) {
	mux.HandleFunc("GET /api/x", h)
	mux.HandleFunc("DELETE /api/x/{id}", h)
	mux.Handle("/api/x/any", h)
	mux.HandleFunc("POST "+Path, h)
	mux.HandleFunc(fmt.Sprintf("POST /api/x/%s", "y"), h)
	mux.HandleFunc(pattern(), h)
}

func pattern() string { return "PUT /api/x/z" }
`
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	// Only the exact skipped directories are left out: a helper package named like a test helper is walked.
	for sub, route := range map[string]string{"helpertest": "DELETE /api/helper", "runner": "DELETE /api/daemon"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
		src := "package y\n\nimport \"net/http\"\n\nfunc r(mux *http.ServeMux, h http.HandlerFunc) { mux.HandleFunc(\"" + route + "\", h) }\n"
		if err := os.WriteFile(filepath.Join(dir, sub, "y.go"), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	found := stateChangingRoutes(t, dir)
	for _, r := range []string{"DELETE /api/x/{id}", "/api/x/any", "POST {Path}", "{?}", "DELETE /api/helper"} {
		if _, ok := found[r]; !ok {
			t.Errorf("walker missed %q: %v", r, found)
		}
	}
	if _, ok := found["DELETE /api/daemon"]; ok || len(found) != 5 { // both computed patterns render as "{?}"
		t.Errorf("walker found %v, want the four state-changing routes and the computed one, not the runner's", found)
	}
}

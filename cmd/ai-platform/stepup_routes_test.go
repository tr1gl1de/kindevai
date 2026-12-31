package main

import (
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// KIN-441, KIN-461: every state-changing route of the Control Plane is either guarded by a step-up (guardedRoutes) or
// explicitly allowed without one (unguardedRoutes, with the reason). A new POST/PUT/PATCH/DELETE route, or one
// registered without a method, fails TestEveryStateChangingRouteIsClassified (which reads the routes off the served Control Plane's live mux) until someone decides which it is.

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
	"POST /api/tasks/{id}/decisions/{decision}/answer":      "decision / decision_critical at L2/L3 (KIN-480)",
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
	"POST /api/mcp/tokens":                                  "mcp_token (KIN-644)",
	"POST /api/member-starts/notice":                        "member_starts_notice (KIN-384)",
	"POST /api/network/profiles":                            "network_profile:new (KIN-452)",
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
	"POST /api/projects/{id}/risk-policy/reset":             "risk_policy (KIN-597)",
	"PUT /api/projects/{id}/youtrack/board/access":          "board_access when opening to members (KIN-452)",
	"PUT /api/runners/{id}/resource-policy":                 "ghrunners_policy when it weakens the protection, sensitive (KIN-452)",
	"PUT /api/runners/{id}/critical-apps":                   "ghrunners_critical_apps when clearing a set mark (KIN-452)",
	"PUT /api/runners/{id}/projects":                        "runner_projects (KIN-441)",
	"PUT /api/tasks/{id}/autonomy":                          "autonomy_task when loosening (KIN-291)",
	"PUT /api/telegram/settings":                            "integration_secret with a new bot token (KIN-441)",
	"PUT /api/telegram/connection":                          "integration_secret: the update mode and the proxy every Bot API call goes through",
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
	"DELETE /api/integrations/github/manifest":                      "routine",
	"DELETE /api/issues/{key}":                                      "routine",
	"DELETE /api/issues/{key}/attachments/{id}":                     "routine",
	"DELETE /api/issues/{key}/comments/{commentId}":                 "routine",
	"DELETE /api/issues/{key}/links":                                "routine",
	"DELETE /api/projects/{id}/labels/{labelId}":                    "routine",
	"DELETE /api/mcp/tokens/{id}":                                   "only narrows: revokes the caller's own token (KIN-644)",
	"/mcp":                                                          "MCP endpoint: a bearer token, never the session; its actions are the routine task actions (KIN-644)",
	"/mcp/artifacts/{id}":                                           "download of a file over the MCP token, GET and HEAD only: changes nothing (KIN-706)",
	"DELETE /api/runners/{id}/terminal/sessions/{session}":          "routine",
	"DELETE /api/tasks/{id}/artifacts/{art}":                        "routine",
	"DELETE /api/tasks/{id}/artifacts/{art}/shares/{share}":         "routine",
	"DELETE /api/tasks/{id}/discussion/attachments/{att}":           "routine",
	"DELETE /api/projects/{id}/orchestrator/attachments/{att}":      "routine: removes one's own file that was not sent yet; a sent one stays with its message",
	"DELETE /api/orchestrator/attachments/{att}":                    "routine: as the project chat's, in one's own main chat",
	"DELETE /api/tasks/{id}/files/{att}":                            "routine",
	"PATCH /api/auth/passkeys/{id}":                                 "routine",
	"PATCH /api/ghrunners/{id}":                                     "routine",
	"PATCH /api/issues/{key}":                                       "routine",
	"PATCH /api/issues/{key}/comments/{commentId}":                  "routine",
	"PATCH /api/projects/{id}/labels/{labelId}":                     "routine",
	"POST /api/agents/cooldowns/{runner}/{agent}/ready":             "routine",
	"POST /api/agents/switches/{agent}/emergency-stop":              "safety brake: it only stops a CLI and must never wait for a step-up; turning the CLI on again is guarded (KIN-452)",
	"POST /api/alerts/{id}/analysis-task":                           "routine",
	"POST /api/alerts/{id}/{action}":                                "routine",
	"POST /api/approvals/{id}/reject":                               "routine",
	"POST /api/tasks/{id}/review/rework":                            "routine: like a rejection it grants nothing (KIN-516)",
	"POST /api/auth/passkeys/login/begin":                           "routine",
	"POST /api/auth/passkeys/login/finish":                          "routine",
	"POST /api/auth/passkeys/register/finish":                       "routine",
	"POST /api/auth/recover":                                        "routine",
	"POST /api/auth/recover/preview":                                "routine",
	"POST /api/auth/recover/passkey/begin":                          "recovery link from the host shell (KIN-443)",
	"POST /api/auth/recover/passkey/finish":                         "recovery link from the host shell (KIN-443)",
	"POST /api/auth/telegram-web/login":                             "routine",
	"POST /api/ghrunners/{id}/logs":                                 "routine",
	"POST /api/github/repositories/refresh":                         "routine",
	"POST /api/integrations/github/candidate/check":                 "routine",
	"POST /api/integrations/github/candidate/discard":               "routine: it only narrows",
	"POST /api/integrations/github/candidate/use":                   "finishes the change that PUT /api/integrations/github or the manifest confirmed with a step-up (KIN-613)",
	"POST /api/integrations/github/check":                           "routine",
	"POST /api/integrations/github/manifest/return":                 "routine",
	"POST /api/integrations/youtrack/check":                         "routine",
	"POST /api/integrations/youtrack/projects/refresh":              "routine",
	"POST /api/invitations/accept":                                  "routine",
	"POST /api/invitations/preview":                                 "routine",
	"POST /api/issues/{key}/attachments":                            "routine",
	"POST /api/issues/{key}/comments":                               "routine",
	"POST /api/issues/{key}/links":                                  "routine",
	"POST /api/issues/{key}/move":                                   "routine",
	"POST /api/issues/{key}/run":                                    "routine",
	"POST /api/messaging/{box}/dead/{id}/retry":                     "routine",
	"POST /api/network/runner-checks/{id}/recheck":                  "routine",
	"POST /api/network/tests":                                       "routine",
	"POST /api/projects":                                            "routine",
	"POST /api/projects/{id}/issues":                                "routine",
	"POST /api/projects/{id}/labels":                                "routine",
	"POST /api/projects/{id}/repositories/{repo}/branch":            "routine",
	"POST /api/projects/{id}/repositories/{repo}/sync":              "routine",
	"POST /api/projects/{id}/tracker/import/cancel":                 "routine",
	"POST /api/projects/{id}/tracker/import/preview":                "routine",
	"POST /api/projects/{id}/tracker/import/start":                  "routine",
	"POST /api/projects/{id}/youtrack/board/refresh":                "routine",
	"POST /api/projects/{id}/youtrack/issues/{issue}/move":          "routine",
	"DELETE /api/projects/{id}/youtrack/issues/{issue}/move":        "routine",
	"POST /api/projects/{id}/youtrack/issues/{issue}/run":           "routine",
	"POST /api/projects/{id}/youtrack/runs":                         "routine",
	"POST /api/provisioning/hostkey":                                "routine",
	"POST /api/provisioning/jobs":                                   "routine",
	"POST /api/provisioning/jobs/{id}/cancel":                       "routine",
	"POST /api/provisioning/known-hosts":                            "routine",
	"POST /api/provisioning/known-hosts/forget":                     "routine",
	"POST /api/runners/{id}/disable":                                "routine",
	"POST /api/runners/{id}/enable":                                 "routine",
	"POST /api/runners/{id}/usage/refresh":                          "routine",
	"POST /api/setup/guide/dismiss":                                 "routine",
	"POST /api/setup/sample-task":                                   "routine",
	"POST /api/tasks":                                               "routine",
	"POST /api/tasks/{id}/artifacts/{art}/shares":                   "routine",
	"POST /api/tasks/{id}/cancel":                                   "routine",
	"POST /api/tasks/{id}/chat/messages":                            "routine",
	"POST /api/tasks/{id}/chat/messages/{msg}/cancel":               "routine",
	"POST /api/tasks/{id}/chat/messages/{msg}/retry":                "routine",
	"POST /api/tasks/{id}/discussion/attachments":                   "routine",
	"POST /api/projects/{id}/orchestrator/attachments":              "routine: a file for the next chat message, under the plan chat's limits; a run gets it as untrusted data",
	"POST /api/orchestrator/attachments":                            "routine: as the project chat's, in one's own main chat",
	"POST /api/tasks/{id}/discussion/messages":                      "routine",
	"POST /api/tasks/{id}/discussion/messages/{msg}/retry":          "routine",
	"POST /api/tasks/{id}/discussion/messages/{msg}/cancel":         "routine",
	"POST /api/tasks/{id}/files":                                    "routine",
	"POST /api/tasks/{id}/talk/messages":                            "routine",
	"POST /api/tasks/{id}/interrupt":                                "routine",
	"POST /api/tasks/{id}/mock-run":                                 "routine",
	"POST /api/tasks/{id}/notes":                                    "routine",
	"POST /api/projects/{id}/orchestrator/messages":                 "routine: a chat message; actions are decided by the allowlist and the caller's rights, never typed here (KIN-531)",
	"POST /api/projects/{id}/orchestrator/stop":                     "routine: ends the chat's own answer; tasks and their runs are not touched (KIN-576)",
	"POST /api/projects/{id}/orchestrator/actions/{action}/confirm": "routine: one tap on a held card runs it under the tapping manager's own rights, as the chat would have run it (KIN-539)",
	"POST /api/projects/{id}/orchestrator/actions/{action}/dismiss": "routine: drops a held card, nothing runs (KIN-539)",
	"POST /api/projects/{id}/orchestrator/reports/{report}/stop":    "routine: ends a read-only report asked for in the chat; it can be asked for again (KIN-704)",
	"POST /api/orchestrator/reports/{report}/stop":                  "routine: as the project chat's, for a report of a project the caller manages (KIN-704)",
	"POST /api/orchestrator/messages":                               "routine: a message in one's own main chat, as the project chat's (KIN-652)",
	"POST /api/orchestrator/stop":                                   "routine: ends one's own main chat's answer (KIN-652)",
	"POST /api/orchestrator/actions/{action}/confirm":               "routine: as the project chat's confirm, with the rights checked in the card's project (KIN-652)",
	"POST /api/orchestrator/actions/{action}/dismiss":               "routine: drops one's own held card, nothing runs (KIN-652)",
	"POST /api/tasks/{id}/plan":                                     "routine",
	"POST /api/tasks/{id}/resume":                                   "routine",
	"POST /api/tasks/{id}/retry":                                    "routine",
	"POST /api/tasks/{id}/retry-merge":                              "routine",
	"POST /api/tasks/{id}/raise":                                    "routine", // KIN-538: reversible queue order, like pause
	"POST /api/tasks/{id}/pin":                                      "routine",
	"POST /api/tasks/{id}/unpin":                                    "routine",
	"POST /api/tasks/{id}/pause":                                    "routine", // KIN-533: reversible, like cancel and resume
	"POST /api/telegram/connection-check":                           "routine", // queues a getMe through the saved settings; changes none
	"POST /api/telegram/link":                                       "routine",
	"POST /api/telegram/link/cancel":                                "routine",
	"POST /api/telegram/link/complete":                              "routine",
	"POST /api/telegram/link/confirm":                               "routine",
	"POST /api/telegram/link/preview":                               "routine",
	"POST /api/telegram/login":                                      "routine",
	"POST /api/webhooks/github":                                     "routine",
	"POST /api/runners/enroll":                                      "routine",
	"POST /api/webhooks/youtrack":                                   "routine",
	"POST /s/{token}":                                               "routine",
	"POST /runner/outputs":                                          "routine",
	"PUT /api/ghrunners/{id}/schedule":                              "routine",
	"PUT /api/integrations/youtrack/intake":                         "poll interval only: no access, secrets or trust (KIN-452)",
	"PUT /api/notifications/preferences":                            "routine",
	"PUT /api/plan-discussion/limits":                               "routine",
	"PUT /api/projects/{id}/autonomy/pause":                         "routine",
	"PUT /api/projects/{id}/tracker":                                "routine",
	"PUT /api/runners/{id}/max-parallel-steps":                      "capacity only: no access, secrets or trust (KIN-452)",
	"PUT /api/runners/{id}/schedule":                                "routine",
}

// The routes each served Control Plane registered, by data directory (KIN-461): serve hands the list of its own
// server to routesServed, so a test reads only the table of the server it started, whatever else runs in parallel.
var servedRoutes sync.Map // data dir -> []string

func init() {
	routesServed = func(dataDir string, patterns []string) { servedRoutes.Store(dataDir, patterns) }
}

// stateChangingRoutes keeps every pattern that is not a GET or HEAD: any other method (POST, PUT, PATCH, DELETE,
// but also OPTIONS, CONNECT, TRACE or a custom one) and a pattern without a method, which answers every method. A path-only
// pattern is registered for the sign-in, setup and static endpoints that must answer before a session (and so before
// any step-up) exists, and each restricts its methods itself (httpx.Allow); they are listed in unguardedRoutes with that
// reason, and a new one still fails the classification until someone lists it.
func stateChangingRoutes(patterns []string) []string {
	var out []string
	for _, p := range patterns {
		if method, _, found := strings.Cut(p, " "); !found || (method != "GET" && method != "HEAD") {
			out = append(out, p)
		}
	}
	return out
}

// Every route the Control Plane registers, in the default and in the demo mode, is classified and every listed route is
// registered: a route added by a helper, a computed pattern or code outside internal/ cannot slip past.
func TestEveryStateChangingRouteIsClassified(t *testing.T) {
	t.Parallel()
	for name, serveWith := range map[string]func(t *testing.T) (dir string, extra []string){
		"default": func(t *testing.T) (string, []string) { return t.TempDir(), nil },
		"demo":    func(t *testing.T) (string, []string) { return seededDemo(t), []string{"--demo-pace", "5ms"} },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir, extra := serveWith(t)
			_, stop := startServe(t, dir, extra...)
			stop()
			v, ok := servedRoutes.Load(dir)
			if !ok {
				t.Fatalf("the server of %s did not report its routes", dir)
			}
			found := stateChangingRoutes(v.([]string))
			if len(found) < 150 { // guards the recording itself
				t.Fatalf("found only %d state-changing routes", len(found))
			}
			registered := map[string]bool{}
			for _, route := range found {
				registered[route] = true
				_, g := guardedRoutes[route]
				_, u := unguardedRoutes[route]
				switch {
				case g && u:
					t.Errorf("route %q is listed as guarded and as unguarded", route)
				case !g && !u:
					t.Errorf("state-changing route %q is registered but not classified: guard it with a step-up and add it to "+
						"guardedRoutes, or add it to unguardedRoutes with the reason", route)
				}
			}
			for _, list := range []map[string]string{guardedRoutes, unguardedRoutes} {
				for _, route := range slices.Sorted(maps.Keys(list)) {
					if !registered[route] {
						t.Errorf("listed route %q is no longer registered: remove it", route)
					}
				}
			}
		})
	}
}

func TestStateChangingRoutesAreEveryMethodButReads(t *testing.T) {
	t.Parallel()
	got := stateChangingRoutes([]string{"GET /a", "HEAD /b", "POST /c", "OPTIONS /d", "TRACE /e", "CONNECT /f", "PROPFIND /g", "/h"})
	want := []string{"POST /c", "OPTIONS /d", "TRACE /e", "CONNECT /f", "PROPFIND /g", "/h"}
	if !slices.Equal(got, want) {
		t.Errorf("state-changing routes = %v, want %v", got, want)
	}
}

// muxAllowlist are the places that may create their own http.ServeMux: the Control Plane's router, and the fake YouTrack
// server used by tests and demos. A second router in the Control Plane would register routes the recording never sees.
var muxAllowlist = []string{"internal/server/server.go", "internal/integrations/adapters/youtrack/youtracktest/serve/main.go"}

func TestNoServeMuxOutsideTheServer(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			if d.Name() == "node_modules" || d.Name() == ".git" || d.Name() == "worktrees" || rel == "web" || rel == "bin" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || slices.Contains(muxAllowlist, rel) {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), "http.NewServeMux(") || strings.Contains(string(b), "http.DefaultServeMux") {
			t.Errorf("%s makes its own ServeMux: routes registered there are invisible to TestEveryStateChangingRouteIsClassified; "+
				"register through server.Module instead (or add it to muxAllowlist with the reason)", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

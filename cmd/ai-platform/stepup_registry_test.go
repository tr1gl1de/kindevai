package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	agentsettingshttp "github.com/tr1gl1de/kindevai/internal/agentsettings/adapters/httpapi"
	agentsettings "github.com/tr1gl1de/kindevai/internal/agentsettings/domain"
	approvalshttp "github.com/tr1gl1de/kindevai/internal/approvals/adapters/httpapi"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	ghrunnershttp "github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/httpapi"
	identityhttp "github.com/tr1gl1de/kindevai/internal/identity/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/identity/app"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	integrationshttp "github.com/tr1gl1de/kindevai/internal/integrations/adapters/httpapi"
	networkhttp "github.com/tr1gl1de/kindevai/internal/network/adapters/httpapi"
	projectshttp "github.com/tr1gl1de/kindevai/internal/projects/adapters/httpapi"
	provhttp "github.com/tr1gl1de/kindevai/internal/provisioning/adapters/httpapi"
	runnershttp "github.com/tr1gl1de/kindevai/internal/runners/adapters/httpapi"
	terminalhttp "github.com/tr1gl1de/kindevai/internal/runners/terminal/adapters/httpapi"
	workflowhttp "github.com/tr1gl1de/kindevai/internal/workflow/adapters/httpapi"
)

// KIN-440: every step-up scope a guarded endpoint asks for is registered in the identity policy with the tier the
// owner decided. An unregistered scope is refused by NewStepUpScope, so a missing entry would lock the action.
func TestEveryStepUpScopeIsRegistered(t *testing.T) {
	t.Parallel()
	const id = "x1"
	for scope, want := range map[string]identity.StepUpTier{
		terminalhttp.Scope(id):                             identity.TierDangerous,
		runnershttp.CLIInstallScope(id):                    identity.TierDangerous,
		runnershttp.PruneScope(id):                         identity.TierDangerous,
		runnershttp.AgentUpdateScope(id):                   identity.TierDangerous,
		runnershttp.AgentUpdateAllScope:                    identity.TierDangerous,
		auditapp.ScopeReviewRevokeAll:                      identity.TierDangerous,
		projectshttp.MemberStartsScope(id):                 identity.TierDangerous,
		projectshttp.MemberStartsNoticeScope([]string{id}): identity.TierDangerous,
		integrationshttp.ReadAccessScope(id):               identity.TierDangerous,
		integrationshttp.ManifestScope:                     identity.TierDangerous,
		networkhttp.SkipScope(id):                          identity.TierDangerous,
		networkhttp.UnskipScope(id):                        identity.TierDangerous,
		provhttp.ConfirmScope(id):                          identity.TierDangerous,
		ghrunnershttp.RemoveScope(id):                      identity.TierDangerous,
		ghrunnershttp.ForceStopScope(id):                   identity.TierDangerous,
		ghrunnershttp.BulkScope("stop"):                    identity.TierDangerous,
		ghrunnershttp.HostSocketScope:                      identity.TierDangerous,
		ghrunnershttp.PublicDindScope:                      identity.TierDangerous,
		ghrunnershttp.PublicDindStartScope(id):             identity.TierDangerous,
		app.ScopeSessionsRevoke:                            identity.TierDangerous,
		app.ScopePasskeyRegister:                           identity.TierDangerous,
		app.ScopePasskeyRevoke:                             identity.TierDangerous,
		app.ScopeAccountPassword:                           identity.TierDangerous,
		app.ScopeTelegramLink:                              identity.TierDangerous,
		approvalshttp.AutonomyScope(id):                    identity.TierSensitive,
		approvalshttp.TaskAutonomyScope(id):                identity.TierSensitive,
		// KIN-441: the remaining sensitive endpoints.
		approvalshttp.ApprovalScope(id, strings.Repeat("a", 64)):   identity.TierSensitive,
		runnershttp.EnrollmentTokenScope:                           identity.TierDangerous,
		runnershttp.EnrollmentTokenRevokeScope(id):                 identity.TierDangerous,
		runnershttp.RevokeScope(id):                                identity.TierDangerous,
		integrationshttp.YouTrackSecretScope:                       identity.TierDangerous,
		integrationshttp.YouTrackWebhookSecretScope:                identity.TierDangerous,
		integrationshttp.GitHubSecretScope:                         identity.TierDangerous,
		integrationshttp.RemoveScope("youtrack"):                   identity.TierDangerous,
		integrationshttp.RemoveScope("github"):                     identity.TierDangerous,
		integrationshttp.RepositoryRemoveScope(id, id):             identity.TierDangerous,
		identityhttp.UserCreateScope:                               identity.TierDangerous,
		identityhttp.UserDisableScope(withID(id)):                  identity.TierDangerous,
		identityhttp.UserEnableScope(withID(id)):                   identity.TierDangerous,
		identityhttp.UserPasswordResetScope(withID(id)):            identity.TierDangerous,
		identityhttp.TelegramBotScope:                              identity.TierDangerous,
		projectshttp.MemberRoleScope(id, "alice"):                  identity.TierDangerous,
		approvalshttp.ApprovalL3Scope(id, strings.Repeat("a", 64)): identity.TierDangerous,
		approvalshttp.RiskPolicyScope(id):                          identity.TierSensitive,
		workflowhttp.MergeWithoutCIScope(id):                       identity.TierSensitive,
		runnershttp.ApproveScope(id):                               identity.TierDangerous,
		runnershttp.ProjectsScope(id):                              identity.TierDangerous,
		integrationshttp.RepositoryAddScope(id):                    identity.TierDangerous,
		integrationshttp.RepositoryUpdateScope(id, id):             identity.TierDangerous,
		agentsettingshttp.WidenScope(id, agentsettings.Approval{Repository: "acme/app", Path: agentsettings.ClaudeSettings,
			SHA256: strings.Repeat("a", 64), Allow: []string{"Bash(make lint)"}}): identity.TierDangerous,
	} {
		sc, err := identity.NewStepUpScope(scope)
		if err != nil {
			t.Errorf("scope %q is not registered: %v", scope, err)
			continue
		}
		if sc.Tier() != want {
			t.Errorf("scope %q tier = %q, want %q", scope, sc.Tier(), want)
		}
	}
}

// withID is a request whose path value "id" is id.
func withID(id string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	r.SetPathValue("id", id)
	return r
}

// scopeLiteral is the "<action>:" start of a step-up scope string literal.
var scopeLiteral = regexp.MustCompile(`^([a-z][a-z_]{0,31}):`)

// stepUpScopeActions walks the Control Plane sources (not tests, not the runner daemon) and returns the action of
// every string literal that is a step-up scope: one returned by a function named *Scope, a const or var named
// *Scope / Scope*, or one inside the scope function passed to StepUp / RequireStepUp. Value: where it was found.
func stepUpScopeActions(t *testing.T, root string) map[string]string {
	t.Helper()
	found := map[string]string{}
	fset := token.NewFileSet()
	add := func(n ast.Node) {
		ast.Inspect(n, func(x ast.Node) bool {
			lit, ok := x.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if m := scopeLiteral.FindStringSubmatch(s); m != nil {
				found[m[1]] = fset.Position(lit.Pos()).String()
			}
			return true
		})
	}
	isScopeName := func(n string) bool { return strings.HasSuffix(n, "Scope") || strings.HasPrefix(n, "Scope") }
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "runner" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(x ast.Node) bool {
			switch n := x.(type) {
			case *ast.FuncDecl:
				if isScopeName(n.Name.Name) && n.Body != nil {
					ast.Inspect(n.Body, func(y ast.Node) bool {
						if r, ok := y.(*ast.ReturnStmt); ok {
							for _, e := range r.Results {
								add(e)
							}
						}
						return true
					})
				}
			case *ast.ValueSpec:
				for i, name := range n.Names {
					if isScopeName(name.Name) && i < len(n.Values) {
						add(n.Values[i])
					}
				}
			case *ast.CallExpr:
				var name string
				switch fn := n.Fun.(type) {
				case *ast.SelectorExpr:
					name = fn.Sel.Name
				case *ast.Ident:
					name = fn.Name
				}
				if (name == "StepUp" || name == "RequireStepUp") && len(n.Args) > 0 {
					add(n.Args[0])
				}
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

// KIN-440: every step-up scope action used anywhere in the Control Plane (scope constructors, scope constants and
// the scope functions given to RequireStepUp) is registered, so a new guarded endpoint with a forgotten registry
// entry fails here instead of locking the action at runtime.
func TestEveryStepUpScopeInTheSourcesIsRegistered(t *testing.T) {
	t.Parallel()
	found := stepUpScopeActions(t, filepath.Join("..", "..", "internal"))
	if len(found) < 20 { // guards the walker itself: today there are 43 actions
		t.Fatalf("found only %d step-up scope actions: %v", len(found), found)
	}
	for action, where := range found {
		if _, ok := identity.StepUpActionTier(action); !ok {
			t.Errorf("step-up scope action %q (%s) is not registered in identity/domain/stepup_policy.go", action, where)
		}
	}
}

// The walker sees the three shapes a guarded endpoint uses, so a forgotten registry entry cannot hide.
func TestStepUpScopeWalkerFindsNewScopes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := `package x

import "net/http"

func FooScope(id string) string { return "foo_one:" + id }

const BarScope = "foo_two:all"

func wire(h interface{ RequireStepUp(func(*http.Request) string, http.Handler) http.Handler }) {
	h.RequireStepUp(func(*http.Request) string { return "foo_three:" + "x" }, nil)
	_ = "not_a_scope:here" // an unrelated literal is ignored
}
`
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	found := stepUpScopeActions(t, dir)
	for _, a := range []string{"foo_one", "foo_two", "foo_three"} {
		if _, ok := found[a]; !ok {
			t.Errorf("walker missed %q: %v", a, found)
		}
	}
	if _, ok := found["not_a_scope"]; ok || len(found) != 3 {
		t.Errorf("walker found %v, want exactly the three scopes", found)
	}
}

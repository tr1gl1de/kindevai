package main

import (
	"testing"

	approvalshttp "github.com/tr1gl1de/kindevai/internal/approvals/adapters/httpapi"
	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	ghrunnershttp "github.com/tr1gl1de/kindevai/internal/ghrunners/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/identity/app"
	identity "github.com/tr1gl1de/kindevai/internal/identity/domain"
	integrationshttp "github.com/tr1gl1de/kindevai/internal/integrations/adapters/httpapi"
	networkhttp "github.com/tr1gl1de/kindevai/internal/network/adapters/httpapi"
	projectshttp "github.com/tr1gl1de/kindevai/internal/projects/adapters/httpapi"
	provhttp "github.com/tr1gl1de/kindevai/internal/provisioning/adapters/httpapi"
	runnershttp "github.com/tr1gl1de/kindevai/internal/runners/adapters/httpapi"
	terminalhttp "github.com/tr1gl1de/kindevai/internal/runners/terminal/adapters/httpapi"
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

package main

import (
	identityhttp "github.com/tr1gl1de/kindevai/internal/identity/adapters/httpapi"
	integrationshttp "github.com/tr1gl1de/kindevai/internal/integrations/adapters/httpapi"
	maintenancehttp "github.com/tr1gl1de/kindevai/internal/maintenance/adapters/httpapi"
	routinghttp "github.com/tr1gl1de/kindevai/internal/routing/adapters/httpapi"
	"github.com/tr1gl1de/kindevai/internal/server"
)

// wireSettingsStepUp gives the remaining security settings their step-up (KIN-452): turning a CLI on and role
// bindings, lifting maintenance mode, opening a YouTrack board to members, and creating or revoking invitations
// (KIN-451). Network profiles, GitHub-runner critical apps, the YouTrack settings and Telegram unlinking get theirs
// where those handlers are built. A handler left without one refuses the guarded change (fail closed).
func wireSettingsStepUp(modules []server.Module, stepUp *identityhttp.StepUpHandler) {
	for _, m := range modules {
		switch h := m.(type) {
		case *routinghttp.Handler:
			h.StepUp = stepUp.RequireStepUp
		case *maintenancehttp.Handler:
			h.StepUp = stepUp.RequireStepUp
		case *integrationshttp.BoardHandler:
			h.StepUp = stepUp.RequireStepUp
		case *identityhttp.InvitationsHandler:
			h.StepUp = stepUp
		}
	}
}

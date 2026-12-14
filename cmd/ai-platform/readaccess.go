package main

import (
	"context"
	"slices"
	"strings"

	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	networkapp "github.com/tr1gl1de/kindevai/internal/network/app"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
)

// wireReadAccess tells the Owner's switch for reading a project's other repositories (KIN-329) which of the project's
// runners can do it and which of them run the AI CLIs in the strict sandbox.
func wireReadAccess(inst *bootstrap.Installation, integ *integrationsModule, net *networkapp.Service) {
	repo := runnersdb.New(inst.DB)
	integ.Service.ReadRunners = func(ctx context.Context, projectID string) ([]integrationsapp.ReadAccessRunner, error) {
		rs, err := repo.Runners(ctx)
		if err != nil {
			return nil, err
		}
		strict, err := net.AlwaysStrict(ctx, projectID)
		if err != nil {
			return nil, err
		}
		var out []integrationsapp.ReadAccessRunner
		for _, r := range rs {
			if !r.MayRun(projectID) {
				continue
			}
			cmds, err := repo.AdvertisedCommands(ctx, r.ID)
			if err != nil {
				return nil, err
			}
			out = append(out, integrationsapp.ReadAccessRunner{ID: r.ID, Name: r.Metadata.Hostname,
				Supported: protocol.SupportsCommand(cmds, protocol.CapabilityReads), Strict: strict(r.ID)})
		}
		slices.SortFunc(out, func(a, b integrationsapp.ReadAccessRunner) int { return strings.Compare(a.Name+a.ID, b.Name+b.ID) })
		return out, nil
	}
}

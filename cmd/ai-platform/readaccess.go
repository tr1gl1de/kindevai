package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	integrationsapp "github.com/tr1gl1de/kindevai/internal/integrations/app"
	integrations "github.com/tr1gl1de/kindevai/internal/integrations/domain"
	networkapp "github.com/tr1gl1de/kindevai/internal/network/app"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// wireReadAccess tells the Owner's switch for reading a project's other repositories (KIN-329) which of the project's
// runners can do it and which of them run the AI CLIs in the strict sandbox.
func wireReadAccess(inst *bootstrap.Installation, integ *integrationsModule, net *networkapp.Service, wf *workflowapp.Service,
	ch *runnersapp.Channel) {
	repo := runnersdb.New(inst.DB)
	wf.ReadAccess = integ.Service
	integ.Service.ForgetReads = forgetReads(repo, ch)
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

// forgetReads queues reads.forget for every runner that keeps copies (KIN-345), also one that no longer works for the project.
// Runners that do not know the command keep nothing.
func forgetReads(repo *runnersdb.Repository, ch *runnersapp.Channel) func(ctx context.Context, projectID, repository string) error {
	return func(ctx context.Context, projectID, repository string) error {
		rs, err := repo.Runners(ctx)
		if err != nil {
			return err
		}
		for _, r := range rs {
			if r.Status == runners.StatusRevoked {
				continue
			}
			err := ch.Send(ctx, r.ID, "reads-forget/"+strings.ToLower(rand.Text()), protocol.CommandReadsForget,
				protocol.ReadsForget{Project: projectID, Repository: repository})
			if err != nil && !errors.Is(err, protocol.ErrAgentUpdateRequired) {
				return err
			}
		}
		return nil
	}
}

// runnerReads reports whether the runner's agent handles Assign.Reads, as it advertised last.
func runnerReads(inst *bootstrap.Installation) func(ctx context.Context, runnerID string) (bool, error) {
	repo := runnersdb.New(inst.DB)
	return func(ctx context.Context, runnerID string) (bool, error) {
		cmds, err := repo.AdvertisedCommands(ctx, runnerID)
		return err == nil && protocol.SupportsCommand(cmds, protocol.CapabilityReads), err
	}
}

// readSourceTimeout bounds getting the credentials of all repositories of one assignment: the runner's other commands wait
// behind it.
const readSourceTimeout = 20 * time.Second

// readRoom is what later steps of Channel.Prepare may add to an assignment (upload and download tokens).
const readRoom = 4 << 10

// fillReads completes the repositories an assignment names for reading: the project's switch and registry and the runner's
// agent are checked now, whatever was true when the step was scheduled. What is refused or cannot be had stays in the list
// without a credential, so that the agent is told; nothing here fails the assignment.
func fillReads(ctx context.Context, src checkoutSources, supports func(ctx context.Context, runnerID string) (bool, error),
	logger *slog.Logger, runnerID string, a *protocol.Assign) {
	if len(a.Reads) == 0 {
		return
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	if ok, err := supports(ctx, runnerID); err != nil || !ok || !protocol.CLIAdapter(a.Adapter) {
		logger.Info("the runner no longer handles other repositories for reading; the attempt runs without them", "runner", runnerID,
			"step", a.Step, "err", err)
		a.Reads = nil
		return
	}
	a.Reads = a.Reads[:min(len(a.Reads), protocol.MaxReads)]
	ctx, cancel := context.WithTimeout(ctx, readSourceTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for i := range a.Reads {
		r := &a.Reads[i]
		*r = protocol.RepositoryRead{Repository: r.Repository} // nothing the stored body says but the name counts
		wg.Go(func() {
			s, err := src.ReadSource(ctx, a.Project, r.Repository)
			switch {
			case errors.Is(err, integrations.ErrReadAccessOff):
				r.Missing = protocol.ReadMissingOff
			case errors.Is(err, integrations.ErrNotFound):
				r.Missing = protocol.ReadMissingNotInProject
			case err != nil:
				logger.Warn("no credential to read another repository of the project", "repository", r.Repository, "step", a.Step, "err", err)
				r.Missing = protocol.ReadMissingNoAccess
			default:
				r.Base = s.Branch
				if !s.Token.IsZero() {
					r.Credential = &protocol.GitCredential{Token: s.Token.Reveal()}
				}
			}
		})
	}
	wg.Wait()
	// The assignment must fit one message with its prompt and the tokens added after this: the last repositories give way.
	for i := len(a.Reads) - 1; i >= 0; i-- {
		if b, err := json.Marshal(a); err != nil || len(b) <= protocol.MaxBodyBytes-readRoom {
			break
		}
		a.Reads[i] = protocol.RepositoryRead{Repository: a.Reads[i].Repository, Missing: protocol.ReadMissingNoAccess}
	}
}

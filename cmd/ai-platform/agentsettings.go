package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	agentsettingshttp "github.com/tr1gl1de/kindevai/internal/agentsettings/adapters/httpapi"
	agentsettingsdb "github.com/tr1gl1de/kindevai/internal/agentsettings/adapters/sqlite"
	agentsettingsapp "github.com/tr1gl1de/kindevai/internal/agentsettings/app"
	agentsettings "github.com/tr1gl1de/kindevai/internal/agentsettings/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
	"github.com/tr1gl1de/kindevai/internal/platform/db"
	projectsdb "github.com/tr1gl1de/kindevai/internal/projects/adapters/sqlite"
	projectsapp "github.com/tr1gl1de/kindevai/internal/projects/app"
	projects "github.com/tr1gl1de/kindevai/internal/projects/domain"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdb "github.com/tr1gl1de/kindevai/internal/runners/adapters/sqlite"
	runnersapp "github.com/tr1gl1de/kindevai/internal/runners/app"
	runners "github.com/tr1gl1de/kindevai/internal/runners/domain"
	workflowapp "github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// wireAgentSettings wires the agent settings context (KIN-425): the runners' reports of the agent settings are kept,
// the panel's API is served (an approval behind stepUp), and each assignment carries the Owner's approvals of its
// repository right before it is sent.
func wireAgentSettings(inst *bootstrap.Installation, audit *auditModule, wf *workflowapp.Service, ch *runnersapp.Channel,
	stepUp agentsettingshttp.StepUpFunc, logger *slog.Logger) *agentsettingshttp.Handler {
	rdb := runnersdb.New(inst.DB)
	svc := &agentsettingsapp.Service{
		Store:    agentsettingsdb.New(inst.DB),
		Projects: settingsProjects{&projectsapp.Service{Repo: projectsdb.New(inst.DB)}},
		Audit:    audit.Service,
		Tx:       db.Transactor{DB: inst.DB},
		Now:      time.Now,
		RunnerNames: func(ctx context.Context) (map[string]string, error) {
			rs, err := rdb.Runners(ctx)
			out := map[string]string{}
			for _, r := range rs {
				out[r.ID] = r.Metadata.Hostname
			}
			return out, err
		},
	}
	wf.AgentSettingsSeen = func(ctx context.Context, projectID, repository, runnerID string, s protocol.AgentSettings) {
		if err := svc.Observe(ctx, observation(projectID, repository, runnerID, s)); err != nil && logger != nil {
			logger.Warn("keeping the agent settings an attempt reported", "runner", runnerID, "err", err)
		}
	}
	attachSettingsApprovals(ch, svc, logger)
	return &agentsettingshttp.Handler{Service: svc, StepUp: stepUp, Logger: logger}
}

// observation translates the runner's report; the context cleans it (untrusted data).
func observation(projectID, repository, runnerID string, s protocol.AgentSettings) agentsettings.Observation {
	layer := func(l protocol.SettingsLayer) agentsettings.Layer {
		return agentsettings.Layer{Allow: l.Allow, Deny: l.Deny, Ask: l.Ask, CodexSandbox: l.CodexSandbox, CodexNetwork: l.CodexNetwork}
	}
	o := agentsettings.Observation{ProjectID: projectID, Repository: repository, RunnerID: runnerID, Repo: layer(s.Repo),
		Machine: layer(s.Machine), Dropped: s.Dropped, Approved: s.Approved, More: s.More, Mode: s.Mode}
	for _, f := range s.RepoFiles {
		o.Files = append(o.Files, agentsettings.File{Path: f.Path, SHA256: f.SHA256})
	}
	return o
}

// settingsProjects answers whether an actor manages a project (the Owner or the project's admin).
type settingsProjects struct{ svc *projectsapp.Service }

func (p settingsProjects) Manages(ctx context.Context, a agentsettingsapp.Actor, projectID string) (bool, error) {
	acc, err := p.svc.Access(ctx, projects.Actor{UserID: a.UserID, Login: a.Login, Owner: a.Owner}, projectID)
	if errors.Is(err, projects.ErrNotFound) {
		return false, agentsettings.ErrNotFound
	}
	if err != nil {
		return false, err
	}
	if !acc.CanView() {
		return false, agentsettings.ErrNotFound
	}
	return acc.CanManageAI(), nil
}

// attachSettingsApprovals adds the Owner's approvals of the assignment's repository (not known to be stale) to an AI
// CLI's execution.assign right before it is sent, so the stored command never decides what is approved and a revoked
// approval is not sent again. The runner applies an approval only to the file it reads with exactly its hash. An error
// sends the assignment without approvals: nothing widens.
func attachSettingsApprovals(ch *runnersapp.Channel, svc *agentsettingsapp.Service, logger *slog.Logger) {
	prev := ch.Prepare
	ch.Prepare = func(ctx context.Context, runnerID string, q runners.QueuedCommand) (json.RawMessage, error) {
		body := q.Body
		if prev != nil {
			b, err := prev(ctx, runnerID, q)
			if err != nil {
				return nil, err
			}
			body = b
		}
		if q.Kind != protocol.CommandAssign {
			return body, nil
		}
		var a protocol.Assign
		if err := json.Unmarshal(body, &a); err != nil {
			return nil, fmt.Errorf("decoding %s: %w", q.Kind, err)
		}
		a.SettingsApprovals = nil // only what is approved now
		if protocol.CLIAdapter(a.Adapter) && a.Repository != "" {
			aps, err := svc.Sendable(ctx, a.Project, a.Repository)
			if err != nil && logger != nil {
				logger.Warn("approvals of the repository's agent settings not attached", "step", a.Step, "err", err)
			}
			for _, x := range aps {
				if len(a.SettingsApprovals) == protocol.MaxSettingsApprovals {
					break
				}
				a.SettingsApprovals = append(a.SettingsApprovals, protocol.SettingsApproval{Path: x.Path, SHA256: x.SHA256,
					Allow: x.Allow[:min(len(x.Allow), protocol.MaxApprovedLines)]})
			}
		}
		b, err := json.Marshal(a)
		if err == nil && len(a.SettingsApprovals) > 0 && len(b) > protocol.MaxBodyBytes-readRoom {
			// The assignment must still fit one message with the tokens added after this: it goes without the approvals
			// (nothing widens) rather than not at all.
			if logger != nil {
				logger.Warn("approvals of the repository's agent settings left out: the assignment is too large", "step", a.Step)
			}
			a.SettingsApprovals = nil
			return json.Marshal(a)
		}
		return b, err
	}
}

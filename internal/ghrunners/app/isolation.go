package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// Docker isolation modes (KIN-217, KB KIN-A-30 §8, RFC KIN-A-31 §3.4): the node's protection against host-socket,
// the modes' risk profiles for the UI, and two clean-ups of KIN-213's hand-off (leftover registrations, lost
// registrations).

// DockerModesView is a node's Docker modes with their risks and what host-socket needs there.
type DockerModesView struct {
	NodeID            string
	CriticalApps      bool // the Owner's flag
	CriticalAppsBy    string
	CriticalAppsAt    *time.Time
	ForeignContainers *int // nil: not reported (counts as protected)
	ForeignAt         *time.Time
	Protected         bool // host-socket needs ConfirmCriticalApps here
	Modes             []domain.ModeProfile
}

// DockerModes returns a node's Docker modes view (Owner only).
func (s *Service) DockerModes(ctx context.Context, actor auth.Principal, nodeID string) (DockerModesView, error) {
	if err := ownerOnly(actor); err != nil {
		return DockerModesView{}, err
	}
	info, err := s.node(ctx, nodeID)
	if err != nil {
		return DockerModesView{}, err
	}
	n, err := s.Repo.Node(ctx, nodeID)
	if err != nil {
		return DockerModesView{}, err
	}
	protected := n.HostProtected(s.Now())
	return DockerModesView{NodeID: nodeID, CriticalApps: n.CriticalApps, CriticalAppsBy: n.CriticalAppsBy,
		CriticalAppsAt: n.CriticalAppsAt, ForeignContainers: n.ForeignContainers, ForeignAt: n.ForeignAt, Protected: protected,
		Modes: domain.ModeProfiles(info.Modes, protected)}, nil
}

// CheckCriticalApps answers SetCriticalApps' own refusals (not the Owner, an unknown node) without changing anything
// and reports whether the mark is set now, so only clearing a set mark asks for a step-up (KIN-452).
func (s *Service) CheckCriticalApps(ctx context.Context, actor auth.Principal, nodeID string) (bool, error) {
	if err := ownerOnly(actor); err != nil {
		return false, err
	}
	if _, err := s.node(ctx, nodeID); err != nil {
		return false, err
	}
	n, err := s.Repo.Node(ctx, nodeID)
	if err != nil {
		return false, err
	}
	return n.CriticalApps, nil
}

// SetCriticalApps sets the Owner's flag that the node hosts critical third-party applications (audited).
func (s *Service) SetCriticalApps(ctx context.Context, actor auth.Principal, nodeID string, on bool) error {
	if err := ownerOnly(actor); err != nil {
		return err
	}
	if _, err := s.node(ctx, nodeID); err != nil {
		return err
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		n, err := s.Repo.Node(ctx, nodeID)
		if err != nil {
			return err
		}
		if n.CriticalApps == on && n.CriticalAppsAt != nil {
			return nil
		}
		n.SetCriticalApps(on, actor.UserID, s.Now())
		if err := s.Repo.SaveNode(ctx, n); err != nil {
			return err
		}
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindCriticalAppsChanged,
			Subject: nodeSubject(nodeID), Details: map[string]string{"criticalApps": strconv.FormatBool(on)}})
	})
}

// checkHostSocket gates a host-socket deploy of repo on the node (inside the deploy's transaction).
func (s *Service) checkHostSocket(ctx context.Context, nodeID string, repo domain.Repository, confirmed bool) error {
	n, err := s.Repo.Node(ctx, nodeID)
	if err != nil {
		return err
	}
	return domain.CheckHostSocket(repo, n.HostProtected(s.Now()), confirmed)
}

type deletePayload struct {
	RunnerID       string `json:"runnerId"`
	Name           string `json:"name"`
	RepoID         int64  `json:"repoId"`
	GitHubRunnerID int64  `json:"githubRunnerId"`
}

// deleteRegistration queues the deletion of a removed runner's GitHub registration. The agent unregisters itself
// and gives up after three failures (KIN-213); a registration it did remove is simply not found any more.
func (s *Service) deleteRegistration(ctx context.Context, r domain.Runner) error {
	if r.GitHubRunnerID == 0 || r.Repo.Gone {
		return nil
	}
	return s.enqueueGitHub(ctx, TopicDeleteRunner, "ghrunner-delete/"+r.ID+"/"+strconv.FormatInt(r.GitHubRunnerID, 10),
		deletePayload{RunnerID: r.ID, Name: r.Name, RepoID: r.Repo.ID, GitHubRunnerID: r.GitHubRunnerID})
}

// HandleDeleteRunner deletes a leftover registration on GitHub: gone already is done, a rate limit or an outage is
// retried by the outbox, a refusal (permission, repository gone) is audited and dropped, one for a suspended or
// refused installation is audited and left dead.
func (s *Service) HandleDeleteRunner(ctx context.Context, d messaging.Delivery) error {
	var p deletePayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.RunnerID == "" || p.RepoID < 1 || p.GitHubRunnerID < 1 {
		return messaging.Permanent(fmt.Errorf("%s: bad payload", d.Topic))
	}
	repo, err := s.Repo.Repository(ctx, p.RepoID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	} else if err != nil {
		return err
	}
	if repo.Gone { // the App does not reach it any more, or it was deleted: the registration may stay on GitHub
		return s.githubFailed(ctx, domain.Runner{ID: p.RunnerID, Name: p.Name, Repo: repo}, "runner_delete", protocol.TokenCodeRepoUnavailable, nil)
	}
	// The id came from the agent (the runner's .runner file, which a workflow could rewrite): delete only a runner
	// GitHub lists under this runner's own name, never another runner of the repository.
	listed, err := s.GitHub.Runners(ctx, repo)
	if err == nil {
		match := slices.ContainsFunc(listed, func(g GitHubRunner) bool { return g.ID == p.GitHubRunnerID && g.Name == p.Name })
		if !match {
			if slices.ContainsFunc(listed, func(g GitHubRunner) bool { return g.ID == p.GitHubRunnerID }) {
				s.logger().Warn("not deleting a GitHub runner whose name is not the removed runner's", "runner", p.RunnerID,
					"githubRunnerId", p.GitHubRunnerID)
			}
			return nil
		}
		err = s.GitHub.DeleteRunner(ctx, repo, p.GitHubRunnerID)
	}
	// Suspended or refused, as GitHub says now or as the last sync found.
	held := errors.Is(err, ErrGitHubSuspended) || errors.Is(err, ErrGitHubRefused) ||
		errors.Is(err, ErrGitHubPermission) && s.Blocked(ctx, repo) != nil
	switch {
	case err == nil, errors.Is(err, ErrGitHubNotFound):
		return nil
	case errors.Is(err, ErrGitHubRateLimited), errors.Is(err, ErrGitHubUnavailable):
		return err
	case held:
		// Kept as a dead letter, so it can be retried once the account lifts what blocks it (KIN-619, KIN-621).
		if auditErr := s.githubFailed(ctx, domain.Runner{ID: p.RunnerID, Name: p.Name, Repo: repo}, "runner_delete",
			failureCode(err), err); auditErr != nil {
			return auditErr
		}
		return messaging.Permanent(err)
	}
	s.logger().Warn("a removed runner's GitHub registration could not be deleted", "runner", p.RunnerID,
		"githubRunnerId", p.GitHubRunnerID, "err", err)
	return s.githubFailed(ctx, domain.Runner{ID: p.RunnerID, Name: p.Name, Repo: repo}, "runner_delete", failureCode(err), err)
}

// AutoReregisterQuiet is the least time between two automatic reregisters of one runner (no loop when the
// reregister itself keeps failing; the Owner can always press reregister).
const AutoReregisterQuiet = 15 * time.Minute

// reregisterLost sends reregister for a runner the agent reports registration_lost while the Control Plane still
// counts it registered: the agent's config volume is gone, or GitHub deleted the runner. Only a reregister lets the
// agent have a registration token for a registered runner (the token policy), so the Control Plane asks for it.
func (s *Service) reregisterLost(ctx context.Context, id string) error {
	r, err := s.Repo.Runner(ctx, id)
	if err != nil {
		return err
	}
	now := s.Now()
	if r.Removed() || r.Registration != domain.RegistrationRegistered || r.Locked(now) || r.Repo.Gone || s.Blocked(ctx, r.Repo) != nil {
		return nil
	}
	s.mu.Lock()
	last, seen := s.rereg[id]
	s.mu.Unlock()
	if seen && now.Sub(last) < AutoReregisterQuiet {
		return nil
	}
	s.logger().Warn("the agent lost the runner's registration; sending reregister", "runner", id)
	if _, err = s.operateAs(ctx, auditapp.System(), id, domain.OpReregister, false); err != nil {
		return err
	}
	s.mu.Lock()
	if s.rereg == nil {
		s.rereg = map[string]time.Time{}
	}
	s.rereg[id] = now
	s.mu.Unlock()
	return nil
}

// reregisterAll sends the automatic reregisters, each in its own transaction after the status was stored: one
// that fails (node away, a race) is logged and tried again on a later report, never undoing the status.
func (s *Service) reregisterAll(ctx context.Context, ids []string) {
	for _, id := range ids {
		if err := s.Tx.InTx(ctx, func(ctx context.Context) error { return s.reregisterLost(ctx, id) }); err != nil &&
			!errors.Is(err, domain.ErrOperationInProgress) && !errors.Is(err, domain.ErrInvalidState) {
			s.logger().Warn("automatic reregister not sent", "runner", id, "err", err)
		}
	}
}

// lostReport reports whether x says the runner's registration is lost (the reason, never a free-text detail).
func lostReport(x protocol.WorkloadRunnerStatus) bool {
	return x.Reason == protocol.ReasonRegistrationLost
}

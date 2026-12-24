package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// Outbox workers: every GitHub call of the context happens here, never on a request or an agent's connection.

func decodeRequest(d messaging.Delivery) (requestPayload, error) {
	var p requestPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil || p.NodeID == "" || p.RunnerID == "" || p.RequestID == "" {
		return p, messaging.Permanent(fmt.Errorf("%s: bad payload", d.Topic))
	}
	return p, nil
}

// failureCode maps a GitHub failure onto the contract's answer codes.
func failureCode(err error) string {
	switch {
	case errors.Is(err, ErrGitHubPermission), errors.Is(err, ErrGitHubNotSetUp):
		return protocol.TokenCodeNotPermitted
	case errors.Is(err, ErrGitHubRateLimited):
		return protocol.TokenCodeRateLimited
	case errors.Is(err, ErrGitHubNotFound):
		return protocol.TokenCodeRepoUnavailable
	}
	return protocol.TokenCodeGitHubUnavailable
}

// githubFailed audits a failed GitHub call for a runner (KIN-A-30 §16: GitHub API errors); a refusal (cause, nil:
// none) of a suspended or refused installation says so.
func (s *Service) githubFailed(ctx context.Context, r domain.Runner, call, code string, cause error) error {
	details := map[string]string{"call": call, "code": code, "name": r.Name, "repository": r.Repo.FullName}
	if errors.Is(cause, ErrGitHubPermission) {
		switch x, held := s.Suspensions(ctx).Find(r.Repo); {
		case errors.Is(cause, ErrGitHubSuspended):
			details["reason"] = "installation_suspended"
		case held:
			details["reason"] = "installation_" + x.Reason()
		case errors.Is(cause, ErrGitHubRefused):
			details["reason"] = "installation_" + domain.RefusalForbidden
		}
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindGitHubCallFailed, Subject: subject(r.ID),
			Details: details})
	})
}

// Suspensions are the suspended or refused installations of the App in use: none when the syncs found them for another App.
func (s *Service) Suspensions(ctx context.Context) domain.Suspensions {
	s.mu.Lock()
	found, of := slices.Clone(s.suspended), s.suspendedApp
	s.mu.Unlock()
	if len(found) == 0 {
		return nil
	}
	if current, err := s.GitHub.App(ctx); err != nil || current != of {
		return nil
	}
	return found
}

// Blocked is why the repository's runners cannot be registered or managed: its installation is suspended or refused
// (domain.ErrInstallationSuspended, ErrInstallationRefused); nil: nothing blocks them.
func (s *Service) Blocked(ctx context.Context, r domain.Repository) error {
	if x, ok := s.Suspensions(ctx).Find(r); ok && !r.Gone {
		return x.Err()
	}
	return nil
}

// setSuspended takes the whole list of a listing of the App appID.
func (s *Service) setSuspended(appID int64, x domain.Suspensions) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.suspended, s.suspendedApp = x, appID
}

// addSuspended takes what a failed listing found: a part of the list, so it removes nothing of the same App's.
func (s *Service) addSuspended(appID int64, found domain.Suspensions) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.suspendedApp != appID {
		s.suspended, s.suspendedApp = nil, appID
	}
	for _, x := range found {
		i := slices.IndexFunc(s.suspended, func(y domain.Suspension) bool { return y.InstallationID == x.InstallationID })
		if i < 0 {
			s.suspended = append(s.suspended, x)
		} else {
			s.suspended[i] = x // the reason may have changed
		}
	}
}

// HandleToken mints the registration or remove token the agent asked for and sends it on the agent's live session
// only: the token is never stored, queued or logged. A failure is answered with its code (the agent asks again);
// the delivery itself succeeds, as a retried token would arrive too late anyway.
func (s *Service) HandleToken(ctx context.Context, d messaging.Delivery) error {
	p, err := decodeRequest(d)
	if err != nil {
		return err
	}
	answer := protocol.WorkloadsToken{RequestID: p.RequestID}
	r, err := s.Repo.Runner(ctx, p.RunnerID)
	switch {
	case errors.Is(err, domain.ErrNotFound) || err == nil && r.NodeID != p.NodeID:
		answer.Code = protocol.TokenCodeUnknownRunner
	case err != nil:
		return err
	case !r.TokenAllowed(p.Kind, s.Now()): // the state changed since the request
		answer.Code = protocol.TokenCodeNotPermitted
	case r.Repo.Gone:
		answer.Code = protocol.TokenCodeRepoUnavailable
	default:
		tok, exp, err := s.GitHub.Token(ctx, r.Repo, p.Kind)
		if err != nil {
			answer.Code = failureCode(err)
			if err := s.githubFailed(ctx, r, "token_"+p.Kind, answer.Code, err); err != nil {
				return err
			}
		} else {
			answer.Token, answer.ExpiresAt = tok, exp.Unix()
		}
	}
	if err := answer.Validate(); err != nil {
		s.logger().Error("refusing to send an invalid token answer", "node", p.NodeID, "runner", p.RunnerID)
		answer = protocol.WorkloadsToken{RequestID: p.RequestID, Code: protocol.TokenCodeGitHubUnavailable}
	}
	return s.sendLive(ctx, p.NodeID, protocol.TypeWorkloadsToken, answer)
}

// HandleLabels removes or restores the runner's custom labels on GitHub and answers the agent.
func (s *Service) HandleLabels(ctx context.Context, d messaging.Delivery) error {
	p, err := decodeRequest(d)
	if err != nil {
		return err
	}
	answer := protocol.WorkloadsLabelsResult{RequestID: p.RequestID}
	r, err := s.Repo.Runner(ctx, p.RunnerID)
	switch {
	case errors.Is(err, domain.ErrNotFound) || err == nil && (r.NodeID != p.NodeID || r.GitHubRunnerID == 0 || r.Repo.Gone):
		answer.Code = protocol.LabelsCodeRunnerNotFound
	case err != nil:
		return err
	default:
		err = s.ownRegistration(ctx, r)
		if err == nil && p.Op == protocol.LabelsRestore {
			err = s.GitHub.SetLabels(ctx, r.Repo, r.GitHubRunnerID, r.Spec.Labels)
		} else if err == nil {
			err = s.GitHub.RemoveLabels(ctx, r.Repo, r.GitHubRunnerID)
		}
		if err != nil {
			answer.Code = failureCode(err)
			if errors.Is(err, ErrGitHubNotFound) {
				answer.Code = protocol.LabelsCodeRunnerNotFound
			}
			if err := s.githubFailed(ctx, r, "labels_"+p.Op, answer.Code, err); err != nil {
				return err
			}
		}
	}
	answer.OK = answer.Code == ""
	return s.sendLive(ctx, p.NodeID, protocol.TypeWorkloadsLabelsResult, answer)
}

// ownRegistration checks that GitHub lists the runner's registration id under the runner's own name. The id comes
// from the agent (the runner's .runner file, which a workflow could rewrite): labels are changed only on a runner
// that is this one, never on another runner of the repository (KIN-221). ErrGitHubNotFound: not this runner's.
func (s *Service) ownRegistration(ctx context.Context, r domain.Runner) error {
	listed, err := s.GitHub.Runners(ctx, r.Repo)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(listed, func(g GitHubRunner) bool { return g.ID == r.GitHubRunnerID && g.Name == r.Name }) {
		return nil
	}
	if slices.ContainsFunc(listed, func(g GitHubRunner) bool { return g.ID == r.GitHubRunnerID }) {
		s.logger().Warn("refusing a labels change on a GitHub runner whose name is not the runner's", "runner", r.ID,
			"githubRunnerId", r.GitHubRunnerID)
	}
	return ErrGitHubNotFound
}

// HandleSync reconciles with GitHub (every 5 minutes and on the Owner's refresh): the App's repositories by id
// (a rename updates the name everywhere, a repository gone disables its runners with repo_unavailable), then every
// registered runner against its repository's runners on GitHub (one missing → registration_lost: the next apply
// asks the agent to register it again). A rate limit or outage fails the delivery: the outbox retries it later.
func (s *Service) HandleSync(ctx context.Context, _ messaging.Delivery) error {
	appID, err := s.GitHub.App(ctx)
	if errors.Is(err, ErrGitHubNotSetUp) {
		return nil
	}
	if err != nil {
		return err
	}
	repos, suspended, err := s.GitHub.Repositories(ctx)
	if errors.Is(err, ErrGitHubNotSetUp) {
		return nil
	}
	// Nothing to read is a complete listing all the same: it is stored, then reported (KIN-621).
	var nothing error
	if errors.Is(err, ErrGitHubNothingRead) {
		nothing, err = err, nil
	}
	if err != nil {
		// A restarted Control Plane learns of suspensions even while the listing fails.
		if len(suspended) > 0 {
			if current, appErr := s.GitHub.App(ctx); appErr == nil && current == appID {
				s.addSuspended(appID, suspended)
			}
		}
		if errors.Is(err, ErrGitHubPermission) {
			return messaging.Permanent(err)
		}
		return err
	}
	if stale, err := s.syncRepositories(ctx, appID, repos, suspended); err != nil || stale {
		return err
	}
	s.setSuspended(appID, suspended)
	for _, x := range suspended {
		if x.Refusal != "" {
			s.logger().Warn("GitHub refuses an installation of the App; its repositories are left as they are",
				"account", x.Account, "reason", x.Refusal)
		}
	}
	rs, err := s.Repo.Runners(ctx, "")
	if err != nil {
		return err
	}
	// The registrations known before each listing: only these can be found lost by it (a runner registering while
	// GitHub is asked is not).
	known := map[int64]map[string]int64{}
	byRepo := map[int64]domain.Repository{}
	for _, r := range rs {
		if r.Registration != domain.RegistrationRegistered || r.Repo.Gone || r.Removed() || suspended.Holds(r.Repo) {
			continue
		}
		if known[r.Repo.ID] == nil {
			known[r.Repo.ID], byRepo[r.Repo.ID] = map[string]int64{}, r.Repo
		}
		known[r.Repo.ID][r.ID] = r.GitHubRunnerID
	}
	// One error per cause: repositories that fail alike do not repeat it in the message's error.
	var retry error
	failed := map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(known)) {
		listed, err := s.GitHub.Runners(ctx, byRepo[id])
		switch {
		case errors.Is(err, ErrGitHubNotFound):
			continue // the repository vanished since the listing: the next sync marks it gone
		case errors.Is(err, ErrGitHubPermission):
			s.logger().Warn("GitHub refused listing a repository's runners", "repository", byRepo[id].FullName, "err", err)
			continue // one repository's permission problem does not stop the others
		case errors.Is(err, ErrGitHubAnswerTooLarge): // asking again gives the same answer
			s.logger().Warn("a repository's runner list is larger than Kindevai reads", "repository", byRepo[id].FullName, "err", err)
			continue
		case err != nil:
			if cause := SyncCause(err.Error()); !failed[cause] { // rate limit or outage: the rest go on, the outbox retries later
				failed[cause], retry = true, errors.Join(retry, err)
			}
			continue
		}
		if err := s.syncRegistrations(ctx, id, known[id], listed); err != nil {
			return err
		}
	}
	if err := s.Repo.PurgeDecisions(ctx, s.Now().Add(-DecisionRetention)); err != nil {
		return err
	}
	if retry != nil {
		return retry
	}
	// The person sees it as a dead message; GitHub answered, so the circuit of the other calls stays closed.
	return messaging.Permanent(nothing)
}

// waitHint is the time a rate limit asks to wait, different at every failure.
var waitHint = regexp.MustCompile(`retry in \d+s`)

// SyncCause is what of a failed sync's error text stays the same while the problem does (KIN-630): the distinct
// lines of joined errors in a fixed order, without waiting times.
func SyncCause(text string) string {
	lines := strings.Split(waitHint.ReplaceAllString(text, "retry later"), "\n")
	slices.Sort(lines)
	return strings.Join(slices.Compact(lines), "\n")
}

// syncRepositories stores what the App appID listed. stale: another App took over meanwhile (KIN-613), so the listing says
// nothing about the repositories any more; the switch queues a sync of its own. The repositories of a suspended or refused
// installation are missing from the listing without saying anything about them: they stay as they are.
func (s *Service) syncRepositories(ctx context.Context, appID int64, listed []domain.Repository, suspended domain.Suspensions) (stale bool, err error) {
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		current, err := s.GitHub.App(ctx)
		if err != nil && !errors.Is(err, ErrGitHubNotSetUp) {
			return err
		}
		if stale = err != nil || current != appID; stale {
			return nil
		}
		now := s.Now()
		// The privacy before this listing: a runner's repository privacy is read from the stored listing, which is
		// about to change, and a change is what the runners react to (KIN-217 host-socket, KIN-223 dind).
		before, err := s.Repo.Repositories(ctx)
		if err != nil {
			return err
		}
		wasPrivate := make(map[int64]bool, len(before))
		for _, r := range before {
			wasPrivate[r.ID] = r.Private
		}
		seen := map[int64]domain.Repository{}
		for _, r := range listed {
			r.Gone, r.SyncedAt = false, now
			seen[r.ID] = r
			if err := s.Repo.SaveRepository(ctx, r); err != nil {
				return err
			}
		}
		known, err := s.Repo.Repositories(ctx)
		if err != nil {
			return err
		}
		for _, r := range known {
			if _, ok := seen[r.ID]; !ok && !r.Gone && !suspended.Holds(r) {
				r.Gone = true
				seen[r.ID] = r
				if err := s.Repo.SaveRepository(ctx, r); err != nil {
					return err
				}
			}
		}
		rs, err := s.Repo.Runners(ctx, "")
		if err != nil {
			return err
		}
		nodes := map[string]bool{}
		for _, r := range rs {
			repo, ok := seen[r.Repo.ID]
			if !ok {
				continue
			}
			wasGone := r.Repo.Gone
			old := r.Repo.FullName
			r.Repo.Private = wasPrivate[r.Repo.ID]
			wasPublicDind := r.PublicDind()
			renamed, disabled := r.RepoChanged(repo, now)
			if !r.Removed() && wasPublicDind != r.PublicDind() {
				if err := s.publicDindChanged(ctx, r); err != nil {
					return err
				}
			}
			if !renamed && !disabled && wasGone == repo.Gone && r.Repo.InstallationID == repo.InstallationID {
				continue
			}
			if err := s.Repo.SaveRunner(ctx, r); err != nil {
				return err
			}
			if renamed || disabled {
				nodes[r.NodeID] = true
			}
			if renamed {
				if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindRepoRenamed, Subject: subject(r.ID),
					Details: map[string]string{"from": old, "to": repo.FullName, "repositoryId": strconv.FormatInt(repo.ID, 10)}}); err != nil {
					return err
				}
			}
			if disabled && !repo.Gone { // the repository is back: the runners it disabled run again
				if err := s.clear(ctx, r, AlertProblem, domain.ReasonRepoUnavailable); err != nil {
					return err
				}
			}
			if disabled && r.Status.Reason == domain.ReasonPublicRepository {
				if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindRepoUnavailable, Subject: subject(r.ID),
					Details: map[string]string{"repository": repo.FullName, "repositoryId": strconv.FormatInt(repo.ID, 10),
						"reason": domain.ReasonPublicRepository}}); err != nil {
					return err
				}
				if err := s.raise(ctx, r, AlertProblem, domain.ReasonPublicRepository); err != nil {
					return err
				}
			}
			if disabled && repo.Gone {
				if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindRepoUnavailable, Subject: subject(r.ID),
					Details: map[string]string{"repository": repo.FullName, "repositoryId": strconv.FormatInt(repo.ID, 10)}}); err != nil {
					return err
				}
				if err := s.raise(ctx, r, AlertProblem, domain.ReasonRepoUnavailable); err != nil {
					return err
				}
			}
		}
		return s.applyAll(ctx, nodes)
	})
	return stale, err
}

// publicDindChanged warns the Owner that a dind runner's repository turned public (its privileged sidecar is
// reachable from workflows of forks' pull requests), or withdraws the warning. The runner keeps running: stopping
// working deployments is the Owner's call (KIN-223).
func (s *Service) publicDindChanged(ctx context.Context, r domain.Runner) error {
	if !r.PublicDind() {
		return s.clear(ctx, r, AlertProblem, ReasonPublicRepositoryDind)
	}
	if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindRepoPublic, Subject: subject(r.ID),
		Details: map[string]string{"repository": r.Repo.FullName, "repositoryId": strconv.FormatInt(r.Repo.ID, 10),
			"dockerMode": domain.ModeDind}}); err != nil {
		return err
	}
	return s.raise(ctx, r, AlertProblem, ReasonPublicRepositoryDind)
}

func (s *Service) syncRegistrations(ctx context.Context, repoID int64, known map[string]int64, listed []GitHubRunner) error {
	// A registration counts only under the runner's own name: an id the agent reported that GitHub lists under
	// another name (another runner's) is lost, and the agent registers the runner again (KIN-221).
	names := make(map[int64]string, len(listed))
	for _, g := range listed {
		names[g.ID] = g.Name
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		rs, err := s.Repo.Runners(ctx, "")
		if err != nil {
			return err
		}
		nodes := map[string]bool{}
		for _, r := range rs {
			name, listedID := names[r.GitHubRunnerID]
			if r.Repo.ID != repoID || listedID && name == r.Name || known[r.ID] != r.GitHubRunnerID {
				continue
			}
			lost := r.GitHubRunnerID
			if !r.LoseRegistration(s.Now()) {
				continue
			}
			if err := s.Repo.SaveRunner(ctx, r); err != nil {
				return err
			}
			nodes[r.NodeID] = true
			if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.System(), Kind: KindRegistrationLost, Subject: subject(r.ID),
				Details: map[string]string{"name": r.Name, "repository": r.Repo.FullName,
					"githubRunnerId": strconv.FormatInt(lost, 10)}}); err != nil {
				return err
			}
			if err := s.raise(ctx, r, AlertProblem, domain.ReasonRegistrationLost); err != nil {
				return err
			}
		}
		return s.applyAll(ctx, nodes)
	})
}

func (s *Service) applyAll(ctx context.Context, nodes map[string]bool) error {
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		err := s.apply(ctx, id)
		if errors.Is(err, protocol.ErrAgentUpdateRequired) { // KIN-231: one outdated agent never wedges the sync
			s.logger().Warn("skipping a node whose agent does not implement workloads.apply; update the agent",
				"node", id, "err", err)
			continue
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// SyncInterval is how often the Control Plane reconciles with GitHub (KIN-A-31 §6).
const SyncInterval = 5 * time.Minute

// ScheduleSync queues the periodic sync of the current 5-minute slot (once per slot, whoever asks).
func (s *Service) ScheduleSync(ctx context.Context) error {
	slot := s.Now().Unix() / int64(SyncInterval/time.Second)
	return s.enqueueSync(ctx, "ghrunners-sync/"+strconv.FormatInt(slot, 10), "periodic")
}

// enqueueSync queues a sync. All share one ordering key: an older sync never runs beside or after a newer one, so it
// cannot restore what the newer one corrected.
func (s *Service) enqueueSync(ctx context.Context, key, reason string) error {
	return s.enqueueOrdered(ctx, AdapterGitHub, TopicSync, key, syncOrder, map[string]string{"reason": reason})
}

const syncOrder = "ghrunners-sync"

// RunSync queues a sync now and every SyncInterval (with up to 30 s of jitter) until ctx ends. The first has no key, so
// it is never dropped as a duplicate of the slot's: a restarted process has to learn what only GitHub knows (KIN-619).
func (s *Service) RunSync(ctx context.Context) {
	err := s.enqueueSync(ctx, "", "start")
	for {
		if err != nil && ctx.Err() == nil {
			s.logger().Warn("scheduling the GitHub runners sync", "err", err)
		}
		jitter := time.Duration(rand.Int64N(int64(30 * time.Second))) //nolint:gosec // G404: spreading load, not security
		t := time.NewTimer(SyncInterval + jitter)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		err = s.ScheduleSync(ctx)
	}
}

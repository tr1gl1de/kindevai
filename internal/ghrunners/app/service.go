// Package app implements the ghrunners use cases (KIN-214): deploy and lifecycle of GitHub Actions runners on nodes,
// the node's desired state as workloads.apply in the runner's durable command log, the agent's reports, and every
// GitHub call (registration/remove tokens, labels, the 5-minute sync) in outbox workers, never in a request.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// Audit kinds (KB KIN-A-30 §16).
const (
	KindDeployed           = "ghrunner.deployed"
	KindUpdated            = "ghrunner.updated"
	KindOperation          = "ghrunner.operation_requested"
	KindRemoveRequested    = "ghrunner.remove_requested"
	KindRemoved            = "ghrunner.removed"
	KindActionFailed       = "ghrunner.action_failed"
	KindAutoSuspended      = "ghrunner.auto_suspended"
	KindAutoResumed        = "ghrunner.auto_resumed"
	KindRegistrationLost   = "ghrunner.registration_lost"
	KindRepoRenamed        = "ghrunner.repo_renamed"
	KindRepoUnavailable    = "ghrunner.repo_unavailable"
	KindPolicyChanged      = "ghrunner.policy_changed"
	KindWorkloadsRefused   = "ghrunner.workloads_refused"
	KindGitHubCallFailed   = "ghrunner.github_call_failed"
	KindReposSyncRequested = "ghrunner.repositories_refresh_requested"
	// KindCriticalAppsChanged: the Owner flagged (or unflagged) a node as hosting critical third-party applications.
	KindCriticalAppsChanged = "ghrunner.critical_apps_changed"
	// KindScheduleChanged: a node's schedule / on_boot policy or a runner's schedule override changed (KIN-216).
	KindScheduleChanged = "ghrunner.schedule_changed"
	// KindRepoPublic: the repository of a dind runner turned public (KIN-223): the runner keeps running, the Owner is
	// warned (problem alert, reason ReasonPublicRepositoryDind).
	KindRepoPublic = "ghrunner.repo_public"
)

// Outbox topics. The GitHub ones run under the "github" adapter, so its circuit breaker gates them.
const (
	AdapterGitHub = "github"
	TopicToken    = "github.runner_token"
	TopicLabels   = "github.runner_labels"
	TopicSync     = "github.runners_sync"
	// TopicDeleteRunner deletes a removed runner's leftover GitHub registration (KIN-217).
	TopicDeleteRunner = "github.runner_delete"
	AdapterAlerts     = "alerts"
	TopicAlertRaised  = "alerts.ghrunner_raised"
	TopicAlertCleared = "alerts.ghrunner_cleared"
)

// Alert kinds carried in TopicAlertRaised.
const (
	AlertSuspended = "suspended" // the governor suspended the runner (resource pressure, schedule, …)
	AlertProblem   = "problem"   // failed, registration lost, repository unavailable
)

// ReasonPublicRepositoryDind is the problem alert's reason for a dind runner of a repository that turned public
// (KIN-223); the runner's own status is unchanged.
const (
	ReasonPublicRepositoryDind = "public_repository_dind"
)

// GitHub port errors: the adapter wraps every failure in one of these.
var (
	ErrGitHubPermission  = errors.New("github: the app lacks Administration: Read and write")
	ErrGitHubNotFound    = errors.New("github: not found")
	ErrGitHubRateLimited = errors.New("github: rate limited")
	ErrGitHubUnavailable = errors.New("github: unavailable")
	ErrGitHubNotSetUp    = errors.New("github: the app is not configured")
	// ErrGitHubSuspended: the repository's account has suspended the App (KIN-619): refused until the account lifts it.
	ErrGitHubSuspended = fmt.Errorf("installation suspended: %w", ErrGitHubPermission)
	// ErrGitHubRefused: GitHub refuses the call for a reason that is not a missing permission (KIN-621).
	ErrGitHubRefused = fmt.Errorf("refused: %w", ErrGitHubPermission)
	// ErrGitHubNothingRead: no installation could be read and at least one is refused (KIN-621). Unlike other errors of
	// Repositories it comes with the whole list of them.
	ErrGitHubNothingRead = fmt.Errorf("no installation of the GitHub App can be read: %w", ErrGitHubPermission)
	// ErrGitHubAnswerTooLarge: GitHub answered with more than Kindevai reads (KIN-347): no outage, and no use retrying.
	ErrGitHubAnswerTooLarge = errors.New("github: answer too large for Kindevai")
)

// GitHubRunner is a runner registration as GitHub lists it.
type GitHubRunner struct {
	ID   int64
	Name string
}

// GitHub is the GitHub App as the outbox workers need it; called only from outbox handlers.
type GitHub interface {
	// App is the id of the App in use (ErrGitHubNotSetUp: none); it asks nothing of GitHub and may run in a transaction.
	App(ctx context.Context) (int64, error)
	// Repositories lists the repositories of every installation of the App but the suspended or refused ones, which
	// are returned apart. With an error the suspensions are those found before it: a part of them, never all for sure.
	Repositories(ctx context.Context) ([]domain.Repository, domain.Suspensions, error)
	Runners(ctx context.Context, repo domain.Repository) ([]GitHubRunner, error)
	// Token mints a registration or remove token (protocol.TokenRegistration/TokenRemove) just in time.
	Token(ctx context.Context, repo domain.Repository, kind string) (token string, expiresAt time.Time, err error)
	SetLabels(ctx context.Context, repo domain.Repository, githubRunnerID int64, labels []string) error
	RemoveLabels(ctx context.Context, repo domain.Repository, githubRunnerID int64) error
	// DeleteRunner deletes a registration (ErrGitHubNotFound: already gone).
	DeleteRunner(ctx context.Context, repo domain.Repository, githubRunnerID int64) error
}

// Decision is one governor decision as stored.
type Decision struct {
	NodeID     string
	ID         string
	RunnerID   string
	At         time.Time
	Action     string
	Reason     string
	Detail     string
	ReceivedAt time.Time
}

// Repo stores the context; every method runs on the caller's transaction.
type Repo interface {
	Node(ctx context.Context, id string) (domain.Node, error) // a node never seen: Node{ID: id}
	SaveNode(ctx context.Context, n domain.Node) error
	Runners(ctx context.Context, nodeID string) ([]domain.Runner, error) // "" = all
	Runner(ctx context.Context, id string) (domain.Runner, error)        // domain.ErrNotFound
	CreateRunner(ctx context.Context, r domain.Runner) error
	SaveRunner(ctx context.Context, r domain.Runner) error
	DeleteRunner(ctx context.Context, id string) error
	Repositories(ctx context.Context) ([]domain.Repository, error)
	Repository(ctx context.Context, id int64) (domain.Repository, error) // domain.ErrNotFound
	SaveRepository(ctx context.Context, r domain.Repository) error
	// RecordDecision stores a decision once; false when (node, id) was stored before.
	RecordDecision(ctx context.Context, d Decision) (bool, error)
	Decisions(ctx context.Context, nodeID string, limit int) ([]Decision, error)
	PurgeDecisions(ctx context.Context, before time.Time) error
}

// NodeInfo is a node as the runners context knows it.
type NodeInfo struct {
	ID       string
	Hostname string
	Approved bool
	Online   bool
	// Modes are the Docker modes of Capabilities.Workloads (nil: not started with --ci-workloads, or it refuses).
	Modes       []string
	Workloads   bool // Capabilities.Workloads present
	Threads     int
	MemoryBytes int64
}

// Nodes reads the runners context.
type Nodes interface {
	Node(ctx context.Context, id string) (NodeInfo, error) // domain.ErrNotFound
}

// Commands appends to a runner's durable command log (runners Channel.Send) inside the caller's transaction.
type Commands interface {
	Send(ctx context.Context, runnerID, id, kind string, body any) error
}

// Outbox stores outbound messages atomically with the change.
type Outbox interface {
	Enqueue(ctx context.Context, m messaging.Message) error
}

// TxRunner runs a unit of work.
type TxRunner interface {
	InTx(ctx context.Context, fn func(ctx context.Context) error) error
}

// AuditLog records audit entries in the caller's transaction.
type AuditLog interface {
	Record(ctx context.Context, e auditapp.Entry) error
}

// SendFunc writes one message to a live agent session.
type SendFunc func(ctx context.Context, typ string, payload any) error

// Service implements the ghrunners use cases.
type Service struct {
	Repo     Repo
	Nodes    Nodes
	Commands Commands
	Outbox   Outbox
	Tx       TxRunner
	Audit    AuditLog
	GitHub   GitHub
	Now      func() time.Time
	NewID    func() string // action and request ids
	Logger   *slog.Logger

	mu       sync.Mutex
	sessions map[string]liveSession    // node id → its live session
	logs     map[string]LogsView       // runner id → the latest logs answer
	pending  map[string]string         // logs action id → runner id
	requests map[string]requestWindow  // node id → its token/labels requests in the current window
	rereg    map[string]time.Time      // runner id → its last automatic reregister
	decided  map[string]decisionWindow // node id → its governor decisions in the current window (KIN-224)
	dropped  map[string]int64          // node id → governor decisions dropped over the limit since start
	audited  map[string]string         // node id + runner id → the last audited decision class and reason
	statusMu map[string]*sync.Mutex    // node id → serializes its statuses
	// suspended are the installations of the App suspendedApp found suspended or refused by the syncs. Not stored: GitHub says it
	// again at every sync.
	suspended    domain.Suspensions
	suspendedApp int64
}

type liveSession struct {
	id   string
	send SendFunc
}

func (s *Service) logger() *slog.Logger {
	if s.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return s.Logger
}

func ownerOnly(p auth.Principal) error {
	if !p.Owner {
		return domain.ErrForbidden
	}
	return nil
}

func subject(id string) string     { return "ghrunner:" + id }
func nodeSubject(id string) string { return "runner:" + id }

// Attach registers a node's live session (for the just-in-time answers that must never be stored); the returned
// func detaches it.
func (s *Service) Attach(nodeID, sessionID string, send SendFunc) (detach func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions == nil {
		s.sessions = map[string]liveSession{}
	}
	s.sessions[nodeID] = liveSession{id: sessionID, send: send}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if cur, ok := s.sessions[nodeID]; ok && cur.id == sessionID {
			delete(s.sessions, nodeID)
		}
	}
}

// sendLive answers on the node's live session; an offline node is not an error (the agent asks again).
func (s *Service) sendLive(ctx context.Context, nodeID, typ string, payload any) error {
	s.mu.Lock()
	sess, ok := s.sessions[nodeID]
	s.mu.Unlock()
	if !ok {
		s.logger().Info("node offline, answer dropped", "node", nodeID, "type", typ)
		return nil
	}
	if err := sess.send(ctx, typ, payload); err != nil {
		s.logger().Warn("answering the node", "node", nodeID, "type", typ, "err", err)
	}
	return nil
}

// apply bumps the node's generation and queues its full desired state as workloads.apply in the node's command log,
// in the caller's transaction. Runners being removed get the generation that carried their removal.
func (s *Service) apply(ctx context.Context, nodeID string) error {
	n, err := s.Repo.Node(ctx, nodeID)
	if err != nil {
		return err
	}
	rs, err := s.Repo.Runners(ctx, nodeID)
	if err != nil {
		return err
	}
	gen := n.Next()
	a := protocol.WorkloadsApply{Generation: gen, Policy: DefaultPolicy(), Runners: make([]protocol.WorkloadRunner, 0, len(rs))}
	if n.PolicyJSON != "" {
		if a.Policy, err = decodePolicy(n.PolicyJSON); err != nil {
			return err
		}
	}
	if a.Schedule, err = decodeSchedule(n.ScheduleJSON); err != nil {
		return err
	}
	a.OnBoot = n.OnBoot
	if n.BudgetCPUMillis > 0 || n.BudgetMemoryBytes > 0 {
		a.Budget = &protocol.WorkloadBudget{CPUMillis: n.BudgetCPUMillis, MemoryBytes: n.BudgetMemoryBytes}
	}
	for _, r := range rs {
		if r.Removed() && r.RemovedGeneration == 0 {
			r.RemovedGeneration = gen
			if err := s.Repo.SaveRunner(ctx, r); err != nil {
				return err
			}
		}
		w := Wire(r)
		if w.Schedule, err = decodeSchedule(r.ScheduleJSON); err != nil {
			return err
		}
		a.Runners = append(a.Runners, w)
	}
	if err := a.Validate(); err != nil {
		return fmt.Errorf("building workloads.apply: %w", err)
	}
	if err := s.Repo.SaveNode(ctx, n); err != nil {
		return err
	}
	return s.Commands.Send(ctx, nodeID, protocol.ApplyCommandID(gen), protocol.CommandWorkloadsApply, a)
}

// Wire is the runner's desired spec on the wire.
func Wire(r domain.Runner) protocol.WorkloadRunner {
	sp := r.Spec
	return protocol.WorkloadRunner{ID: r.ID, Name: r.Name,
		Repository:     protocol.WorkloadRepository{ID: r.Repo.ID, FullName: r.Repo.FullName},
		GitHubRunnerID: r.GitHubRunnerID, Labels: sp.Labels, Image: sp.Image, DockerMode: sp.DockerMode,
		SidecarImage: sp.SidecarImage, TrustedHostSocket: sp.TrustedHostSocket, Desired: r.Desired,
		ManualOff: r.ManualOff, Priority: sp.Priority, DrainTimeoutSec: sp.DrainTimeoutSec,
		Resources: protocol.WorkloadResources{CPUMillis: sp.Resources.CPUMillis, MemoryBytes: sp.Resources.MemoryBytes,
			SwapBytes: sp.Resources.SwapBytes, CPUWeight: sp.Resources.CPUWeight}}
}

// wireError turns a contract violation of the spec into a validation error naming what is wrong.
func wireError(field string, err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, protocol.ErrWorkloadsField) {
		code := strings.TrimPrefix(err.Error(), protocol.ErrWorkloadsField.Error()+": ")
		return &domain.ValidationError{Field: field, Code: code}
	}
	return err
}

// raise queues an alert of the runner (deduplicated by key in the Alert Center); a runner's raises and clears are
// delivered in order.
func (s *Service) raise(ctx context.Context, r domain.Runner, kind, reason string) error {
	key := AlertKey(kind, r.ID, reason)
	return s.enqueueOrdered(ctx, AdapterAlerts, TopicAlertRaised, key+"/"+s.Now().UTC().Format(time.RFC3339Nano),
		"ghrunner/"+r.ID, map[string]string{"dedupKey": key, "kind": kind, "runnerId": r.ID, "nodeId": r.NodeID, "name": r.Name,
			"repository": r.Repo.FullName, "reason": reason})
}

func (s *Service) clear(ctx context.Context, r domain.Runner, kind, reason string) error {
	key := AlertKey(kind, r.ID, reason)
	return s.enqueueOrdered(ctx, AdapterAlerts, TopicAlertCleared, key+"/cleared/"+s.Now().UTC().Format(time.RFC3339Nano),
		"ghrunner/"+r.ID, map[string]string{"dedupKey": key})
}

// AlertKey groups a runner's alerts: ghrunner.suspended:<id>:<reason> (KIN-A-31) and ghrunner.problem:<id>:<reason>.
func AlertKey(kind, runnerID, reason string) string {
	if reason == "" {
		reason = "unknown"
	}
	return "ghrunner." + kind + ":" + runnerID + ":" + reason
}

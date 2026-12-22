package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// Pinned defaults (KIN-A-31 §9.2): the runner image and the dind sidecar, by digest.
const (
	DefaultImage        = "ghcr.io/actions/actions-runner:2.339.0@sha256:10b27a808cadac719f97ba54e0aad3f97de2809fae33a9d7c0e7173147952359"
	DefaultSidecarImage = "docker:29.8.1-dind@sha256:3f3c01aaaebf7cce837356b688b7c059a4749f10bd7660dec7c58fc454a283f0"
	DefaultCPUMillis    = 2000
	DefaultMemoryBytes  = 4 << 30
	DefaultPriority     = 50
)

// DefaultLabels are the custom labels of a runner deployed without any (registration uses --no-default-labels, so
// "self-hosted" must be explicit for `runs-on: self-hosted`).
var DefaultLabels = []string{"self-hosted", "kindevai"}

// SpecInput is the Owner's runner spec; zero values take the defaults.
type SpecInput struct {
	Labels            []string
	Image             string
	DockerMode        string
	TrustedHostSocket bool
	CPUMillis         int64
	MemoryBytes       int64
	SwapBytes         int64
	CPUWeight         int
	Priority          *int
	DrainTimeoutSec   *int64
}

func (in SpecInput) spec() domain.Spec {
	sp := domain.Spec{Labels: in.Labels, Image: in.Image, DockerMode: in.DockerMode, TrustedHostSocket: in.TrustedHostSocket,
		Resources: domain.Resources{CPUMillis: in.CPUMillis, MemoryBytes: in.MemoryBytes, SwapBytes: in.SwapBytes,
			CPUWeight: in.CPUWeight}, Priority: DefaultPriority, DrainTimeoutSec: protocol.DefaultDrainTimeoutSec}
	if len(sp.Labels) == 0 {
		sp.Labels = slices.Clone(DefaultLabels)
	}
	if sp.Image == "" {
		sp.Image = DefaultImage
	}
	if sp.DockerMode == protocol.DockerModeDind {
		sp.DockerMode = ""
	}
	if sp.DockerMode == "" {
		sp.SidecarImage = DefaultSidecarImage
	}
	if sp.Resources.CPUMillis == 0 {
		sp.Resources.CPUMillis = DefaultCPUMillis
	}
	if sp.Resources.MemoryBytes == 0 {
		sp.Resources.MemoryBytes = DefaultMemoryBytes
	}
	if in.Priority != nil {
		sp.Priority = *in.Priority
	}
	if in.DrainTimeoutSec != nil {
		sp.DrainTimeoutSec = *in.DrainTimeoutSec
	}
	return sp
}

// DeployInput deploys Count runners of one repository on each of NodeIDs.
type DeployInput struct {
	NodeIDs      []string
	Count        int
	RepositoryID int64
	Spec         SpecInput
	// ConfirmOversubscription is the Owner's explicit consent to limits beyond the node's capacity.
	ConfirmOversubscription bool
	// ConfirmCriticalApps is the Owner's explicit consent to host-socket on a node hosting third-party applications.
	ConfirmCriticalApps bool
	// ConfirmPublicDind is the Owner's explicit consent to dind (a privileged sidecar) for a public repository
	// (KIN-223; the HTTP layer asks a step-up for it).
	ConfirmPublicDind bool
}

// checkWire validates a runner against the wire contract (formats, limits).
func checkWire(r domain.Runner) error { return wireError("spec", Wire(r).Validate()) }

// supports checks the node can run the spec's Docker mode.
func supports(info NodeInfo, mode string) error {
	if !info.Approved {
		return domain.ErrNodeUnavailable
	}
	if mode == "" {
		mode = protocol.DockerModeDind
	}
	if !slices.Contains(info.Modes, mode) {
		return domain.ErrWorkloadsUnsupported
	}
	return nil
}

// Deploy creates the runners and sends every node its new desired state (Owner only, audited). The whole deploy is
// one transaction: a node that cannot take its runners refuses all of them.
func (s *Service) Deploy(ctx context.Context, actor auth.Principal, in DeployInput) ([]domain.Runner, error) {
	if err := ownerOnly(actor); err != nil {
		return nil, err
	}
	if in.Count < 1 || in.Count > domain.MaxDeployCount {
		return nil, &domain.ValidationError{Field: "count", Code: "out_of_range"}
	}
	nodes := slices.Clone(in.NodeIDs)
	slices.Sort(nodes)
	if len(nodes) == 0 || len(slices.Compact(nodes)) != len(in.NodeIDs) || len(nodes) > domain.MaxBulk {
		return nil, &domain.ValidationError{Field: "nodeIds", Code: "invalid"}
	}
	if d := in.Spec.DrainTimeoutSec; d != nil {
		if err := domain.CheckDrainTimeout(*d); err != nil {
			return nil, err
		}
	}
	sp := in.Spec.spec()
	if sp.DockerMode == protocol.DockerModeHostSocket && !sp.TrustedHostSocket {
		return nil, &domain.ValidationError{Field: "trustedHostSocket", Code: "required"}
	}
	// The spec is checked against the contract first: a bad spec is a 422 whatever the node or the budget.
	probe, err := domain.NewRunner("probe", nodes[0], domain.Repository{ID: 1, FullName: "probe/probe"}, sp, actor.UserID, s.Now())
	if err != nil {
		return nil, err
	}
	if err := checkWire(probe); err != nil {
		return nil, err
	}
	infos := map[string]NodeInfo{}
	for _, id := range nodes {
		info, err := s.node(ctx, id)
		if err != nil {
			return nil, err
		}
		if err := supports(info, sp.DockerMode); err != nil {
			return nil, err
		}
		infos[id] = info
	}
	var out []domain.Runner
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		repo, err := s.Repo.Repository(ctx, in.RepositoryID)
		if errors.Is(err, domain.ErrNotFound) {
			return domain.ErrRepoUnavailable
		} else if err != nil {
			return err
		}
		if s.Suspended(ctx, repo) {
			return domain.ErrInstallationSuspended
		}
		now := s.Now()
		for _, nodeID := range nodes {
			existing, err := s.Repo.Runners(ctx, nodeID)
			if err != nil {
				return err
			}
			if len(existing)+in.Count > domain.MaxRunnersPerNode {
				return domain.ErrNodeFull
			}
			n, err := s.Repo.Node(ctx, nodeID)
			if err != nil {
				return err
			}
			info := infos[nodeID]
			if err := domain.CheckPublicDind(sp.DockerMode, repo, in.ConfirmPublicDind); err != nil {
				return err
			}
			if sp.DockerMode == protocol.DockerModeHostSocket {
				if err := s.checkHostSocket(ctx, nodeID, repo, in.ConfirmCriticalApps); err != nil {
					return err
				}
			}
			add := make([]domain.Resources, in.Count)
			for i := range add {
				add[i] = sp.Resources
			}
			if err := domain.CheckBudget(domain.NodeCapacity(n, info.Threads, info.MemoryBytes), domain.Allocated(existing),
				add, in.ConfirmOversubscription); err != nil {
				return err
			}
			for range in.Count {
				r, err := domain.NewRunner(domain.NewID(), nodeID, repo, sp, actor.UserID, now)
				if err != nil {
					return err
				}
				if err := checkWire(r); err != nil {
					return err
				}
				if err := s.Repo.CreateRunner(ctx, r); err != nil {
					return err
				}
				if err := s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindDeployed,
					Subject: subject(r.ID), Details: map[string]string{"node": nodeID, "name": r.Name,
						"repository": repo.FullName, "repositoryId": strconv.FormatInt(repo.ID, 10),
						"dockerMode": Wire(r).EffectiveDockerMode(), "cpuMillis": strconv.FormatInt(sp.Resources.CPUMillis, 10),
						"memoryBytes":         strconv.FormatInt(sp.Resources.MemoryBytes, 10),
						"oversubscribe":       strconv.FormatBool(in.ConfirmOversubscription),
						"confirmCriticalApps": strconv.FormatBool(in.ConfirmCriticalApps),
						"confirmPublicDind":   strconv.FormatBool(in.ConfirmPublicDind)}}); err != nil {
					return err
				}
				out = append(out, r)
			}
			if err := s.apply(ctx, nodeID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// List returns the runners (Owner only), optionally of one node.
func (s *Service) List(ctx context.Context, actor auth.Principal, nodeID string) ([]domain.Runner, error) {
	if err := ownerOnly(actor); err != nil {
		return nil, err
	}
	return s.Repo.Runners(ctx, nodeID)
}

// Get returns one runner (Owner only).
func (s *Service) Get(ctx context.Context, actor auth.Principal, id string) (domain.Runner, error) {
	if err := ownerOnly(actor); err != nil {
		return domain.Runner{}, err
	}
	return s.Repo.Runner(ctx, id)
}

// UpdateInput changes a runner's spec; nil fields keep their value.
type UpdateInput struct {
	Labels                  *[]string
	Image                   *string
	CPUMillis               *int64
	MemoryBytes             *int64
	SwapBytes               *int64
	CPUWeight               *int
	Priority                *int
	DrainTimeoutSec         *int64
	ConfirmOversubscription bool
}

// Update changes a runner's spec and sends the node a new generation (Owner only, audited).
func (s *Service) Update(ctx context.Context, actor auth.Principal, id string, in UpdateInput) (domain.Runner, error) {
	if err := ownerOnly(actor); err != nil {
		return domain.Runner{}, err
	}
	if d := in.DrainTimeoutSec; d != nil {
		if err := domain.CheckDrainTimeout(*d); err != nil {
			return domain.Runner{}, err
		}
	}
	var out domain.Runner
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		r, err := s.Repo.Runner(ctx, id)
		if err != nil {
			return err
		}
		sp := r.Spec
		sp.Labels = slices.Clone(sp.Labels)
		changed := []string{}
		set := func(name string, ok bool, apply func()) {
			if ok {
				apply()
				changed = append(changed, name)
			}
		}
		set("labels", in.Labels != nil, func() { sp.Labels = slices.Clone(*in.Labels) })
		set("image", in.Image != nil, func() { sp.Image = *in.Image })
		set("cpuMillis", in.CPUMillis != nil, func() { sp.Resources.CPUMillis = *in.CPUMillis })
		set("memoryBytes", in.MemoryBytes != nil, func() { sp.Resources.MemoryBytes = *in.MemoryBytes })
		set("swapBytes", in.SwapBytes != nil, func() { sp.Resources.SwapBytes = *in.SwapBytes })
		set("cpuWeight", in.CPUWeight != nil, func() { sp.Resources.CPUWeight = *in.CPUWeight })
		set("priority", in.Priority != nil, func() { sp.Priority = *in.Priority })
		set("drainTimeoutSec", in.DrainTimeoutSec != nil, func() { sp.DrainTimeoutSec = *in.DrainTimeoutSec })
		if len(changed) == 0 {
			out = r
			return nil
		}
		grow := sp.Resources.CPUMillis > r.Spec.Resources.CPUMillis || sp.Resources.MemoryBytes > r.Spec.Resources.MemoryBytes
		if err := r.Update(sp, s.Now()); err != nil {
			return err
		}
		if err := checkWire(r); err != nil {
			return err
		}
		if grow {
			if err := s.checkNodeBudget(ctx, r, in.ConfirmOversubscription); err != nil {
				return err
			}
		}
		if err := s.Repo.SaveRunner(ctx, r); err != nil {
			return err
		}
		if err := s.apply(ctx, r.NodeID); err != nil {
			return err
		}
		out = r
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindUpdated, Subject: subject(r.ID),
			Details: map[string]string{"name": r.Name, "changed": strings.Join(changed, ","),
				"oversubscribe": strconv.FormatBool(in.ConfirmOversubscription)}})
	})
	return out, err
}

// checkNodeBudget checks the node's runners (r replacing its stored self) against the node's capacity.
func (s *Service) checkNodeBudget(ctx context.Context, r domain.Runner, confirmed bool) error {
	info, err := s.node(ctx, r.NodeID)
	if err != nil {
		return err
	}
	n, err := s.Repo.Node(ctx, r.NodeID)
	if err != nil {
		return err
	}
	rs, err := s.Repo.Runners(ctx, r.NodeID)
	if err != nil {
		return err
	}
	rs = slices.DeleteFunc(rs, func(x domain.Runner) bool { return x.ID == r.ID })
	return domain.CheckBudget(domain.NodeCapacity(n, info.Threads, info.MemoryBytes), domain.Allocated(rs),
		[]domain.Resources{r.Spec.Resources}, confirmed)
}

// HTTPOps maps the API's operation names onto the domain's.
var HTTPOps = map[string]string{
	"start": domain.OpStart, "stop": domain.OpStop, "drain": domain.OpDrain, "force-stop": domain.OpForceStop,
	"restart": domain.OpRestart, "update": domain.OpUpdate, "reregister": domain.OpReregister, "remove": domain.OpRemove,
}

// Operate runs one lifecycle operation on a runner (Owner only, audited): its effect on the desired state goes out
// as a new generation, the operation itself as workloads.action. While it runs, a conflicting operation is
// refused (domain.ErrOperationInProgress).
func (s *Service) Operate(ctx context.Context, actor auth.Principal, id, op string) (domain.Runner, error) {
	return s.OperateConfirmed(ctx, actor, id, op, false)
}

// OperateConfirmed is Operate with the Owner's confirmation to start a dind runner of a public repository
// (KIN-223; the HTTP layer asks a step-up for it).
func (s *Service) OperateConfirmed(ctx context.Context, actor auth.Principal, id, op string, confirmPublicDind bool) (domain.Runner, error) {
	if err := ownerOnly(actor); err != nil {
		return domain.Runner{}, err
	}
	if op == domain.OpLogs {
		return domain.Runner{}, &domain.ValidationError{Field: "op", Code: "unknown"}
	}
	var out domain.Runner
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		var err error
		out, err = s.operateAs(ctx, auditapp.UserActor(actor), id, op, confirmPublicDind)
		return err
	})
	return out, err
}

// operateAs runs op on behalf of actor (the Owner, or the system for an automatic reregister).
func (s *Service) operateAs(ctx context.Context, actor auditapp.Actor, id, op string, confirmPublicDind bool) (domain.Runner, error) {
	r, err := s.Repo.Runner(ctx, id)
	if err != nil {
		return domain.Runner{}, err
	}
	// Reregistering drops the registration the runner has, and no new one can be made meanwhile.
	if op == domain.OpReregister && s.Suspended(ctx, r.Repo) {
		return domain.Runner{}, domain.ErrInstallationSuspended
	}
	actionID := strings.ToLower(s.NewID())
	changed, err := r.BeginConfirmed(op, actionID, s.Now(), confirmPublicDind)
	if err != nil {
		return domain.Runner{}, err
	}
	if err := s.Repo.SaveRunner(ctx, r); err != nil {
		return domain.Runner{}, err
	}
	if changed {
		if err := s.apply(ctx, r.NodeID); err != nil {
			return domain.Runner{}, err
		}
	}
	// It expires before the operation lock (even with the agent's clock skew allowance): a node offline longer
	// refuses it instead of acting after a newer operation may have begun (KIN-221).
	act := protocol.WorkloadsAction{ActionID: actionID, RunnerID: r.ID, Op: op,
		ExpiresAt: s.Now().Add(domain.OpLockTTL - protocol.ActionClockSkew).UnixMilli()}
	if err := act.Validate(); err != nil {
		return domain.Runner{}, err
	}
	if err := s.Commands.Send(ctx, r.NodeID, protocol.ActionCommandID(actionID), protocol.CommandWorkloadsAction, act); err != nil {
		return domain.Runner{}, err
	}
	kind := KindOperation
	if op == domain.OpRemove {
		kind = KindRemoveRequested
	}
	details := map[string]string{"op": op, "action": actionID, "name": r.Name, "node": r.NodeID}
	if confirmPublicDind && op == domain.OpStart && r.PublicDind() {
		details["confirmPublicDind"] = "true"
	}
	if err := s.Audit.Record(ctx, auditapp.Entry{Actor: actor, Kind: kind, Subject: subject(r.ID), Details: details}); err != nil {
		return domain.Runner{}, err
	}
	return s.Repo.Runner(ctx, id)
}

// BulkResult is the outcome of one runner of a bulk operation ("" Error: done).
type BulkResult struct {
	ID    string
	Error error
}

// Bulk runs one operation on several runners, each in its own transaction: one refusal does not stop the others.
func (s *Service) Bulk(ctx context.Context, actor auth.Principal, ids []string, op string) ([]BulkResult, error) {
	if err := ownerOnly(actor); err != nil {
		return nil, err
	}
	u := slices.Clone(ids)
	slices.Sort(u)
	if len(ids) == 0 || len(ids) > domain.MaxBulk || len(slices.Compact(u)) != len(ids) {
		return nil, &domain.ValidationError{Field: "ids", Code: "invalid"}
	}
	if !slices.Contains(domain.LockingOps, op) {
		return nil, &domain.ValidationError{Field: "op", Code: "unknown"}
	}
	out := make([]BulkResult, 0, len(ids))
	for _, id := range ids {
		_, err := s.Operate(ctx, actor, id, op)
		out = append(out, BulkResult{ID: id, Error: err})
	}
	return out, nil
}

// LogsView is the latest logs answer of a runner (Pending: asked, no answer yet).
type LogsView struct {
	RunnerID  string
	ActionID  string
	Pending   bool
	Data      string
	Truncated bool
	At        time.Time
}

// RequestLogs asks the node for the runner's container log tail; the answer is kept in memory only.
func (s *Service) RequestLogs(ctx context.Context, actor auth.Principal, id string, tail int) (LogsView, error) {
	if err := ownerOnly(actor); err != nil {
		return LogsView{}, err
	}
	if tail < 0 || tail > protocol.MaxLogsTailLines {
		return LogsView{}, &domain.ValidationError{Field: "tailLines", Code: "out_of_range"}
	}
	actionID := strings.ToLower(s.NewID())
	err := s.Tx.InTx(ctx, func(ctx context.Context) error {
		r, err := s.Repo.Runner(ctx, id)
		if err != nil {
			return err
		}
		// Logs are a live question: never queued for a node that is away (its answer would be stale anyway).
		if info, err := s.node(ctx, r.NodeID); err != nil {
			return err
		} else if !info.Online {
			return domain.ErrNodeOffline
		}
		if _, err := r.Begin(domain.OpLogs, actionID, s.Now()); err != nil {
			return err
		}
		act := protocol.WorkloadsAction{ActionID: actionID, RunnerID: r.ID, Op: protocol.OpLogs, TailLines: tail}
		return s.Commands.Send(ctx, r.NodeID, protocol.ActionCommandID(actionID), protocol.CommandWorkloadsAction, act)
	})
	if err != nil {
		return LogsView{}, err
	}
	v := LogsView{RunnerID: id, ActionID: actionID, Pending: true, At: s.Now()}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pending == nil {
		s.pending, s.logs = map[string]string{}, map[string]LogsView{}
	}
	if len(s.pending) >= maxPendingLogs {
		clear(s.pending)
	}
	s.pending[actionID] = id
	s.logs[id] = v
	return v, nil
}

const maxPendingLogs = 256

// Logs returns the runner's latest logs answer (Owner only).
func (s *Service) Logs(ctx context.Context, actor auth.Principal, id string) (LogsView, error) {
	if err := ownerOnly(actor); err != nil {
		return LogsView{}, err
	}
	if _, err := s.Repo.Runner(ctx, id); err != nil {
		return LogsView{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.logs[id]
	if !ok {
		return LogsView{RunnerID: id}, nil
	}
	return v, nil
}

// Repositories lists the repositories the App can reach as of the last sync, filtered by query (Owner only).
func (s *Service) Repositories(ctx context.Context, actor auth.Principal, query string) ([]domain.Repository, error) {
	if err := ownerOnly(actor); err != nil {
		return nil, err
	}
	all, err := s.Repo.Repositories(ctx)
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := []domain.Repository{}
	for _, r := range all {
		if !r.Gone && (q == "" || strings.Contains(strings.ToLower(r.FullName), q)) {
			out = append(out, r)
		}
	}
	return out, nil
}

// ServedRepositories are the repositories that have runners, for trusted callers (KIN-613: another GitHub App may not
// reach them).
func (s *Service) ServedRepositories(ctx context.Context) ([]domain.Repository, error) {
	runners, err := s.Repo.Runners(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("listing runners: %w", err)
	}
	seen := map[int64]bool{}
	var out []domain.Repository
	for _, r := range runners {
		if !seen[r.Repo.ID] && !r.Repo.Gone && !r.Removed() {
			seen[r.Repo.ID] = true
			out = append(out, r.Repo)
		}
	}
	return out, nil
}

// AppReplaced gives every repository, and the runners in it, the installation of the GitHub App that takes over (0: not known
// yet), in the caller's transaction (KIN-613): the replaced App's installation never meets the new key.
func (s *Service) AppReplaced(ctx context.Context, installationOn func(fullName string) int64) error {
	repos, err := s.Repo.Repositories(ctx)
	if err != nil {
		return err
	}
	for _, r := range repos {
		r.InstallationID = installationOn(r.FullName)
		if err := s.Repo.SaveRepository(ctx, r); err != nil {
			return err
		}
	}
	runners, err := s.Repo.Runners(ctx, "")
	if err != nil {
		return fmt.Errorf("listing runners: %w", err)
	}
	for _, r := range runners {
		r.Repo.InstallationID = installationOn(r.Repo.FullName)
		if err := s.Repo.SaveRunner(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

// SyncRepositories queues a sync with GitHub in the caller's transaction: the App's installations were just read
// (KIN-280), so a repository the Owner gave the App shows up without waiting for the next scheduled sync.
func (s *Service) SyncRepositories(ctx context.Context) error {
	return s.enqueueSync(ctx, "", "app_checked")
}

// RefreshRepositories queues a sync with GitHub now (Owner only, audited).
func (s *Service) RefreshRepositories(ctx context.Context, actor auth.Principal) error {
	if err := ownerOnly(actor); err != nil {
		return err
	}
	return s.Tx.InTx(ctx, func(ctx context.Context) error {
		if err := s.enqueueSync(ctx, "", "owner"); err != nil {
			return err
		}
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindReposSyncRequested,
			Subject: "github:repositories"})
	})
}

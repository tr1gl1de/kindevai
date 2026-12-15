package app

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// DefaultPolicy is the node resource policy of KB KIN-A-30 §9.3 (owner-approved defaults).
func DefaultPolicy() protocol.ResourcePolicy {
	return protocol.ResourcePolicy{
		Enabled: true, CheckIntervalSec: 15, CooldownSec: 60, AutoSuspend: true, AutoResume: true,
		Suspend: protocol.SuspendThresholds{CPUAbovePercent: 85, MemoryAvailableBelowPercent: 20,
			MinAvailableMemoryBytes: 1 << 30, PSIMemorySomeAvg60: 20, PSIIOFullAvg60: 30, SustainedSec: 120},
		Critical: protocol.CriticalThresholds{MemoryAvailableBelowPercent: 5, MinAvailableMemoryBytes: 256 << 20},
		Recovery: protocol.RecoveryThresholds{CPUBelowPercent: 50, MemoryAvailableAbovePercent: 30, SustainedSec: 300,
			StartupIntervalSec: 60},
		Disk: protocol.DiskThresholds{MinFreeBytes: 10 << 30},
	}
}

func decodePolicy(s string) (protocol.ResourcePolicy, error) {
	var p protocol.ResourcePolicy
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		return p, fmt.Errorf("decoding the node policy: %w", err)
	}
	return p, nil
}

// enqueueGitHub queues a GitHub job (its circuit breaker gates the delivery).
func (s *Service) enqueueGitHub(ctx context.Context, topic, key string, payload any) error {
	return s.enqueueOrdered(ctx, AdapterGitHub, topic, key, "", payload)
}

// enqueueOrdered queues a message delivered after every earlier one with the same ordering key ("" = unordered).
func (s *Service) enqueueOrdered(ctx context.Context, adapter, topic, key, ordering string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	return s.Outbox.Enqueue(ctx, messaging.Message{Adapter: adapter, Topic: topic, Key: key, Payload: b, OrderingKey: ordering})
}

// Budget is the node's CI budget (0: none) — the Owner's limit for the whole kindevai-ghr.slice.
type Budget struct {
	CPUMillis   int64
	MemoryBytes int64
}

// PolicyView is a node's resource policy and CI budget.
type PolicyView struct {
	NodeID    string
	Policy    protocol.ResourcePolicy
	Default   bool // no policy set: the defaults apply
	Budget    Budget
	UpdatedBy string
	UpdatedAt *time.Time
}

func (s *Service) node(ctx context.Context, id string) (NodeInfo, error) {
	info, err := s.Nodes.Node(ctx, id)
	if err != nil {
		return NodeInfo{}, err
	}
	return info, nil
}

// Policy returns a node's resource policy (Owner only).
func (s *Service) Policy(ctx context.Context, actor auth.Principal, nodeID string) (PolicyView, error) {
	if err := ownerOnly(actor); err != nil {
		return PolicyView{}, err
	}
	if _, err := s.node(ctx, nodeID); err != nil {
		return PolicyView{}, err
	}
	n, err := s.Repo.Node(ctx, nodeID)
	if err != nil {
		return PolicyView{}, err
	}
	return policyView(n)
}

func policyView(n domain.Node) (PolicyView, error) {
	v := PolicyView{NodeID: n.ID, Policy: DefaultPolicy(), Default: n.PolicyJSON == "",
		Budget: Budget{CPUMillis: n.BudgetCPUMillis, MemoryBytes: n.BudgetMemoryBytes}, UpdatedBy: n.PolicyUpdatedBy,
		UpdatedAt: n.PolicyUpdatedAt}
	if n.PolicyJSON != "" {
		p, err := decodePolicy(n.PolicyJSON)
		if err != nil {
			return PolicyView{}, err
		}
		v.Policy = p
	}
	return v, nil
}

// checkBudget checks a CI budget's ranges (0: no limit; memory, when set, at least what one runner needs).
func checkBudget(b Budget) error {
	if b.CPUMillis < 0 || b.CPUMillis > protocol.MaxCPUMillis || b.MemoryBytes < 0 || b.MemoryBytes > protocol.MaxResourceBytes ||
		b.MemoryBytes > 0 && b.MemoryBytes < protocol.MinRunnerMemoryBytes {
		return &domain.ValidationError{Field: "budget", Code: "out_of_range"}
	}
	return nil
}

// SetPolicy replaces a node's resource policy and CI budget (Owner only, audited); a node running CI workloads gets
// the change as a new generation at once.
func (s *Service) SetPolicy(ctx context.Context, actor auth.Principal, nodeID string, p protocol.ResourcePolicy, b Budget) (PolicyView, error) {
	if err := ownerOnly(actor); err != nil {
		return PolicyView{}, err
	}
	if err := p.Validate(); err != nil {
		return PolicyView{}, wireError("policy", err)
	}
	if err := checkBudget(b); err != nil {
		return PolicyView{}, err
	}
	info, err := s.node(ctx, nodeID)
	if err != nil {
		return PolicyView{}, err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return PolicyView{}, err
	}
	var out domain.Node
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		n, err := s.Repo.Node(ctx, nodeID)
		if err != nil {
			return err
		}
		now := s.Now()
		n.PolicyJSON, n.BudgetCPUMillis, n.BudgetMemoryBytes = string(raw), b.CPUMillis, b.MemoryBytes
		n.PolicyUpdatedBy, n.PolicyUpdatedAt = actor.UserID, &now
		if err := s.Repo.SaveNode(ctx, n); err != nil {
			return err
		}
		if info.Workloads {
			if err := s.apply(ctx, nodeID); err != nil {
				return err
			}
		}
		if out, err = s.Repo.Node(ctx, nodeID); err != nil {
			return err
		}
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindPolicyChanged,
			Subject: nodeSubject(nodeID), Details: map[string]string{"enabled": fmt.Sprint(p.Enabled),
				"budgetCpuMillis": fmt.Sprint(b.CPUMillis), "budgetMemoryBytes": fmt.Sprint(b.MemoryBytes)}})
	})
	if err != nil {
		return PolicyView{}, err
	}
	return policyView(out)
}

// BudgetView is a node's CI capacity against what its runners are given.
type BudgetView struct {
	NodeID    string
	Capacity  domain.Capacity
	Allocated domain.Resources
	Runners   int
}

// Budget returns a node's CI budget (Owner only).
func (s *Service) Budget(ctx context.Context, actor auth.Principal, nodeID string) (BudgetView, error) {
	if err := ownerOnly(actor); err != nil {
		return BudgetView{}, err
	}
	info, err := s.node(ctx, nodeID)
	if err != nil {
		return BudgetView{}, err
	}
	n, err := s.Repo.Node(ctx, nodeID)
	if err != nil {
		return BudgetView{}, err
	}
	rs, err := s.Repo.Runners(ctx, nodeID)
	if err != nil {
		return BudgetView{}, err
	}
	live := 0
	for _, r := range rs {
		if !r.Removed() {
			live++
		}
	}
	return BudgetView{NodeID: nodeID, Capacity: domain.NodeCapacity(n, info.Threads, info.MemoryBytes),
		Allocated: domain.Allocated(rs), Runners: live}, nil
}

package app

import (
	"context"
	"encoding/json"
	"fmt"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/ghrunners/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// Schedules (KIN-216, KB KIN-A-30 §12/§13): a node's schedule and on_boot policy, and a runner's schedule override,
// go to the agent in workloads.apply. The agent runs them on its own (the Control Plane may be away) and only
// through its Resource Governor: a schedule start never bypasses the overload protection.

// ScheduleView is a node's schedule (nil: always on) and its policy after a host boot.
type ScheduleView struct {
	NodeID   string
	Schedule *protocol.Schedule
	OnBoot   string // effective (respect_policy when unset)
}

func decodeSchedule(s string) (*protocol.Schedule, error) {
	if s == "" {
		return nil, nil
	}
	var v protocol.Schedule
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return nil, fmt.Errorf("decoding a schedule: %w", err)
	}
	return &v, nil
}

func encodeSchedule(s *protocol.Schedule) (string, error) {
	if s == nil {
		return "", nil
	}
	if err := s.Validate(); err != nil {
		return "", wireError("schedule", err)
	}
	b, err := json.Marshal(s)
	return string(b), err
}

// RunnerSchedule is the runner's schedule override (nil: the node's).
func RunnerSchedule(r domain.Runner) (*protocol.Schedule, error) {
	return decodeSchedule(r.ScheduleJSON)
}

func scheduleView(n domain.Node) (ScheduleView, error) {
	s, err := decodeSchedule(n.ScheduleJSON)
	if err != nil {
		return ScheduleView{}, err
	}
	v := ScheduleView{NodeID: n.ID, Schedule: s, OnBoot: n.OnBoot}
	if v.OnBoot == "" {
		v.OnBoot = protocol.OnBootRespectPolicy
	}
	return v, nil
}

// Schedule returns a node's schedule and on_boot policy (Owner only).
func (s *Service) Schedule(ctx context.Context, actor auth.Principal, nodeID string) (ScheduleView, error) {
	if err := ownerOnly(actor); err != nil {
		return ScheduleView{}, err
	}
	if _, err := s.node(ctx, nodeID); err != nil {
		return ScheduleView{}, err
	}
	n, err := s.Repo.Node(ctx, nodeID)
	if err != nil {
		return ScheduleView{}, err
	}
	return scheduleView(n)
}

// SetSchedule replaces a node's schedule (nil: always on) and on_boot policy ("": respect_policy); Owner only,
// audited, sent to a node running CI workloads as a new generation.
func (s *Service) SetSchedule(ctx context.Context, actor auth.Principal, nodeID string, sched *protocol.Schedule, onBoot string) (ScheduleView, error) {
	if err := ownerOnly(actor); err != nil {
		return ScheduleView{}, err
	}
	raw, err := encodeSchedule(sched)
	if err != nil {
		return ScheduleView{}, err
	}
	switch onBoot {
	case "", protocol.OnBootResume, protocol.OnBootStayOff, protocol.OnBootRespectPolicy:
	default:
		return ScheduleView{}, &domain.ValidationError{Field: "onBoot", Code: "invalid"}
	}
	info, err := s.node(ctx, nodeID)
	if err != nil {
		return ScheduleView{}, err
	}
	var out domain.Node
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		n, err := s.Repo.Node(ctx, nodeID)
		if err != nil {
			return err
		}
		n.ScheduleJSON, n.OnBoot = raw, onBoot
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
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindScheduleChanged,
			Subject: nodeSubject(nodeID), Details: map[string]string{"schedule": scheduleSummary(sched), "onBoot": onBoot}})
	})
	if err != nil {
		return ScheduleView{}, err
	}
	return scheduleView(out)
}

// SetRunnerSchedule replaces a runner's schedule override (nil: the node's); Owner only, audited, applied at once.
func (s *Service) SetRunnerSchedule(ctx context.Context, actor auth.Principal, id string, sched *protocol.Schedule) (domain.Runner, error) {
	if err := ownerOnly(actor); err != nil {
		return domain.Runner{}, err
	}
	raw, err := encodeSchedule(sched)
	if err != nil {
		return domain.Runner{}, err
	}
	var out domain.Runner
	err = s.Tx.InTx(ctx, func(ctx context.Context) error {
		r, err := s.Repo.Runner(ctx, id)
		if err != nil {
			return err
		}
		if err := r.SetSchedule(raw, s.Now()); err != nil {
			return err
		}
		if err := s.Repo.SaveRunner(ctx, r); err != nil {
			return err
		}
		info, err := s.node(ctx, r.NodeID)
		if err != nil {
			return err
		}
		if info.Workloads {
			if err := s.apply(ctx, r.NodeID); err != nil {
				return err
			}
		}
		if out, err = s.Repo.Runner(ctx, id); err != nil {
			return err
		}
		return s.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindScheduleChanged,
			Subject: subject(r.ID), Details: map[string]string{"node": r.NodeID, "schedule": scheduleSummary(sched)}})
	})
	return out, err
}

// scheduleSummary is the audit's short form: "always", "never" or "<tz>, <n> windows".
func scheduleSummary(s *protocol.Schedule) string {
	switch {
	case s == nil:
		return "always"
	case len(s.Windows) == 0:
		return "never"
	}
	return fmt.Sprintf("%s, %d windows", s.Timezone, len(s.Windows))
}

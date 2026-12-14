package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	auditapp "github.com/tr1gl1de/kindevai/internal/audit/app"
	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// Repository mirrors of a runner (KIN-168, KB KIN-A-16/KIN-A-26): the per-mirror disk usage from the runner's
// space measurement and the Owner's "prune unused mirrors". The Control Plane sends only the repositories the
// runner still needs (names); the runner decides what it deletes and reports it back.

// Audit kinds of mirror pruning.
const (
	KindMirrorsPruneRequested = "runner.mirrors_prune_requested"
	KindMirrorsPruned         = "runner.mirrors_pruned"
)

// MirrorsRepo stores the measurement's mirrors and the prunes; every method runs on the caller's transaction.
type MirrorsRepo interface {
	SpaceConsumers(ctx context.Context, machineID string) (*domain.SpaceConsumers, error)
	// RemoveMirrors drops pruned mirrors from the machine's latest measurement.
	RemoveMirrors(ctx context.Context, machineID string, repos []string) error
	CreateMirrorPrune(ctx context.Context, p domain.MirrorPrune) error
	SaveMirrorPrune(ctx context.Context, p domain.MirrorPrune) error
	MirrorPrune(ctx context.Context, id string) (domain.MirrorPrune, error) // domain.ErrNotFound
	LatestMirrorPrune(ctx context.Context, runnerID string) (*domain.MirrorPrune, error)
}

// MirrorKeep names the repositories ("owner/name") a runner still needs: those of its projects and those of
// running executions it holds or is pinned in (their work branches may live only in its mirror).
type MirrorKeep interface {
	Repositories(ctx context.Context, r domain.Runner) ([]string, error)
}

// Mirrors implements the mirror use cases.
type Mirrors struct {
	Repo     MirrorsRepo
	Runners  UsageRunners
	Keep     MirrorKeep
	Online   func(ctx context.Context, runnerID string) (bool, error)
	Commands UsageCommands
	Tx       TxRunner
	Audit    AuditLog
	Now      func() time.Time
	NewID    func() string
	Logger   *slog.Logger
}

// MirrorsView is a runner's mirrors as of its latest measurement (MeasuredAt nil: never measured) and its latest
// prune (nil: none), with the prune's status derived at At.
type MirrorsView struct {
	At         time.Time
	MeasuredAt *time.Time
	Mirrors    []domain.Mirror
	Prune      *domain.MirrorPrune
}

// View returns a runner's mirrors (Owner only).
func (m *Mirrors) View(ctx context.Context, actor auth.Principal, runnerID string) (MirrorsView, error) {
	if err := ownerOnly(actor); err != nil {
		return MirrorsView{}, err
	}
	if _, err := m.Runners.Runner(ctx, runnerID); err != nil {
		return MirrorsView{}, err
	}
	v := MirrorsView{At: m.Now(), Mirrors: []domain.Mirror{}}
	c, err := m.Repo.SpaceConsumers(ctx, runnerID)
	if err != nil {
		return MirrorsView{}, err
	}
	if c != nil {
		at := c.MeasuredAt
		v.MeasuredAt = &at
		if c.Mirrors != nil {
			v.Mirrors = c.Mirrors
		}
	}
	if v.Prune, err = m.Repo.LatestMirrorPrune(ctx, runnerID); err != nil {
		return MirrorsView{}, err
	}
	if v.Prune != nil {
		v.Prune.Status = v.Prune.StatusAt(v.At)
	}
	return v, nil
}

// CheckPrune refuses a prune that cannot start: not the Owner, a runner that is not approved or not online, or a
// prune of the runner still pending. Run it before the step-up, so a refusal does not use up the grant.
func (m *Mirrors) CheckPrune(ctx context.Context, actor auth.Principal, runnerID string) error {
	_, err := m.check(ctx, actor, runnerID)
	return err
}

func (m *Mirrors) check(ctx context.Context, actor auth.Principal, runnerID string) (domain.Runner, error) {
	if err := ownerOnly(actor); err != nil {
		return domain.Runner{}, err
	}
	r, err := m.Runners.Runner(ctx, runnerID)
	if err != nil {
		return domain.Runner{}, err
	}
	if r.Status != domain.StatusApproved {
		return domain.Runner{}, domain.ErrInvalidTransition
	}
	online, err := m.Online(ctx, runnerID)
	if err != nil {
		return domain.Runner{}, err
	}
	if !online {
		return domain.Runner{}, domain.ErrRunnerOffline
	}
	last, err := m.Repo.LatestMirrorPrune(ctx, runnerID)
	if err != nil {
		return domain.Runner{}, err
	}
	if last != nil && last.StatusAt(m.Now()) == domain.PrunePending {
		return domain.Runner{}, domain.ErrPruneRunning
	}
	return r, nil
}

// Prune asks the runner to delete the mirrors of repositories it no longer needs (mirrors.prune with the keep set).
// Owner only (the HTTP layer adds the step-up); audited.
func (m *Mirrors) Prune(ctx context.Context, actor auth.Principal, runnerID string) (domain.MirrorPrune, error) {
	r, err := m.check(ctx, actor, runnerID)
	if err != nil {
		return domain.MirrorPrune{}, err
	}
	keep, err := m.Keep.Repositories(ctx, r)
	if err != nil {
		return domain.MirrorPrune{}, fmt.Errorf("listing the runner's repositories: %w", err)
	}
	if len(keep) > protocol.MaxPruneKeep {
		return domain.MirrorPrune{}, &domain.ValidationError{Field: "keep", Code: "too_many"}
	}
	if keep == nil {
		keep = []string{}
	}
	p := domain.NewMirrorPrune(m.NewID(), runnerID, actor.UserID, m.Now())
	err = m.Tx.InTx(ctx, func(ctx context.Context) error {
		// Re-checked in the transaction: two concurrent requests never both start a prune.
		if last, err := m.Repo.LatestMirrorPrune(ctx, runnerID); err != nil {
			return err
		} else if last != nil && last.StatusAt(p.RequestedAt) == domain.PrunePending {
			return domain.ErrPruneRunning
		}
		if err := m.Repo.CreateMirrorPrune(ctx, p); err != nil {
			return err
		}
		if err := m.Commands.Send(ctx, runnerID, "mirrors-prune/"+p.ID, protocol.CommandMirrorsPrune,
			protocol.MirrorsPrune{PruneID: p.ID, Keep: keep}); err != nil {
			return err
		}
		return m.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.UserActor(actor), Kind: KindMirrorsPruneRequested,
			Subject: runnerSubject(runnerID), Details: map[string]string{"prune": p.ID, "kept": strconv.Itoa(len(keep))}})
	})
	if err != nil {
		return domain.MirrorPrune{}, err
	}
	return p, nil
}

func (m *Mirrors) logger() *slog.Logger {
	if m.Logger == nil {
		return slog.New(slog.DiscardHandler)
	}
	return m.Logger
}

// maxAuditRepos bounds the repositories named in the audit record of a prune.
const maxAuditRepos = 20

// Record stores a runner's prune result. runnerID comes from the authenticated session: a result for another
// runner's prune is ErrNotFound. The pruned mirrors leave the stored measurement at once.
func (m *Mirrors) Record(ctx context.Context, runnerID string, res protocol.MirrorsPruneResult) error {
	if len(res.Removed) > domain.MaxMirrors {
		return &domain.ValidationError{Field: "removed", Code: "too_many"}
	}
	removed := make([]domain.Mirror, 0, len(res.Removed))
	names := make([]string, 0, len(res.Removed))
	var freed int64 // what the removed mirrors took, not the runner's separate claim
	for _, x := range res.Removed {
		removed = append(removed, domain.Mirror{Repository: x.Repository, Bytes: x.Bytes})
		names = append(names, x.Repository)
		if x.Bytes > 0 {
			freed += x.Bytes
		}
	}
	return m.Tx.InTx(ctx, func(ctx context.Context) error {
		p, err := m.Repo.MirrorPrune(ctx, res.PruneID)
		if err != nil {
			return err
		}
		if p.RunnerID != runnerID {
			return domain.ErrNotFound
		}
		var ve *domain.ValidationError
		err = p.Complete(res.Code, removed, res.Skipped, freed, m.Now())
		if errors.As(err, &ve) { // a result the Control Plane cannot accept ends the prune as failed, not pending
			m.logger().Warn("invalid mirror prune result", "runner", runnerID, "prune", p.ID, "err", err)
			names, err = nil, p.Complete(domain.PruneCodeFailed, nil, 0, 0, m.Now())
		}
		if err != nil {
			return err
		}
		if err := m.Repo.SaveMirrorPrune(ctx, p); err != nil {
			return err
		}
		if err := m.Repo.RemoveMirrors(ctx, runnerID, names); err != nil {
			return err
		}
		r, err := m.Runners.Runner(ctx, runnerID)
		if err != nil && !errors.Is(err, domain.ErrNotFound) {
			return err
		}
		listed := names[:min(len(names), maxAuditRepos)]
		return m.Audit.Record(ctx, auditapp.Entry{Actor: auditapp.Runner(runnerID, r.Metadata.Hostname), Kind: KindMirrorsPruned,
			Subject: runnerSubject(runnerID), Details: map[string]string{"prune": p.ID, "status": string(p.Status),
				"code": p.Code, "removedCount": strconv.Itoa(len(names)), "removed": strings.Join(listed, ","),
				"skipped": strconv.Itoa(p.Skipped), "freedBytes": strconv.FormatInt(p.FreedBytes, 10)}})
	})
}

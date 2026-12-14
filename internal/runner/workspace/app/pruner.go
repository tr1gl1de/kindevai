package app

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// ErrNotPruneCommand: the command is not mirrors.prune.
var ErrNotPruneCommand = errors.New("not a mirrors.prune command")

// PruneSender sends one message on the authorized link.
type PruneSender interface {
	Send(ctx context.Context, typ string, payload any) error
}

// Pruner handles mirrors.prune (KIN-168): one prune at a time in the background (the command stream must not wait
// for a deletion), its result sent on the live link as runner.mirrors.prune.result.
type Pruner struct {
	Manager *Manager
	// Seeds are the --repo-seed paths: a mirror overlapping one is never deleted.
	Seeds  []string
	Logger *slog.Logger
	// Context bounds background prunes (the daemon's lifetime); nil: the command's context without its cancel.
	Context context.Context

	once    sync.Once
	mu      sync.Mutex
	busy    bool
	results chan protocol.MirrorsPruneResult
}

// maxQueuedPruneResults bounds results waiting for a link; older ones are dropped (shown as timed out).
const maxQueuedPruneResults = 4

func (p *Pruner) init() {
	p.once.Do(func() {
		p.results = make(chan protocol.MirrorsPruneResult, maxQueuedPruneResults)
		if p.Logger == nil {
			p.Logger = slog.New(slog.DiscardHandler)
		}
	})
}

// Command starts a prune. It returns ErrNotPruneCommand for other kinds; a malformed body is logged and
// acknowledged (re-sending it would not help).
func (p *Pruner) Command(ctx context.Context, cmd protocol.Command) error {
	if cmd.Kind != protocol.CommandMirrorsPrune {
		return ErrNotPruneCommand
	}
	p.init()
	var b protocol.MirrorsPrune
	if err := json.Unmarshal(cmd.Body, &b); err != nil || b.PruneID == "" || len(b.PruneID) > protocol.MaxIDLen {
		p.Logger.Warn("malformed mirrors.prune ignored", "command", cmd.ID)
		return nil
	}
	if len(b.Keep) > protocol.MaxPruneKeep {
		p.Logger.Warn("mirrors.prune refused: keep set too large", "command", cmd.ID, "keep", len(b.Keep))
		p.report(protocol.MirrorsPruneResult{PruneID: b.PruneID, Code: protocol.PruneFailed})
		return nil
	}
	p.mu.Lock()
	if p.busy {
		p.mu.Unlock()
		p.report(protocol.MirrorsPruneResult{PruneID: b.PruneID, Code: protocol.PruneBusy})
		return nil
	}
	p.busy = true
	p.mu.Unlock()
	base := p.Context
	if base == nil {
		base = context.WithoutCancel(ctx)
	}
	go func() {
		defer func() { p.mu.Lock(); p.busy = false; p.mu.Unlock() }()
		p.report(p.run(base, b))
	}()
	return nil
}

func (p *Pruner) run(ctx context.Context, b protocol.MirrorsPrune) protocol.MirrorsPruneResult {
	rep, err := p.Manager.PruneMirrors(ctx, b.Keep, p.Seeds)
	r := protocol.MirrorsPruneResult{PruneID: b.PruneID, Skipped: rep.Skipped, FreedBytes: rep.Freed()}
	if err != nil {
		p.Logger.Warn("pruning mirrors", "prune", b.PruneID, "err", err)
		r.Code = protocol.PruneFailed
	}
	for i, x := range rep.Removed {
		if i == protocol.MaxMirrors {
			break
		}
		r.Removed = append(r.Removed, protocol.MirrorUsage{Repository: x.Repository, Bytes: x.Bytes})
	}
	p.Logger.Info("mirrors pruned", "prune", b.PruneID, "removed", len(rep.Removed), "skipped", rep.Skipped,
		"freedBytes", r.FreedBytes)
	return r
}

func (p *Pruner) report(r protocol.MirrorsPruneResult) {
	for {
		select {
		case p.results <- r:
			return
		default:
		}
		select { // full: drop the oldest
		case <-p.results:
		default:
		}
	}
}

// Serve sends prune results while the link is up.
func (p *Pruner) Serve(ctx context.Context, s PruneSender) error {
	p.init()
	for {
		select {
		case <-ctx.Done():
			return nil
		case r := <-p.results:
			if err := s.Send(ctx, protocol.TypeMirrorsPruneResult, r); err != nil {
				p.report(r) // keep it for the next link
				if ctx.Err() != nil {
					return nil
				}
				return err
			}
		}
	}
}

package app

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// flakyChannelRepo fails the first read of the channel and the first read of its commands.
type flakyChannelRepo struct {
	*memChannelRepo
	channel, commands atomic.Bool
}

func (r *flakyChannelRepo) Channel(ctx context.Context, runnerID string) (domain.Channel, bool, error) {
	if r.channel.CompareAndSwap(false, true) {
		return domain.Channel{}, false, errors.New("database is locked")
	}
	return r.memChannelRepo.Channel(ctx, runnerID)
}

func (r *flakyChannelRepo) CommandsAfter(ctx context.Context, runnerID string, after int64, limit int) ([]domain.QueuedCommand, error) {
	if r.commands.CompareAndSwap(false, true) {
		return nil, errors.New("disk I/O error")
	}
	return r.memChannelRepo.CommandsAfter(ctx, runnerID, after, limit)
}

// KIN-635: a passing database error must not end the command stream of a session that stays connected (the runner
// looks online but no assign or cancel reaches it until it reconnects).
func TestCommandStreamSurvivesADatabaseError(t *testing.T) {
	t.Parallel()
	e := newChannelEnv()
	repo := &flakyChannelRepo{memChannelRepo: e.repo}
	e.ch.Repo, e.ch.PollInterval = repo, 5*time.Millisecond
	if err := e.ch.Send(t.Context(), "r1", "c0", protocol.CommandCancel, protocol.Cancel{Step: "s", Fence: 1, Reason: "x"}); err != nil {
		t.Fatal(err)
	}
	s, f := newSession("r1")
	runServe(t, e.ch, s)
	if cmds := commandsSent(t, f, 1); cmds[0].ID != "c0" {
		t.Fatalf("sent %+v", cmds)
	}
	if !repo.channel.Load() || !repo.commands.Load() {
		t.Fatal("the errors were not hit")
	}
}

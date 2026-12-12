package app

import (
	"context"
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

// fakeAgents is the runners' advertised command kinds; a runner missing from it never advertised any (legacy).
type fakeAgents map[string][]string

func (f fakeAgents) AdvertisedCommands(_ context.Context, runnerID string) ([]string, error) {
	return f[runnerID], nil
}

// KIN-231: the Control Plane never queues a command kind the runner did not advertise.
func TestSendRefusesACommandTheRunnerDoesNotImplement(t *testing.T) {
	t.Parallel()
	e := newChannelEnv()
	e.ch.Agents = fakeAgents{
		"new": {protocol.CommandAssign, protocol.CommandCancel, "agent.update"},
		// "old" is a runner that predates advertising: it implements the legacy kinds only.
	}
	ctx := t.Context()
	for _, tc := range []struct {
		runner, kind string
		ok           bool
	}{
		{"new", "agent.update", true},
		{"new", protocol.CommandAssign, true},
		{"new", protocol.CommandMirrorsPrune, false}, // not advertised
		{"old", protocol.CommandAssign, true},        // legacy kind
		{"old", "agent.update", false},               // the old runner would ACK and ignore it
	} {
		err := e.ch.Send(ctx, tc.runner, tc.runner+"/"+tc.kind, tc.kind, map[string]string{})
		if tc.ok && err != nil {
			t.Errorf("%s %s: %v", tc.runner, tc.kind, err)
		}
		var uc *protocol.UnsupportedCommandError
		if !tc.ok && (!errors.Is(err, protocol.ErrAgentUpdateRequired) || !errors.As(err, &uc) || uc.Kind != tc.kind) {
			t.Errorf("%s %s: err = %v, want agent update required", tc.runner, tc.kind, err)
		}
	}
	if got := e.commands("old"); len(got) != 1 || got[0].Kind != protocol.CommandAssign {
		t.Fatalf("old runner's log = %+v, want only the assign", got)
	}
	if got := e.commands("new"); len(got) != 2 {
		t.Fatalf("new runner's log = %+v, want 2 commands", got)
	}
}

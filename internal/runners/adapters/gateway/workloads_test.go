package gateway

import (
	"context"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

type workloadsRec struct {
	mu    sync.Mutex
	calls []string // "<type> <runner>"
}

func (r *workloadsRec) add(typ, runner string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, typ+" "+runner)
	return nil
}

func (r *workloadsRec) Status(_ context.Context, id string, _ protocol.WorkloadsStatus) error {
	return r.add("status", id)
}
func (r *workloadsRec) RecordLogs(_ context.Context, id string, _ protocol.WorkloadsLogs) error {
	return r.add("logs", id)
}
func (r *workloadsRec) TokenRequest(_ context.Context, id string, _ protocol.WorkloadsTokenRequest) error {
	return r.add("token", id)
}
func (r *workloadsRec) LabelsRequest(_ context.Context, id string, _ protocol.WorkloadsLabelsRequest) error {
	return r.add("labels", id)
}

func (r *workloadsRec) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

// KIN-214: runner.authorized grants workloads (with metrics, KIN-209) once the Control Plane handles its messages.
func TestAuthorizedGrantsWorkloadsWithMetrics(t *testing.T) {
	t.Parallel()
	msgs := MetricsMessages(&metricsRec{}, nil)
	maps.Copy(msgs, WorkloadsMessages(&workloadsRec{}, nil))
	e := newEnv(t, opts{messages: msgs})
	e.approve(t)
	if _, a := e.connect(t); !slices.Equal(a.Capabilities, []string{protocol.GrantMetrics, protocol.GrantWorkloads}) {
		t.Fatalf("authorized %+v", a)
	}
	// A partial set of handlers grants nothing for workloads.
	partial := WorkloadsMessages(&workloadsRec{}, nil)
	delete(partial, protocol.TypeWorkloadsLogs)
	p := newEnv(t, opts{messages: partial})
	p.approve(t)
	if _, a := p.connect(t); len(a.Capabilities) != 0 {
		t.Fatalf("authorized %+v", a)
	}
}

func TestWorkloadsMessagesReachTheSink(t *testing.T) {
	t.Parallel()
	rec := &workloadsRec{}
	e := newEnv(t, opts{messages: WorkloadsMessages(rec, nil)})
	e.approve(t)
	c, _ := e.connect(t)
	send(t, c, protocol.TypeWorkloadsStatus, protocol.WorkloadsStatus{Generation: 1})
	send(t, c, protocol.TypeWorkloadsLogs, protocol.WorkloadsLogs{ActionID: "a1", RunnerID: "r1", Data: "x"})
	send(t, c, protocol.TypeWorkloadsTokenRequest, protocol.WorkloadsTokenRequest{RequestID: "q1", RunnerID: "r1", Kind: protocol.TokenRegistration})
	send(t, c, protocol.TypeWorkloadsLabelsRequest, protocol.WorkloadsLabelsRequest{RequestID: "q2", RunnerID: "r1", Op: protocol.LabelsRemove})
	waitFor(t, "workloads messages", func() bool { return len(rec.snapshot()) == 4 })
	for _, c := range rec.snapshot() {
		if !slices.Contains([]string{"status ", "logs ", "token ", "labels "}, c[:len(c)-len(e.runner)]) {
			t.Fatalf("call %q is not for the session's runner %q", c, e.runner)
		}
	}
}

func TestInvalidWorkloadsMessagesCloseTheConnection(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		typ     string
		payload any
	}{
		"token kind":     {protocol.TypeWorkloadsTokenRequest, protocol.WorkloadsTokenRequest{RequestID: "q", RunnerID: "r1", Kind: "admin"}},
		"runner id":      {protocol.TypeWorkloadsLabelsRequest, protocol.WorkloadsLabelsRequest{RequestID: "q", RunnerID: "R!", Op: "remove"}},
		"bad generation": {protocol.TypeWorkloadsStatus, protocol.WorkloadsStatus{Generation: -1}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rec := &workloadsRec{}
			e := newEnv(t, opts{messages: WorkloadsMessages(rec, nil)})
			e.approve(t)
			conn, _ := e.connect(t)
			send(t, conn, c.typ, c.payload)
			if code := closeCode(t, conn); code != protocol.CloseProtocolError {
				t.Fatalf("close %d", code)
			}
			if len(rec.snapshot()) != 0 {
				t.Fatal("invalid message reached the sink")
			}
		})
	}
}

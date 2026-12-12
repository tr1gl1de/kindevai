package app

import (
	"testing"
	"time"
)

// TestNode is this package's in-memory Docker, slices and Control Plane for the external tests (reboot_test.go),
// which combine the manager with the real state file and the governor.
type TestNode struct {
	engine *fakeEngine
	slices *fakeSlices
	cp     *fakeCP
}

func NewTestNode() *TestNode {
	return &TestNode{engine: newEngine(), slices: &fakeSlices{}, cp: &fakeCP{}}
}

// Manager opens a manager (an agent start) on store with the host's boot id; it stops with the test.
func (n *TestNode) Manager(t *testing.T, store Store, now func() time.Time, boot string) *Manager {
	t.Helper()
	c := &clock{}
	m := &Manager{Node: "node1", Engine: n.engine, Slices: n.slices, Store: store, CP: n.cp,
		Host: Host{DindSupported: true}, Now: now, Sleep: c.Sleep, DrainPoll: 5 * time.Second,
		BootID: func() string { return boot }}
	if err := m.Open(); err != nil {
		t.Fatal(err)
	}
	n.engine.mu.Lock()
	n.engine.known = m.Known
	n.engine.mu.Unlock()
	t.Cleanup(func() { m.stopOps(); m.Wait() })
	return m
}

// PowerOff stops every container without the agent (power loss; restart policy no keeps them stopped).
func (n *TestNode) PowerOff() {
	n.engine.mu.Lock()
	defer n.engine.mu.Unlock()
	for _, b := range n.engine.boxes {
		b.running, b.worker = false, false
	}
}

// Running reports whether the runner's containers run.
func (n *TestNode) Running(id string) bool {
	b := n.engine.box(id)
	return b != nil && b.running
}

// ControlPlaneDown makes every request to the Control Plane fail.
func (n *TestNode) ControlPlaneDown() {
	n.cp.mu.Lock()
	defer n.cp.mu.Unlock()
	n.cp.down = true
}

// RunnerSpec is a valid runner spec of the tests.
var RunnerSpec = runnerSpec

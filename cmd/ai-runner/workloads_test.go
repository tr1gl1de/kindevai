package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	egress "github.com/tr1gl1de/kindevai/internal/runner/egress/app"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/datadir"
	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// KIN-213 (owner decision 3): on a runner with CI workloads an AI attempt with a non-strict profile is refused,
// never run on the host where the runner's user can reach Docker; without the flag it runs as before.
func TestConfinerRequiresTheStrictSandboxWithCIWorkloads(t *testing.T) {
	t.Parallel()
	open := &egress.Sandboxes{Config: func() (protocol.ConfigUpdate, bool, error) {
		return protocol.ConfigUpdate{Network: protocol.NetworkConfig{Default: protocol.NetworkProfile{Enforcement: "off"}}}, true, nil
	}}
	a := sessiondomain.Assignment{Project: "P1", Adapter: sessiondomain.AgentClaude}
	if sb, err := (confiner{s: open}).Confine(t.Context(), a, t.TempDir(), ""); sb != nil || err != nil {
		t.Fatalf("without --ci-workloads: %v %v", sb, err)
	}
	if _, err := (confiner{s: open, requireStrict: true}).Confine(t.Context(), a, t.TempDir(), ""); !errors.Is(err, errStrictRequired) {
		t.Fatalf("with --ci-workloads: %v", err)
	}
}

// KIN-213: without a reachable Docker the runner reports the refusal (fail closed) instead of failing to start, and
// routes workloads commands to the manager, which ignores them; other commands go on as before.
func TestCIWorkloadsWithoutDockerRefuse(t *testing.T) { // not parallel: t.Setenv
	dir := t.TempDir()
	t.Setenv("DOCKER_HOST", "unix://"+filepath.Join(dir, "missing.sock"))
	d, err := datadir.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })
	w, err := newCIWorkloads(t.Context(), d, "runner1", func(context.Context) bool { return true }, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	defer w.closeDocker()
	c := w.capability(t.Context())
	if c.Docker || len(c.Modes) != 0 || c.Validate() != nil {
		t.Fatalf("capability = %+v", c)
	}
	if s, _ := w.manager.Status(t.Context()); s.Refused != protocol.RefusedDockerUnavailable {
		t.Fatalf("status = %+v", s)
	}
	next := 0
	route := withWorkloads(w, func(context.Context, protocol.Command) error { next++; return nil })
	body, _ := json.Marshal(protocol.WorkloadsApply{Generation: 1, Runners: []protocol.WorkloadRunner{}})
	if err := route(t.Context(), protocol.Command{Kind: protocol.CommandWorkloadsApply, Body: body}); err != nil || next != 0 {
		t.Fatalf("apply routed wrong: %v %d", err, next)
	}
	if err := route(t.Context(), protocol.Command{Kind: "execution.assign"}); err != nil || next != 1 {
		t.Fatalf("other commands: %v %d", err, next)
	}
	if w.manager.Generation() != 0 {
		t.Fatal("a refusing node took an apply")
	}
	if withWorkloads(nil, nil) != nil {
		t.Fatal("without --ci-workloads the chain must be unchanged")
	}
}

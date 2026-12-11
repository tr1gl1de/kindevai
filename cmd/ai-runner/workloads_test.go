package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	egress "github.com/tr1gl1de/kindevai/internal/runner/egress/app"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/datadir"
	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	workloads "github.com/tr1gl1de/kindevai/internal/runner/workloads/app"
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
	w, err := newCIWorkloads(t.Context(), d, "runner1", ciOptions{}, func(context.Context) bool { return true }, slog.New(slog.DiscardHandler))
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

func TestReadBootID(t *testing.T) {
	t.Parallel()
	p := filepath.Join(t.TempDir(), "boot_id")
	if readBootID(p) != "" {
		t.Fatal("a missing file must be unknown")
	}
	if err := os.WriteFile(p, []byte("6f1c0e4e-1a2b-4c3d-8e9f-0123456789ab\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readBootID(p); got != "6f1c0e4e-1a2b-4c3d-8e9f-0123456789ab" {
		t.Fatalf("boot id = %q", got)
	}
}

// KIN-216: the unit install.sh writes for CI workloads gives the agent's runner stop room inside TimeoutStopSec,
// and the default grace fits the 30 s of units written before, so a host shutdown never kills the agent mid-stop.
func TestShutdownGraceFitsTheUnitsStopTimeout(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile(filepath.Join("..", "..", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`print "TimeoutStopSec=(\d+)s"; print "Environment=` + shutdownGraceEnv + `=(\d+s)"`).FindSubmatch(b)
	if m == nil {
		t.Fatal("install.sh sets no TimeoutStopSec and grace for CI workloads")
	}
	sec, _ := strconv.Atoi(string(m[1]))
	stop := time.Duration(sec) * time.Second
	grace := shutdownGrace(string(m[2]))
	if grace == 0 || grace+30*time.Second > stop {
		t.Fatalf("shutdown grace %v + 30 s margin exceeds TimeoutStopSec %v", grace, stop)
	}
	if workloads.DefaultShutdownGrace+5*time.Second > 30*time.Second {
		t.Fatalf("default grace %v does not fit an older unit's TimeoutStopSec=30s", workloads.DefaultShutdownGrace)
	}
	if !strings.Contains(string(b), `print "Restart=always"`) {
		t.Fatal("CI workloads unit is not Restart=always")
	}
	for _, v := range []string{"", "x", "1s", "1h"} {
		if shutdownGrace(v) != 0 {
			t.Fatalf("grace %q accepted", v)
		}
	}
}

// KIN-225: host-socket is advertised only with the node owner's local opt-in (--allow-host-socket); dind only
// where the host can confine it; isolated always.
func TestWorkloadModesNeedTheHostSocketOptIn(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		dind, hostSocket bool
		want             []string
	}{
		{false, false, []string{protocol.DockerModeIsolated}},
		{true, false, []string{protocol.DockerModeDind, protocol.DockerModeIsolated}},
		{true, true, []string{protocol.DockerModeDind, protocol.DockerModeIsolated, protocol.DockerModeHostSocket}},
		{false, true, []string{protocol.DockerModeIsolated, protocol.DockerModeHostSocket}},
	} {
		if got := workloadModes(c.dind, c.hostSocket); !slices.Equal(got, c.want) {
			t.Errorf("dind %v host-socket %v: modes = %v, want %v", c.dind, c.hostSocket, got, c.want)
		}
	}
}

// KIN-225: the run flags --allow-host-socket (off by default) and --dind-image-repos (default: the official
// docker image) reach the node's workload settings; a malformed repository list stops the daemon at start.
func TestCIOptionsFromFlags(t *testing.T) {
	t.Parallel()
	o, err := ciOptionsFrom(false, "")
	if err != nil || o.allowHostSocket || o.dindRepos != nil {
		t.Fatalf("defaults = %+v, %v", o, err)
	}
	o, err = ciOptionsFrom(true, "docker, mirror.example.com/library/docker")
	if err != nil || !o.allowHostSocket || !slices.Equal(o.dindRepos, []string{"docker.io/library/docker", "mirror.example.com/library/docker"}) {
		t.Fatalf("options = %+v, %v", o, err)
	}
	if _, err := ciOptionsFrom(false, "docker:29-dind"); err == nil {
		t.Fatal("a tagged repository accepted")
	}
}

package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const (
	runnerImage  = "ghcr.io/actions/actions-runner:2.339.0@sha256:10b27a808cadac719f97ba54e0aad3f97de2809fae33a9d7c0e7173147952359"
	sidecarImage = "docker:29.8.1-dind@sha256:3f3c01aaaebf7cce837356b688b7c059a4749f10bd7660dec7c58fc454a283f0"
)

func TestParseImageRefAcceptsOnlyDigestPins(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		ref, repo, tag string
		ok             bool
	}{
		{runnerImage, "ghcr.io/actions/actions-runner", "2.339.0", true},
		{"busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec", "busybox", "", true},
		{"localhost:5000/x/y:1@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec", "localhost:5000/x/y", "1", true},
		{"ghcr.io/actions/actions-runner:2.339.0", "", "", false},
		{"ghcr.io/actions/actions-runner:latest", "", "", false},
		{"ghcr.io/actions/actions-runner", "", "", false},
		{"ghcr.io/actions/actions-runner:latest@sha256:10b27a808cadac719f97ba54e0aad3f97de2809fae33a9d7c0e7173147952359", "", "", false},
		{"busybox@sha256:A7DBC319", "", "", false},
		{"Busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec", "", "", false},
		{"-v@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec", "", "", false},
		{"", "", "", false},
	} {
		r, err := ParseImageRef(tc.ref)
		if tc.ok != (err == nil) {
			t.Fatalf("ParseImageRef(%q) err = %v, want ok %v", tc.ref, err, tc.ok)
		}
		if !tc.ok {
			if !errors.Is(err, ErrImageNotPinned) {
				t.Fatalf("ParseImageRef(%q) err = %v, want ErrImageNotPinned", tc.ref, err)
			}
			continue
		}
		if r.Repository != tc.repo || r.Tag != tc.tag || !strings.HasPrefix(r.Digest, "sha256:") {
			t.Fatalf("ParseImageRef(%q) = %+v", tc.ref, r)
		}
		if r.Pinned() != r.Repository+"@"+r.Digest {
			t.Fatalf("Pinned() = %q", r.Pinned())
		}
	}
}

func TestIDsAndNames(t *testing.T) {
	t.Parallel()
	for id, ok := range map[string]bool{"a": true, "abc123": true, strings.Repeat("a", 32): true, "": false,
		strings.Repeat("a", 33): false, "A": false, "a-b": false, "a.b": false, "a/b": false} {
		if ValidRunnerID(id) != ok {
			t.Errorf("ValidRunnerID(%q) != %v", id, ok)
		}
	}
	for id, ok := range map[string]bool{"node1": true, "n_1.x-y": true, "": false, "-n": false, "a b": false,
		strings.Repeat("n", 129): false, "n=1": false} {
		if ValidNodeID(id) != ok {
			t.Errorf("ValidNodeID(%q) != %v", id, ok)
		}
	}
	if ContainerName("r1", RoleRunner) != "kindevai-ghr-r1-runner" || ContainerName("r1", RoleDind) != "kindevai-ghr-r1-dind" {
		t.Fatal("container names")
	}
	if VolumeName("r1", VolumeWork) != "kindevai-ghr-r1-work" || NetworkName("r1") != "kindevai-ghr-r1" {
		t.Fatal("volume/network names")
	}
	if SliceUnit("r1") != "kindevai-ghr-r1.slice" ||
		SliceCgroupPath("r1") != "/kindevai.slice/kindevai-ghr.slice/kindevai-ghr-r1.slice" {
		t.Fatal("slice names")
	}
	if CgroupfsParent("r1") != "/kindevai/ghr-r1" {
		t.Fatal("cgroupfs parent")
	}
}

func TestOwnershipNeedsNodeLabelRunnerLabelAndRegistry(t *testing.T) {
	t.Parallel()
	known := func(id string) bool { return id == "r1" }
	o := Owner{Node: "node1", Known: known}
	own := Labels("node1", "r1", RoleRunner)
	if id, role, ok := o.Owns(own); !ok || id != "r1" || role != RoleRunner {
		t.Fatalf("Owns(own) = %q %q %v", id, role, ok)
	}
	for name, labels := range map[string]map[string]string{
		"no labels":        nil,
		"other node":       Labels("node2", "r1", RoleRunner),
		"unknown runner":   Labels("node1", "r2", RoleRunner),
		"bad runner id":    {LabelOwner: "node1", LabelRunner: "R1", LabelRole: "runner"},
		"bad role":         {LabelOwner: "node1", LabelRunner: "r1", LabelRole: "x"},
		"missing role":     {LabelOwner: "node1", LabelRunner: "r1"},
		"name only owner":  {LabelOwner: "", LabelRunner: "r1", LabelRole: "runner"},
		"empty node owner": {LabelRunner: "r1", LabelRole: "runner"},
	} {
		if _, _, ok := o.Owns(labels); ok {
			t.Errorf("%s: owned", name)
		}
	}
	if _, _, ok := (Owner{Node: "", Known: known}).Owns(Labels("", "r1", RoleRunner)); ok {
		t.Fatal("an owner without a node id owns nothing")
	}
	if _, _, ok := (Owner{Node: "node1"}).Owns(own); ok {
		t.Fatal("an owner without a registry owns nothing")
	}
}

func TestResourcesTranslateToSliceDockerAndCgroupfs(t *testing.T) {
	t.Parallel()
	r := Resources{CPUMillis: 1500, MemoryBytes: 1 << 30, SwapBytes: 256 << 20, CPUWeight: 50}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	want := []string{"CPUAccounting=yes", "MemoryAccounting=yes", "CPUQuota=150%", "MemoryMax=1073741824",
		"MemorySwapMax=268435456", "CPUWeight=50"}
	if got := r.SystemdProperties(); !slices.Equal(got, want) {
		t.Fatalf("SystemdProperties = %v", got)
	}
	files := r.CgroupfsFiles()
	if files["cpu.max"] != "150000 100000" || files["memory.max"] != "1073741824" ||
		files["memory.swap.max"] != "268435456" || files["cpu.weight"] != "50" {
		t.Fatalf("CgroupfsFiles = %v", files)
	}
	cpus, mem, memSwap := r.DockerLimits()
	if cpus != 1_500_000_000 || mem != 1<<30 || memSwap != 1<<30+256<<20 {
		t.Fatalf("DockerLimits = %d %d %d", cpus, mem, memSwap)
	}
	// The default weight resets the kernel default; a fraction of a percent rounds to the nearest percent (≥1).
	d := Resources{CPUMillis: 5, MemoryBytes: 512 << 20}
	if p := d.SystemdProperties(); p[2] != "CPUQuota=1%" || p[5] != "CPUWeight=" {
		t.Fatalf("defaults = %v", p)
	}
	if d.CgroupfsFiles()["cpu.weight"] != "100" || d.CgroupfsFiles()["cpu.max"] != "500 100000" {
		t.Fatalf("cgroupfs defaults = %v", d.CgroupfsFiles())
	}
	for name, bad := range map[string]Resources{
		"no cpu":     {MemoryBytes: 1 << 30},
		"low memory": {CPUMillis: 1000, MemoryBytes: 1 << 20},
		"neg swap":   {CPUMillis: 1000, MemoryBytes: 1 << 30, SwapBytes: -1},
		"weight":     {CPUMillis: 1000, MemoryBytes: 1 << 30, CPUWeight: 10001},
		"huge cpu":   {CPUMillis: MaxCPUMillis + 1, MemoryBytes: 1 << 30},
		"huge mem":   {CPUMillis: 1000, MemoryBytes: MaxBytes + 1},
	} {
		if err := bad.Validate(); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestBudgetProperties(t *testing.T) {
	t.Parallel()
	if got := BudgetProperties(0, 0); !slices.Equal(got, []string{"CPUAccounting=yes", "MemoryAccounting=yes", "CPUQuota=", "MemoryMax=infinity"}) {
		t.Fatalf("unlimited = %v", got)
	}
	if got := BudgetProperties(4000, 8<<30); got[2] != "CPUQuota=400%" || got[3] != "MemoryMax=8589934592" {
		t.Fatalf("budget = %v", got)
	}
}

func TestDindNeedsCgroupV2OrPrivateCgroupNamespace(t *testing.T) {
	t.Parallel()
	if !DindSupported("2", nil) {
		t.Fatal("cgroup v2")
	}
	if !DindSupported("1", []string{"name=seccomp,profile=builtin", "name=cgroupns"}) {
		t.Fatal("v1 with cgroupns")
	}
	if DindSupported("1", []string{"name=seccomp,profile=builtin"}) || DindSupported("", nil) {
		t.Fatal("v1 without private cgroupns must fail closed")
	}
}

func spec(mode string) Spec {
	img, _ := ParseImageRef(runnerImage)
	s := Spec{ID: "r1", Image: img, Mode: mode, Resources: Resources{CPUMillis: 2000, MemoryBytes: 2 << 30, SwapBytes: 0},
		Cmd: []string{"sleep", "infinity"}, Env: []string{"A=1"}}
	if mode == ModeDind {
		s.SidecarImage, _ = ParseImageRef(sidecarImage)
	}
	return s
}

func TestPlanDind(t *testing.T) {
	t.Parallel()
	h := Host{Node: "node1", CgroupParent: "kindevai-ghr-r1.slice", DindSupported: true}
	p, err := NewPlan(h, spec(ModeDind))
	if err != nil {
		t.Fatal(err)
	}
	if p.Network == nil || p.Network.Name != "kindevai-ghr-r1" || p.Network.Labels[LabelOwner] != "node1" {
		t.Fatalf("network = %+v", p.Network)
	}
	var vols []string
	for _, v := range p.Volumes {
		vols = append(vols, v.Kind)
		if v.Labels[LabelRunner] != "r1" || v.Labels[LabelOwner] != "node1" || v.Labels[LabelRole] != "volume-"+v.Kind {
			t.Fatalf("volume labels %v", v.Labels)
		}
	}
	if !slices.Equal(vols, []string{VolumeWork, VolumeExternals, VolumeSocket, VolumeDocker, VolumeConfig}) {
		t.Fatalf("volumes = %v", vols)
	}
	if len(p.Containers) != 2 || p.Containers[0].Role != RoleRunner || p.Containers[1].Role != RoleDind {
		t.Fatalf("containers = %+v (runner first: its externals fill the shared volume)", p.Containers)
	}
	run, dind := p.Containers[0], p.Containers[1]
	for _, c := range p.Containers {
		if c.CgroupParent != "kindevai-ghr-r1.slice" || c.Labels[LabelOwner] != "node1" || c.Labels[LabelRole] != c.Role ||
			c.NanoCPUs != 2e9 || c.Memory != 2<<30 || c.MemorySwap != 2<<30 || c.Network != "kindevai-ghr-r1" {
			t.Fatalf("%s: %+v", c.Role, c)
		}
	}
	if run.Privileged || run.Image != spec(ModeDind).Image.Pinned() || !slices.Contains(run.Env, "DOCKER_HOST=unix:///run/kindevai-docker/docker.sock") ||
		!slices.Contains(run.Env, "A=1") || run.User != "runner" || run.StopTimeout != 40 || !run.Init {
		t.Fatalf("runner = %+v", run)
	}
	if !dind.Privileged || !dind.CgroupnsPrivate || !slices.Contains(dind.Cmd, "--group=123") ||
		!slices.Contains(dind.Cmd, "--host=unix:///run/kindevai-docker/docker.sock") || !slices.Contains(dind.Env, "DOCKER_TLS_CERTDIR=") {
		t.Fatalf("dind = %+v", dind)
	}
	// work and externals at identical paths in both, the socket volume in both, /var/lib/docker only in the sidecar.
	mounts := func(c ContainerSpec) map[string]string {
		m := map[string]string{}
		for _, x := range c.Mounts {
			m[x.Target] = x.Source
		}
		return m
	}
	rm, dm := mounts(run), mounts(dind)
	for _, target := range []string{WorkDir, ExternalsDir, SocketDir} {
		if rm[target] == "" || rm[target] != dm[target] {
			t.Fatalf("%s: runner %q dind %q", target, rm[target], dm[target])
		}
	}
	if dm["/var/lib/docker"] != "kindevai-ghr-r1-docker" || rm["/var/lib/docker"] != "" {
		t.Fatal("docker data volume")
	}
	// KIN-217: the sidecar's /run is a fresh tmpfs on every start — a stale containerd/dockerd pid file in the
	// container's layer (a recycled pid) otherwise keeps the inner daemon from starting after a stop.
	if !slices.Contains(dind.Mounts, Mount{Type: MountTmpfs, Target: "/run"}) ||
		slices.ContainsFunc(run.Mounts, func(m Mount) bool { return m.Type == MountTmpfs }) {
		t.Fatalf("dind /run tmpfs: %+v", dind.Mounts)
	}
	if p.WorkDir != WorkDir {
		t.Fatalf("work dir %q", p.WorkDir)
	}
}

func TestPlanIsolatedHasNoDocker(t *testing.T) {
	t.Parallel()
	p, err := NewPlan(Host{Node: "node1", CgroupParent: "kindevai-ghr-r1.slice"}, spec(ModeIsolated))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Containers) != 1 || p.Containers[0].Privileged || len(p.Volumes) != 3 { // work, externals, config (KIN-213)
		t.Fatalf("plan = %+v", p)
	}
	for _, e := range p.Containers[0].Env {
		if strings.HasPrefix(e, "DOCKER_HOST=") {
			t.Fatal("isolated runner gets a Docker host")
		}
	}
}

func TestPlanHostSocketNeedsTrustAndIdenticalWorkPath(t *testing.T) {
	t.Parallel()
	h := Host{Node: "node1", CgroupParent: "kindevai-ghr-r1.slice", HostSocketPath: "/var/run/docker.sock", HostSocketGID: 989,
		AllowHostSocket: true}
	s := spec(ModeHostSocket)
	s.HostWorkDir = "/var/lib/kindevai-runner/ghr/r1/work"
	if _, err := NewPlan(h, s); !errors.Is(err, ErrInvalidSpec) {
		t.Fatalf("untrusted host socket: %v", err)
	}
	s.TrustedHostSocket = true
	p, err := NewPlan(h, s)
	if err != nil {
		t.Fatal(err)
	}
	c := p.Containers[0]
	var sock, work bool
	for _, m := range c.Mounts {
		sock = sock || (m.Type == MountBind && m.Source == "/var/run/docker.sock" && m.Target == "/var/run/docker.sock")
		work = work || (m.Type == MountBind && m.Source == s.HostWorkDir && m.Target == s.HostWorkDir)
	}
	if !sock || !work || !slices.Equal(c.GroupAdd, []string{"989"}) || p.WorkDir != s.HostWorkDir {
		t.Fatalf("host-socket runner = %+v", c)
	}
	s.HostWorkDir = "relative"
	if _, err := NewPlan(h, s); !errors.Is(err, ErrInvalidSpec) {
		t.Fatal("relative host work dir")
	}
}

func TestPlanRefusals(t *testing.T) {
	t.Parallel()
	h := Host{Node: "node1", CgroupParent: "kindevai-ghr-r1.slice", DindSupported: true}
	for name, mut := range map[string]func(*Spec, *Host){
		"bad id":           func(s *Spec, _ *Host) { s.ID = "R-1" },
		"bad node":         func(_ *Spec, h *Host) { h.Node = "" },
		"no cgroup parent": func(_ *Spec, h *Host) { h.CgroupParent = "" },
		"unpinned image":   func(s *Spec, _ *Host) { s.Image = ImageRef{Repository: "x"} },
		"no sidecar":       func(s *Spec, _ *Host) { s.SidecarImage = ImageRef{} },
		"unknown mode":     func(s *Spec, _ *Host) { s.Mode = "privileged" },
		"bad resources":    func(s *Spec, _ *Host) { s.Resources.CPUMillis = 0 },
		"env newline":      func(s *Spec, _ *Host) { s.Env = []string{"A=1\nB=2"} },
		"env no name":      func(s *Spec, _ *Host) { s.Env = []string{"=x"} },
		"env docker host":  func(s *Spec, _ *Host) { s.Env = []string{"DOCKER_HOST=tcp://evil:2375"} },
	} {
		s, hh := spec(ModeDind), h
		mut(&s, &hh)
		if _, err := NewPlan(hh, s); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	if _, err := NewPlan(Host{Node: "node1", CgroupParent: "x.slice"}, spec(ModeDind)); !errors.Is(err, ErrCgroupUnsupported) {
		t.Fatalf("dind without cgroup support: %v", err)
	}
}

// KIN-225: the node owner's local opt-in (ai-runner run --allow-host-socket) is needed on top of the Owner's trust
// in the Control Plane: without it the agent plans no host-socket runner (fail closed).
func TestPlanHostSocketNeedsTheNodesLocalOptIn(t *testing.T) {
	t.Parallel()
	h := Host{Node: "node1", CgroupParent: "kindevai-ghr-r1.slice", HostSocketPath: "/var/run/docker.sock", HostSocketGID: 989}
	s := spec(ModeHostSocket)
	s.HostWorkDir, s.TrustedHostSocket = "/var/lib/kindevai-runner/ghr/r1/work", true
	if _, err := NewPlan(h, s); !errors.Is(err, ErrHostSocketNotAllowed) {
		t.Fatalf("host-socket without the node's opt-in: %v", err)
	}
	h.AllowHostSocket = true
	if _, err := NewPlan(h, s); err != nil {
		t.Fatal(err)
	}
	h.AllowHostSocket = false
	if _, err := NewPlan(h, spec(ModeIsolated)); err != nil {
		t.Fatalf("isolated needs no opt-in: %v", err)
	}
}

// KIN-225: the privileged dind sidecar runs only an official docker:*-dind image pinned by digest (or one of the
// repositories the node owner listed with --dind-image-repos), whatever the Control Plane sends.
func TestDindSidecarImageAllowlist(t *testing.T) {
	t.Parallel()
	const d = "@sha256:3f3c01aaaebf7cce837356b688b7c059a4749f10bd7660dec7c58fc454a283f0"
	for ref, want := range map[string]bool{
		"docker:29.8.1-dind" + d:                     true,
		"docker.io/library/docker:28.0-dind" + d:     true,
		"index.docker.io/library/docker:27-dind" + d: true,
		"docker:29.8.1" + d:                          false, // not a dind tag
		"docker:dind-rootless" + d:                   false,
		"docker" + d:                                 false, // no tag: unknown flavour
		"evil/docker:29.8.1-dind" + d:                false,
		"ghcr.io/evil/docker:29.8.1-dind" + d:        false,
		"docker.io/library/dockerx:29.8.1-dind" + d:  false,
		"mirror.example.com/docker:29.8.1-dind" + d:  false, // not listed by default
		"ubuntu:24.04-dind" + d:                      false,
	} {
		r, err := ParseImageRef(ref)
		if err != nil {
			t.Fatalf("%s: %v", ref, err)
		}
		if got := DindImageAllowed(r, nil); got != want {
			t.Errorf("%s: allowed = %v, want %v", ref, got, want)
		}
	}
	mirror, _ := ParseImageRef("mirror.example.com/docker:29.8.1-dind" + d)
	official, _ := ParseImageRef("docker:29.8.1-dind" + d)
	repos := []string{"mirror.example.com/docker"}
	if !DindImageAllowed(mirror, repos) || DindImageAllowed(official, repos) {
		t.Fatal("a configured list replaces the default")
	}
	if DindImageAllowed(ImageRef{Repository: "docker", Tag: "29-dind"}, nil) {
		t.Fatal("an unpinned image is never allowed")
	}

	h := Host{Node: "node1", CgroupParent: "kindevai-ghr-r1.slice", DindSupported: true}
	s := spec(ModeDind)
	s.SidecarImage, _ = ParseImageRef("evil/docker:29.8.1-dind" + d)
	if _, err := NewPlan(h, s); !errors.Is(err, ErrSidecarImageNotAllowed) {
		t.Fatalf("foreign sidecar image planned: %v", err)
	}
	h.DindImageRepos = []string{"docker.io/evil/docker"}
	if _, err := NewPlan(h, s); err != nil {
		t.Fatalf("listed repository refused: %v", err)
	}
}

func TestParseDindImageRepos(t *testing.T) {
	t.Parallel()
	got, err := ParseDindImageRepos(" docker , mirror.example.com:5000/library/docker,")
	if err != nil || !slices.Equal(got, []string{"docker.io/library/docker", "mirror.example.com:5000/library/docker"}) {
		t.Fatalf("repos = %v, %v", got, err)
	}
	if got, err := ParseDindImageRepos(""); err != nil || got != nil {
		t.Fatalf("empty = %v, %v (nil: the default)", got, err)
	}
	for _, bad := range []string{"Docker", "docker:29-dind", "docker@sha256:x", "a b", "/docker", "docker/"} {
		if _, err := ParseDindImageRepos(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

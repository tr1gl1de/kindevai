package docker

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/workloads/domain"
)

// fakeDaemon serves handler on a unix socket and records every request after /version.
type fakeDaemon struct {
	mu   sync.Mutex
	reqs []string
}

func (f *fakeDaemon) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.reqs...)
}

func serve(t *testing.T, api string, h http.HandlerFunc) (*Client, *fakeDaemon) {
	t.Helper()
	sock := filepath.Join(t.TempDir(), "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeDaemon{}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			_ = json.NewEncoder(w).Encode(map[string]string{"ApiVersion": api, "MinAPIVersion": "1.24"})
			return
		}
		f.mu.Lock()
		f.reqs = append(f.reqs, r.Method+" "+r.URL.Path)
		f.mu.Unlock()
		h(w, r)
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	c, err := Dial(t.Context(), sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c, f
}

func TestDialNegotiatesTheAPIVersion(t *testing.T) {
	t.Parallel()
	for api, want := range map[string]string{"1.52": "1.47", "1.47": "1.47", "1.43": "1.43", "1.41": "1.41"} {
		c, _ := serve(t, api, func(http.ResponseWriter, *http.Request) {})
		if c.version != want {
			t.Errorf("daemon %s: client %s, want %s", api, c.version, want)
		}
	}
	sock := filepath.Join(t.TempDir(), "d.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"ApiVersion":"1.40"}`)
	})}
	go func() { _ = srv.Serve(l) }()
	t.Cleanup(func() { _ = srv.Close() })
	if _, err := Dial(t.Context(), sock); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("old daemon: %v", err)
	}
}

func TestPullRefusesUnpinnedImagesWithoutAnyRequest(t *testing.T) {
	t.Parallel()
	c, f := serve(t, "1.47", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(500) })
	e, err := NewEngine(c, "node1", func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"ghcr.io/actions/actions-runner:latest", "ghcr.io/actions/actions-runner:2.339.0",
		"busybox", "ghcr.io/actions/actions-runner:latest@sha256:10b27a808cadac719f97ba54e0aad3f97de2809fae33a9d7c0e7173147952359"} {
		if err := e.Pull(t.Context(), ref); !errors.Is(err, domain.ErrImageNotPinned) {
			t.Errorf("Pull(%q) = %v", ref, err)
		}
	}
	if got := f.seen(); len(got) != 0 {
		t.Fatalf("requests sent for unpinned images: %v", got)
	}
}

func TestPullFailsOnAStreamErrorAndChecksTheDigest(t *testing.T) {
	t.Parallel()
	const ref = "busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"
	var gotQuery string
	c, _ := serve(t, "1.47", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.47/images/create":
			gotQuery = r.URL.RawQuery
			_, _ = io.WriteString(w, `{"status":"Pulling"}`+"\n"+`{"errorDetail":{"message":"manifest unknown"},"error":"manifest unknown"}`+"\n")
		default:
			w.WriteHeader(404)
		}
	})
	e, _ := NewEngine(c, "node1", func(string) bool { return true })
	if err := e.Pull(t.Context(), ref); err == nil || !strings.Contains(err.Error(), "manifest unknown") {
		t.Fatalf("stream error: %v", err)
	}
	if !strings.Contains(gotQuery, "tag=sha256%3Aa7dbc319") || !strings.Contains(gotQuery, "fromImage=busybox") {
		t.Fatalf("pull query %q", gotQuery)
	}
	c2, _ := serve(t, "1.47", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1.47/images/create" {
			_, _ = io.WriteString(w, `{"status":"Done"}`)
			return
		}
		_, _ = io.WriteString(w, `{"Id":"sha256:x","RepoDigests":["busybox@sha256:0000000000000000000000000000000000000000000000000000000000000000"]}`)
	})
	e2, _ := NewEngine(c2, "node1", func(string) bool { return true })
	if err := e2.Pull(t.Context(), ref); err == nil || !strings.Contains(err.Error(), "digest not present") {
		t.Fatalf("digest check: %v", err)
	}
}

func frame(stream byte, s string) []byte {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
	return append(h, s...)
}

func TestDemuxKeepsTheLastBytes(t *testing.T) {
	t.Parallel()
	var b bytes.Buffer
	b.Write(frame(1, "hello "))
	b.Write(frame(2, "world"))
	out, err := demux(&b, 1<<10)
	if err != nil || string(out) != "hello world" {
		t.Fatalf("demux = %q %v", out, err)
	}
	b.Reset()
	b.Write(frame(1, strings.Repeat("a", 100)))
	b.Write(frame(1, "tail"))
	out, err = demux(&b, 6)
	if err != nil || string(out) != "aatail" {
		t.Fatalf("bounded demux = %q %v", out, err)
	}
	b.Reset()
	b.Write(frame(1, strings.Repeat("x", 1000)+"end"))
	if out, err = demux(&b, 4); err != nil || string(out) != "xend" {
		t.Fatalf("big frame = %q %v", out, err)
	}
	if _, err := demux(&b, 0); err == nil {
		t.Fatal("zero bound accepted")
	}
	b.Reset()
	b.Write(frame(1, "abc")[:9])
	if _, err := demux(&b, 10); err == nil {
		t.Fatal("truncated frame accepted")
	}
}

func TestUnknownRunnerIsRefusedBeforeAnyRequest(t *testing.T) {
	t.Parallel()
	c, f := serve(t, "1.47", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `[]`) })
	e, _ := NewEngine(c, "node1", func(id string) bool { return id == "r1" })
	ctx := t.Context()
	for name, op := range map[string]func(string) error{
		"stop":   func(id string) error { return e.Stop(ctx, id, 1) },
		"kill":   func(id string) error { return e.Kill(ctx, id) },
		"remove": func(id string) error { return e.Remove(ctx, id, true) },
		"start":  func(id string) error { return e.Start(ctx, domain.Plan{ID: id}) },
		"create": func(id string) error { return e.Create(ctx, domain.Plan{ID: id}) },
		"logs":   func(id string) error { _, err := e.Logs(ctx, id, domain.RoleRunner, 10, 10); return err },
		"exec": func(id string) error {
			_, _, err := e.Exec(ctx, id, domain.RoleRunner, ExecSpec{Cmd: []string{"true"}}, 10)
			return err
		},
	} {
		for _, id := range []string{"r2", "R1", "", "r1/../x"} {
			if err := op(id); !errors.Is(err, ErrNotOwned) {
				t.Errorf("%s(%q) = %v", name, id, err)
			}
		}
	}
	if got := f.seen(); len(got) != 0 {
		t.Fatalf("requests for unknown runners: %v", got)
	}
	if _, err := NewEngine(c, "", func(string) bool { return true }); err == nil {
		t.Fatal("engine without node id")
	}
}

// A volume name already taken by somebody else comes back from Docker unchanged: never adopted, never removed.
func TestCreateDoesNotAdoptAForeignVolume(t *testing.T) {
	t.Parallel()
	c, f := serve(t, "1.47", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.47/containers/json", "/v1.47/networks":
			_, _ = io.WriteString(w, `[]`)
		case "/v1.47/volumes":
			_, _ = io.WriteString(w, `{"Volumes":[]}`)
		case "/v1.47/networks/create":
			_, _ = io.WriteString(w, `{"Id":"n1"}`)
		case "/v1.47/volumes/create":
			_, _ = io.WriteString(w, `{"Name":"kindevai-ghr-r1-work","Labels":{"app":"someone-else"}}`)
		default:
			w.WriteHeader(500)
		}
	})
	e, _ := NewEngine(c, "node1", func(id string) bool { return id == "r1" })
	img, _ := domain.ParseImageRef("busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec")
	p, err := domain.NewPlan(domain.Host{Node: "node1", CgroupParent: "kindevai-ghr-r1.slice"}, domain.Spec{ID: "r1",
		Image: img, Mode: domain.ModeIsolated, Resources: domain.Resources{CPUMillis: 1000, MemoryBytes: 1 << 30}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Create(t.Context(), p); !errors.Is(err, ErrForeign) {
		t.Fatalf("Create = %v", err)
	}
	for _, r := range f.seen() {
		if strings.HasPrefix(r, "DELETE") || strings.Contains(r, "/containers/create") {
			t.Fatalf("acted after finding a foreign volume: %v", f.seen())
		}
	}
}

func TestExecErrorsNeverCarryTheEnvironment(t *testing.T) {
	t.Parallel()
	c, _ := serve(t, "1.47", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1.47/containers/json" {
			_, _ = io.WriteString(w, `[{"Id":"c1","Labels":{"io.kindevai.owner":"node1","io.kindevai.ghrunner":"r1","io.kindevai.role":"runner"}}]`)
			return
		}
		if r.URL.Path == "/v1.47/volumes" {
			_, _ = io.WriteString(w, `{"Volumes":[]}`)
			return
		}
		if r.URL.Path == "/v1.47/networks" {
			_, _ = io.WriteString(w, `[]`)
			return
		}
		b, _ := io.ReadAll(r.Body)
		w.WriteHeader(500)
		_, _ = w.Write(b) // a daemon echoing the request must still not leak it through our error
	})
	e, _ := NewEngine(c, "node1", func(id string) bool { return id == "r1" })
	_, _, err := e.Exec(t.Context(), "r1", domain.RoleRunner, ExecSpec{Cmd: []string{"./config.sh"}, Env: []string{"RUNNER_TOKEN=s3cr3t"}}, 10)
	if err == nil {
		t.Fatal("no error")
	}
	if strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("token in error: %v", err)
	}
}

// Create re-checks a plan it is handed: nothing reaches Docker for objects of another runner or node, a privileged
// runner, an unpinned image or a host path outside host-socket mode.
func TestCreateRefusesATamperedPlan(t *testing.T) {
	t.Parallel()
	c, f := serve(t, "1.47", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1.47/volumes" {
			_, _ = io.WriteString(w, `{"Volumes":[]}`)
			return
		}
		_, _ = io.WriteString(w, `[]`)
	})
	e, _ := NewEngine(c, "node1", func(id string) bool { return id == "r1" || id == "r2" })
	img, _ := domain.ParseImageRef("busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec")
	plan := func() domain.Plan {
		p, err := domain.NewPlan(domain.Host{Node: "node1", CgroupParent: "kindevai-ghr-r1.slice"}, domain.Spec{ID: "r1",
			Image: img, Mode: domain.ModeIsolated, Resources: domain.Resources{CPUMillis: 1000, MemoryBytes: 1 << 30}})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	for name, mut := range map[string]func(*domain.Plan){
		"other runner labels": func(p *domain.Plan) { p.Containers[0].Labels = domain.Labels("node1", "r2", domain.RoleRunner) },
		"other node labels":   func(p *domain.Plan) { p.Containers[0].Labels = domain.Labels("node2", "r1", domain.RoleRunner) },
		"other name":          func(p *domain.Plan) { p.Containers[0].Name = domain.ContainerName("r2", domain.RoleRunner) },
		"privileged runner":   func(p *domain.Plan) { p.Containers[0].Privileged = true },
		"tag image":           func(p *domain.Plan) { p.Containers[0].Image = "busybox:latest" },
		"bind mount": func(p *domain.Plan) {
			p.Containers[0].Mounts = append(p.Containers[0].Mounts, domain.Mount{Type: domain.MountBind, Source: "/", Target: "/host"})
		},
		"foreign volume name": func(p *domain.Plan) { p.Volumes[0].Name = "data" },
		"no network":          func(p *domain.Plan) { p.Network = nil },
	} {
		p := plan()
		mut(&p)
		if err := e.Create(t.Context(), p); !errors.Is(err, domain.ErrInvalidSpec) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, r := range f.seen() {
		if !strings.HasPrefix(r, "GET") {
			t.Fatalf("a tampered plan reached Docker: %v", f.seen())
		}
	}
}

func TestTopReturnsCommandLines(t *testing.T) {
	t.Parallel()
	c, f := serve(t, "1.47", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"Titles": []string{"UID", "PID", "CMD"},
			"Processes": [][]string{{"runner", "1", "/home/runner/bin/Runner.Listener run"}, {"runner", "9", "Runner.Worker spawnclient"}}})
	})
	got, err := c.Top(t.Context(), "abc")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1] != "Runner.Worker spawnclient" {
		t.Fatalf("Top = %q", got)
	}
	if s := f.seen(); len(s) != 1 || s[0] != "GET /v1.47/containers/abc/top" {
		t.Fatalf("requests = %v", s)
	}
}

// KIN-217: containers (running or stopped) without a Kindevai owner label count as other applications on the node.
func TestForeignContainersCountsUnlabelled(t *testing.T) {
	t.Parallel()
	var all string
	c, _ := serve(t, "1.47", func(w http.ResponseWriter, r *http.Request) {
		all = r.URL.Query().Get("all")
		_, _ = io.WriteString(w, `[{"Id":"a","Labels":{}},{"Id":"b","Labels":{"app":"db"}},
			{"Id":"c","Labels":{"io.kindevai.owner":"node1"}},{"Id":"d","Labels":{"io.kindevai.owner":"other"}}]`)
	})
	e, _ := NewEngine(c, "node1", func(string) bool { return true })
	n, err := e.ForeignContainers(t.Context())
	if err != nil || n != 2 || all != "1" {
		t.Fatalf("foreign = %d %v (all=%s)", n, err, all)
	}
}

// The dind disk check and prune go only into an owned runner's sidecar: an unknown runner gets no request at all.
func TestDindPruneIsRefusedForUnknownRunners(t *testing.T) {
	t.Parallel()
	c, f := serve(t, "1.47", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, `[]`) })
	e, _ := NewEngine(c, "node1", func(id string) bool { return id == "r1" })
	if err := e.PruneDind(t.Context(), "r2"); !errors.Is(err, ErrNotOwned) {
		t.Fatalf("prune: %v", err)
	}
	if _, _, err := e.DindDisk(t.Context(), "r2"); !errors.Is(err, ErrNotOwned) {
		t.Fatalf("disk: %v", err)
	}
	if got := f.seen(); len(got) != 0 {
		t.Fatalf("requests: %v", got)
	}
}

// KIN-225: the helper that empties a host-socket runner's directory as root is checked before any Docker call
// (known runner, pinned image, an absolute clean directory named after the runner); it runs without network,
// unprivileged, binds only that directory at the same path, carries the node's labels and is removed afterwards.
func TestCleanHostDirRunsAConfinedHelper(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var created CreateContainer
	c, f := serve(t, "1.47", func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1.47/containers/json" || r.URL.Path == "/v1.47/networks":
			_, _ = io.WriteString(w, `[]`)
		case r.URL.Path == "/v1.47/volumes":
			_, _ = io.WriteString(w, `{"Volumes":[]}`)
		case r.URL.Path == "/v1.47/containers/create":
			mu.Lock()
			_ = json.NewDecoder(r.Body).Decode(&created)
			mu.Unlock()
			_, _ = io.WriteString(w, `{"Id":"h1"}`)
		case r.URL.Path == "/v1.47/containers/h1/wait":
			_, _ = io.WriteString(w, `{"StatusCode":0}`)
		case r.URL.Path == "/v1.47/containers/h1/start", r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(500)
		}
	})
	e, _ := NewEngine(c, "node1", func(id string) bool { return id == "r1" })
	const img = "busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"
	for name, call := range map[string][3]string{
		"unknown runner": {"r2", img, "/data/ghr/r2"},
		"unpinned image": {"r1", "busybox:1", "/data/ghr/r1"},
		"other dir":      {"r1", img, "/data/ghr/r2"},
		"relative dir":   {"r1", img, "ghr/r1"},
		"unclean dir":    {"r1", img, "/data/ghr/../r1"},
		"top level":      {"r1", img, "/r1"},
	} {
		if err := e.CleanHostDir(t.Context(), call[0], call[1], call[2]); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if got := f.seen(); len(got) != 0 {
		t.Fatalf("refused calls reached Docker: %v", got)
	}
	if err := e.CleanHostDir(t.Context(), "r1", img, "/data/ghr/r1"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	hc := created.HostConfig
	if created.Image != img || created.User != "0:0" || hc.NetworkMode != "none" || hc.Privileged || hc.Memory == 0 ||
		len(hc.Mounts) != 1 || hc.Mounts[0] != (MountSpec{Type: "bind", Source: "/data/ghr/r1", Target: "/data/ghr/r1"}) ||
		strings.Join(append(created.Entrypoint, created.Cmd...), " ") != "find /data/ghr/r1 -mindepth 1 -delete" ||
		strings.Join(hc.CapDrop, ",") != "ALL" || strings.Join(hc.CapAdd, ",") != "DAC_OVERRIDE,FOWNER" ||
		strings.Join(hc.SecurityOpt, ",") != "no-new-privileges" || !hc.ReadonlyRootfs || hc.PidsLimit == 0 ||
		created.Labels[domain.LabelOwner] != "node1" || created.Labels[domain.LabelRunner] != "r1" ||
		created.Labels[domain.LabelRole] != domain.RoleCleanup {
		t.Fatalf("helper = %+v", created)
	}
	seen := strings.Join(f.seen(), "\n")
	if !strings.Contains(seen, "POST /v1.47/containers/h1/wait") || !strings.Contains(seen, "DELETE /v1.47/containers/h1") {
		t.Fatalf("helper not awaited and removed: %v", f.seen())
	}
}

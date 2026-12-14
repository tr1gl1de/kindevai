package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/bootstrap"
)

// seededDemo returns a new temporary copy of the pinned demo seed. The seed is deterministic and takes about a
// minute under -race on a loaded CI runner, so it runs once per test binary and every test gets its own copy (KIN-194).
func seededDemo(t *testing.T) string {
	t.Helper()
	return demoTemplate.copy(t)
}

// twoDemoSeeds returns copies of two pinned demo seeds made independently of each other: the template and a second
// seed (tests of the seed itself, KIN-154/KIN-189). The second seed is made once per test binary too, concurrently
// with the template, so its tests cost one seed instead of one or two each (KIN-193).
func twoDemoSeeds(t *testing.T) (string, string) {
	t.Helper()
	second := make(chan struct{})
	go func() {
		defer close(second)
		secondDemo.seed()
	}()
	demoTemplate.seed()
	<-second // before any copy can fail the test: TestMain removes the seeds once no seed is still being made
	return demoTemplate.copy(t), secondDemo.copy(t)
}

// pinnedSeed is one demo seed with the pinned clock, made once per test binary in a temporary directory that
// TestMain removes.
type pinnedSeed struct {
	once sync.Once
	dir  string
	err  error
}

// demoTemplate is the binary's shared pinned demo seed; secondDemo is the second one the seed's own tests compare
// it with.
var demoTemplate, secondDemo pinnedSeed

func (p *pinnedSeed) seed() {
	p.once.Do(func() {
		root, err := os.MkdirTemp("", "kindevai-demo-template-")
		if err != nil {
			p.err = err
			return
		}
		p.dir = filepath.Join(root, "demo")
		p.err = seedDemo(context.Background(), p.dir, demoEpoch, demoClockPinned, slog.New(slog.DiscardHandler))
	})
}

// copy seeds once and returns a new temporary copy of the seed.
func (p *pinnedSeed) copy(t *testing.T) string {
	t.Helper()
	p.seed()
	if p.err != nil {
		t.Fatalf("seeding the demo: %v", p.err)
	}
	dir := filepath.Join(t.TempDir(), "demo")
	if err := copyTree(p.dir, dir); err != nil {
		t.Fatal(err)
	}
	return dir
}

func removeDemoTemplate() {
	for _, p := range []*pinnedSeed{&demoTemplate, &secondDemo} {
		if p.dir != "" {
			_ = os.RemoveAll(filepath.Dir(p.dir))
		}
	}
}

// copyTree copies the directory src to dst (which must not exist), keeping every file's and directory's mode.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		to := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(to, info.Mode().Perm())
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("copying %s: not a regular file", p)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
}

// AC (KIN-154): the seed fills a temp dir and the served HTTP API lists the expected tasks per state; /api/health
// says the Control Plane serves demo data.
func TestDemoSeedListsTheExpectedTasksPerState(t *testing.T) {
	t.Parallel()
	dir := seededDemo(t)
	base, stop := startServe(t, dir)
	defer stop()
	s := newHTTPSession(t, base)
	if h := s.must(200, "GET", "/api/health", ""); h["demo"] != true {
		t.Fatalf("health = %v, want demo true", h)
	}
	s.must(200, "POST", "/api/auth/login", `{"login":"`+demoLogin+`","password":"`+demoPassword+`"}`)
	_, body := s.do("GET", "/api/tasks", "")
	var list struct {
		Tasks []struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"tasks"`
		Total struct {
			Seconds float64 `json:"seconds"`
		} `json:"total"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("tasks %s: %v", body, err)
	}
	got := map[string]int{}
	for _, x := range list.Tasks {
		got[x.State]++
	}
	want := map[string]int{"COMPLETED": 12, "FAILED": 2, "CANCELLED": 1, "BLOCKED": 2, "VERIFYING": 2,
		"AWAITING_APPROVAL": 2, "RUNNING": 2, "READY": 2, "ANALYZING": 1, "CREATED": 2}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("tasks per state = %v, want %v", got, want)
	}
	if !strings.Contains(body, "Fix rounding in VAT invoice export") {
		t.Errorf("tasks do not include the seeded titles: %.300s", body)
	}
	var done string
	for _, x := range list.Tasks {
		if x.State == "COMPLETED" {
			done = x.ID
		}
	}
	for path, want := range map[string]string{
		"/api/tasks/" + done:           "https://github.com/",
		"/api/projects":                "Acme Payments",
		"/api/runners":                 "build-01",
		"/api/approvals?state=pending": "Encrypt card fingerprints at rest",
		"/api/alerts":                  "runner_unreachable",
		"/api/audit?limit=200":         "workflow.pull_request_opened",
		"/api/overview?period=30d":     `"runners":{"online"`, // KIN-158 dashboard wired
	} {
		code, out := s.do("GET", path, "")
		if code != 200 || !strings.Contains(out, want) {
			t.Errorf("GET %s = %d, want %q in %.300s", path, code, want, out)
		}
	}
}

// AC (KIN-154): the seed refuses a data directory that is not empty, so it can never touch a real installation.
func TestDemoSeedRefusesANonEmptyDataDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("real data"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := run(t.Context(), []string{"demo", "--seed-only", "--data-dir", dir}, io.Discard, io.Discard, nil)
	if !errors.Is(err, errDemoDirNotEmpty) {
		t.Fatalf("demo on a non-empty dir = %v, want errDemoDirNotEmpty", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("the seed wrote into the non-empty dir: %v", entries)
	}
}

// AC (KIN-154): a regular installation is never in demo mode: no marker, no demo flag on /api/health.
func TestServeWithoutTheMarkerIsNoDemo(t *testing.T) {
	t.Parallel()
	base, stop := startServe(t, newDataDir(t))
	defer stop()
	if h := newHTTPSession(t, base).must(200, "GET", "/api/health", ""); h["demo"] != nil {
		t.Fatalf("health = %v, want no demo flag", h)
	}
}

// AC (KIN-154): fixed clock and IDs, so two seeds are the same dataset (stable screenshots).
func TestDemoSeedIsDeterministic(t *testing.T) {
	t.Parallel()
	dump := func(dir string) string {
		d, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db", "platform.db")+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		var b strings.Builder
		for _, q := range []string{
			"SELECT id, project_id, title, state, created_at, updated_at FROM tasks ORDER BY id",
			"SELECT id, login FROM users ORDER BY id",
			"SELECT id, hostname, status FROM runners ORDER BY id",
			// KIN-189: with the subject and state, so an alert ID that changes hands between seeds shows up.
			"SELECT id, kind, subject, state, first_seen_at FROM alerts ORDER BY id",
		} {
			b.WriteString(queryText(t, d, q))
		}
		return b.String()
	}
	first, second := twoDemoSeeds(t)
	a, b := dump(first), dump(second)
	if a != b || !strings.Contains(a, demoEpoch.Add(-29*24*time.Hour).Format("2006-01-02")) {
		t.Fatalf("two seeds differ or miss the fixed clock:\n%s\n---\n%s", a, b)
	}
}

// KIN-189: the seed always leaves the same alerts open (the visual suite's alerts screen showed one storage alert
// or the other, depending on which of two concurrently delivered outbox events took the next ID first).
func TestDemoSeedLeavesTheSameAlertsOpen(t *testing.T) {
	t.Parallel()
	first, second := twoDemoSeeds(t) // two seeds of their own: the flake was one seed differing from another
	for _, dir := range []string{first, second} {
		d, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db", "platform.db")+"?mode=ro")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })
		got := queryText(t, d, `SELECT a.kind, coalesce(r.hostname, a.subject) FROM alerts a
			LEFT JOIN runners r ON a.subject IN (r.id, r.id || '/workspaces')
			WHERE a.state = 'OPEN' ORDER BY a.kind, 2`)
		want := "runner_unreachable win-ws-07\nstorage_level anna-macbook\n" + blockedTaskAlerts(t, d)
		if got != want {
			t.Fatalf("open alerts:\n%s\nwant:\n%s", got, want)
		}
	}
}

// blockedTaskAlerts are the rows expected for the seeded blocked tasks (a refused merge, a runner that went offline).
func blockedTaskAlerts(t *testing.T, d *sql.DB) string {
	t.Helper()
	return queryText(t, d, "SELECT 'task_blocked', id FROM tasks WHERE state = 'BLOCKED' ORDER BY id")
}

// AC (KIN-154): make demo recreates and make demo-clean removes only a directory the seed made.
func TestDemoResetRemovesOnlyADemoDir(t *testing.T) {
	t.Parallel()
	real := t.TempDir()
	if err := os.WriteFile(filepath.Join(real, "keep.txt"), []byte("real data"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--reset", "--remove"} {
		err := run(t.Context(), []string{"demo", flag, "--seed-only", "--data-dir", real}, io.Discard, io.Discard, nil)
		if !errors.Is(err, errNotDemoDir) {
			t.Fatalf("demo %s on a real dir = %v, want errNotDemoDir", flag, err)
		}
	}
	if _, err := os.Stat(filepath.Join(real, "keep.txt")); err != nil {
		t.Fatalf("the real dir was touched: %v", err)
	}
	demo := filepath.Join(t.TempDir(), "demo")
	if err := os.MkdirAll(demo, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeDemo(demo, demoInfo{Version: 1, SeededAt: demoEpoch, Login: demoLogin}); err != nil {
		t.Fatal(err)
	}
	if err := run(t.Context(), []string{"demo", "--remove", "--data-dir", demo}, io.Discard, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(demo); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the demo dir is still there: %v", err)
	}
}

// queryText is the rows of q, one line each.
func queryText(t *testing.T, d *sql.DB, q string) string {
	t.Helper()
	rows, err := d.QueryContext(t.Context(), q)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(&b, vals...)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// Review finding (KIN-154): a demo.json copied into a real installation neither switches it to demo mode nor lets
// `demo --remove` delete it: the marker must name the installation in the directory.
func TestForeignDemoMarkerIsRefused(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	inst, err := bootstrap.Run(t.Context(), bootstrap.Options{DataDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if err := inst.Close(); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "ANOTHERINSTALLATION"} {
		if err := writeDemo(dir, demoInfo{Version: 1, SeededAt: demoEpoch, Login: demoLogin, Installation: id}); err != nil {
			t.Fatal(err)
		}
		err := run(t.Context(), []string{"serve", "--addr", "127.0.0.1:0", "--data-dir", dir}, io.Discard, io.Discard, nil)
		if !errors.Is(err, errDemoMarkerForeign) {
			t.Errorf("serve with a foreign marker (%q) = %v, want errDemoMarkerForeign", id, err)
		}
		err = run(t.Context(), []string{"demo", "--remove", "--data-dir", dir}, io.Discard, io.Discard, nil)
		if !errors.Is(err, errNotDemoDir) {
			t.Errorf("demo --remove with a foreign marker (%q) = %v, want errNotDemoDir", id, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "db")); err != nil {
			t.Fatalf("the installation was touched: %v", err)
		}
	}
}

// Review finding (KIN-154): the demo Owner's password is public, so the demo never listens beyond this machine.
func TestDemoListensOnLoopbackOnly(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "demo")
	err := run(t.Context(), []string{"demo", "--addr", "0.0.0.0:0", "--data-dir", dir}, io.Discard, io.Discard, nil)
	if !errors.Is(err, errDemoNotLoopback) {
		t.Fatalf("demo on 0.0.0.0 = %v, want errDemoNotLoopback", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refused demo seeded anyway: %v", err)
	}
	for addr, want := range map[string]bool{"127.0.0.1:8254": true, "[::1]:80": true, "localhost:1": true, ":8080": false, "10.0.0.5:80": false} {
		if loopback(addr) != want {
			t.Errorf("loopback(%q) = %v, want %v", addr, !want, want)
		}
	}
}

// AC (KIN-197): demo mode comes from the data directory, so `serve` on a demo directory is as loopback-only as
// `demo`: a non-loopback or wildcard address, a public URL or trusted proxies are refused before anything listens.
func TestServeOnADemoDirListensOnLoopbackOnly(t *testing.T) {
	t.Parallel()
	dir := seededDemo(t)
	for _, args := range [][]string{
		{"--addr", "0.0.0.0:0"},
		{"--addr", ":0"},
		{"--addr", "[::]:0"},
		{"--addr", "192.0.2.1:0"},
		{"--addr", "127.0.0.1:0", "--public-url", "https://demo.example.com"},
		{"--addr", "127.0.0.1:0", "--trusted-proxies", "127.0.0.1/32"},
	} {
		var stderr strings.Builder
		// A refused serve returns at once; the deadline only ends a serve that (wrongly) listens.
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		err := run(ctx, append([]string{"serve", "--data-dir", dir}, args...), io.Discard, &stderr, nil)
		cancel()
		if !errors.Is(err, errDemoNotLoopback) {
			t.Errorf("serve %v on a demo directory = %v, want errDemoNotLoopback", args, err)
		} else if !strings.Contains(err.Error(), "loopback") {
			t.Errorf("serve %v: the error %q does not name the loopback rule", args, err)
		}
	}
	for addr, want := range map[string]bool{"[::]:80": false, "0.0.0.0:80": false, "localhost:0": true, "127.0.0.2:1": true} {
		if loopback(addr) != want {
			t.Errorf("loopback(%q) = %v, want %v", addr, !want, want)
		}
	}
}

// KIN-197: a listener the operating system put on another address (localhost resolved elsewhere) is refused too.
func TestDemoListenerMustBeLoopback(t *testing.T) {
	t.Parallel()
	for addr, ok := range map[string]bool{"127.0.0.1:8080": true, "[::1]:8080": true, "0.0.0.0:8080": false,
		"[::]:8080": false, "10.0.0.5:8080": false} {
		tcp, err := net.ResolveTCPAddr("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkDemoListener(&demoInfo{}, tcp); (err == nil) != ok {
			t.Errorf("checkDemoListener(%s) = %v, want ok %v", addr, err, ok)
		}
		if err := checkDemoListener(nil, tcp); err != nil {
			t.Errorf("checkDemoListener without demo (%s) = %v, want nil", addr, err)
		}
	}
}

// KIN-155: the demo's Overview dashboard reads as of the seed's "now", not the wall clock: the 7- and 30-day windows
// cover the seeded month on any day the demo is shown (and screenshots of it stay the same).
func TestDemoOverviewReadsAsOfTheSeed(t *testing.T) {
	t.Parallel()
	dir := seededDemo(t)
	base, stop := startServe(t, dir)
	defer stop()
	s := newHTTPSession(t, base)
	s.must(200, "POST", "/api/auth/login", `{"login":"`+demoLogin+`","password":"`+demoPassword+`"}`)
	_, body := s.do("GET", "/api/overview?period=7d", "")
	var o struct {
		To             time.Time `json:"to"`
		TasksCompleted struct {
			Current int `json:"current"`
		} `json:"tasksCompleted"`
	}
	if err := json.Unmarshal([]byte(body), &o); err != nil {
		t.Fatalf("overview %s: %v", body, err)
	}
	if !o.To.Equal(demoEpoch) {
		t.Errorf("overview window ends %v, want the seed's now %v", o.To, demoEpoch)
	}
	if o.TasksCompleted.Current == 0 {
		t.Errorf("no tasks completed in the seed's last 7 days: %.300s", body)
	}
}

// AC (KIN-143): the demo shows CLI limits — the seed stores usage snapshots of the runners (the offline one's are
// old, so they read as stale), and the served demo keeps the online runners' snapshots fresh with resets ahead.
func TestDemoSeedReportsCLIUsage(t *testing.T) {
	t.Parallel()
	dir := seededDemo(t)
	d, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "db", "platform.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	got := queryText(t, d, "SELECT r.hostname, u.cli FROM runner_cli_usage u JOIN runners r ON r.id = u.runner_id ORDER BY 1, 2")
	d.Close()
	for _, want := range []string{"anna-macbook claude", "anna-macbook codex", "build-01 claude", "build-01 codex", "win-ws-07 claude"} {
		if !strings.Contains(got, want) {
			t.Errorf("seeded usage = %q, want %q", got, want)
		}
	}

	base, stop := startServe(t, dir)
	defer stop()
	s := newHTTPSession(t, base)
	s.must(200, "POST", "/api/auth/login", `{"login":"`+demoLogin+`","password":"`+demoPassword+`"}`)
	_, body := s.do("GET", "/api/runners", "")
	var list []struct {
		ID       string `json:"id"`
		Hostname string `json:"hostname"`
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatalf("runners %s: %v", body, err)
	}
	ids := map[string]string{}
	for _, r := range list {
		ids[r.Hostname] = r.ID
	}
	type usage struct {
		Snapshots []struct {
			CLI     string `json:"cli"`
			Stale   bool   `json:"stale"`
			Windows []struct {
				Kind        string   `json:"kind"`
				UsedPercent *float64 `json:"usedPercent"`
				State       string   `json:"state"`
			} `json:"windows"`
		} `json:"snapshots"`
	}
	read := func(host string) usage {
		code, out := s.do("GET", "/api/runners/"+ids[host]+"/usage", "")
		var u usage
		if code != 200 || json.Unmarshal([]byte(out), &u) != nil {
			t.Fatalf("usage of %s = %d %.300s", host, code, out)
		}
		return u
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		u := read("build-01")
		fresh := len(u.Snapshots) == 2
		for _, sn := range u.Snapshots {
			fresh = fresh && !sn.Stale && len(sn.Windows) > 0 && sn.Windows[0].State != "reset"
		}
		if fresh {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("build-01 usage never became fresh: %+v", u)
		}
		time.Sleep(100 * time.Millisecond) // polling the served process, bounded by the deadline
	}
	// Each online runner reports its own profile (the served demo pairs runner ids and hosts by order).
	for host, want := range map[string]float64{"build-01": 42, "anna-macbook": 86} {
		var got *float64
		for _, sn := range read(host).Snapshots {
			if sn.CLI == "claude" && len(sn.Windows) > 0 && sn.Windows[0].Kind == "five_hour" {
				got = sn.Windows[0].UsedPercent
			}
		}
		if got == nil || *got != want {
			t.Errorf("%s claude five_hour = %v, want %v", host, got, want)
		}
	}
	if u := read("win-ws-07"); len(u.Snapshots) != 1 || !u.Snapshots[0].Stale {
		t.Errorf("offline runner usage = %+v, want one stale snapshot", u)
	}
}

// AC (KIN-179): the served demo reads consistently. The online runners' disks are fresh (the storage card does not
// call them stale), the alert list names its runners and tasks instead of showing raw IDs, and no two recent activity
// entries look alike (an L2 plan asks for two approvals at once: each entry says which).
func TestDemoReadsConsistently(t *testing.T) {
	t.Parallel()
	dir := seededDemo(t)
	base, stop := startServe(t, dir)
	defer stop()
	s := newHTTPSession(t, base)
	s.must(200, "POST", "/api/auth/login", `{"login":"`+demoLogin+`","password":"`+demoPassword+`"}`)

	type storage struct {
		Machines []struct {
			Name         string `json:"name"`
			Availability string `json:"availability"`
			Volumes      []struct {
				Role  string `json:"role"`
				Stale bool   `json:"stale"`
			} `json:"volumes"`
		} `json:"machines"`
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		_, body := s.do("GET", "/api/storage/overview", "")
		var o storage
		if err := json.Unmarshal([]byte(body), &o); err != nil {
			t.Fatalf("storage %s: %v", body, err)
		}
		var stale []string
		for _, m := range o.Machines {
			for _, v := range m.Volumes {
				if m.Availability == "online" && v.Stale {
					stale = append(stale, m.Name+"/"+v.Role)
				}
			}
		}
		if len(stale) == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("online machines with stale disks: %v", stale)
		}
		time.Sleep(100 * time.Millisecond) // polling the served process, bounded by the deadline
	}

	_, body := s.do("GET", "/api/alerts", "")
	var alerts []struct {
		Kind    string            `json:"kind"`
		Subject string            `json:"subject"`
		Names   map[string]string `json:"names"`
	}
	if err := json.Unmarshal([]byte(body), &alerts); err != nil {
		t.Fatalf("alerts %s: %v", body, err)
	}
	named := map[string]bool{}
	for _, a := range alerts {
		named[a.Kind] = len(a.Names) > 0
	}
	for _, kind := range []string{"runner_unreachable", "storage_level", "task_blocked"} {
		if !named[kind] {
			t.Errorf("%s alert without names: %.600s", kind, body)
		}
	}

	_, body = s.do("GET", "/api/overview?period=7d", "")
	var o struct {
		Activity []struct {
			Kind   string `json:"kind"`
			TaskID string `json:"taskId"`
			Scope  string `json:"scope"`
			At     string `json:"at"`
		} `json:"activity"`
	}
	if err := json.Unmarshal([]byte(body), &o); err != nil {
		t.Fatalf("overview %s: %v", body, err)
	}
	seen := map[string]bool{}
	for _, a := range o.Activity {
		k := a.Kind + "|" + a.TaskID + "|" + a.Scope + "|" + a.At
		if seen[k] {
			t.Errorf("activity entry %q appears twice", k)
		}
		seen[k] = true
	}
}

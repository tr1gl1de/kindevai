//go:build unix

package sdkinstall

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/adapters/official"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/app"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/sdktest"
)

var linux = domain.Platform{OS: "linux", Arch: "amd64"}

func goRel(patch int) domain.Release {
	return domain.Release{SDK: domain.SDKGo, Version: protocol.Version{Major: 1, Minor: 27, Patch: patch}, Platform: linux}
}

func nodeRel(major, minor, patch int) domain.Release {
	return domain.Release{SDK: domain.SDKNode, Version: protocol.Version{Major: major, Minor: minor, Patch: patch}, Platform: linux}
}

// env is a runner with a data directory and the official sources played by a test server.
type env struct {
	t       *testing.T
	src     *sdktest.Source
	dataDir string
	cfg     Config
	inst    *app.Installer

	mu  sync.Mutex
	now time.Time
	// hosts are the hosts the client pins; nil: the test server's.
	hosts map[string][]string
}

func newEnv(t *testing.T, change ...func(*Config)) *env {
	t.Helper()
	e := &env{t: t, src: sdktest.NewSource(t), dataDir: filepath.Join(t.TempDir(), "data"), now: time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)}
	if err := os.Mkdir(e.dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Dir(e.dataDir).Destroy() }) // releases are read-only
	e.cfg = Config{
		DataDir: e.dataDir, Enabled: true, Platform: linux, Logger: slog.New(slog.DiscardHandler),
		Profile: func() (protocol.NetworkProfile, error) { return protocol.NetworkProfile{Enforcement: "off"}, nil },
		Now:     e.clock,
		source:  e.client,
		euid:    func() int { return 1000 },
		free:    func(string) (uint64, error) { return 8 << 30, nil },
	}
	for _, c := range change {
		c(&e.cfg)
	}
	e.inst = New(e.cfg)
	return e
}

func (e *env) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.now = e.now.Add(d)
}

// client is the official client, for which the test server is the official source.
func (e *env) client(protocol.NetworkProfile) (app.Source, error) {
	c, err := official.NewWith(e.src.Srv.Client().Transport)
	if err != nil {
		return nil, err
	}
	c.GoBase, c.NodeBase = e.src.GoBase(), e.src.NodeBase()
	c.Keys = openpgp.EntityList{e.src.Key}
	c.Pause = time.Millisecond
	if e.hosts == nil {
		c.Hosts = map[string][]string{domain.SDKGo: {e.src.Host()}, domain.SDKNode: {e.src.Host()}}
	} else {
		c.Hosts = e.hosts
	}
	return c, nil
}

// worktree is an attempt's worktree with the given files.
func worktree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func (e *env) ensure(sdk, task string, files map[string]string) (app.Use, error) {
	e.t.Helper()
	return e.inst.Ensure(e.t.Context(), app.Request{SDK: sdk, Task: task, Dir: worktree(e.t, files)}, nil)
}

func (e *env) journal() []domain.Entry {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.dataDir, JournalName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		e.t.Fatal(err)
	}
	var out []domain.Entry
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		var en domain.Entry
		if err := json.Unmarshal(sc.Bytes(), &en); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, en)
	}
	return out
}

// installed lists the versions of sdk in the SDK directory, newest first.
func (e *env) installed(sdk string) []string {
	var out []string
	for _, in := range Dir(e.dataDir).Installed(sdk, linux) {
		out = append(out, in.Release.Version.String())
	}
	return out
}

// untouched checks that a failed install left nothing: no release, no staging directory, no journal entry.
func (e *env) untouched() {
	e.t.Helper()
	ents, err := os.ReadDir(domain.Dir(e.dataDir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		e.t.Fatal(err)
	}
	for _, en := range ents {
		if !strings.HasPrefix(en.Name(), ".lock-") { // of an install that still runs
			e.t.Errorf("left in the SDK directory: %s", en.Name())
		}
	}
	if j := e.journal(); len(j) != 0 {
		e.t.Errorf("journal: %+v", j)
	}
	if got := e.inst.Tools(); len(got) != 0 {
		e.t.Errorf("tools: %+v", got)
	}
}

func failed(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || domain.CodeOf(err) != code {
		t.Fatalf("got %v, want a failure with the code %s", err, code)
	}
}

// A step that needs Go on a machine without it: the runner installs the version the checkout asks for into its
// data directory, without root, hands out its bin directory and records what it did. The next task reuses it
// without a download.
func TestInstallsTheSDKTheCheckoutAsksForAndReusesIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	archive := e.src.Add(t, goRel(4), true)
	e.src.Add(t, goRel(5), true)
	if got := e.inst.Installable(); !slices.Equal(got, []string{"go", "node", "npm"}) {
		t.Fatalf("installable: %v", got)
	}

	var phases []string
	use, err := e.inst.Ensure(t.Context(), app.Request{SDK: "go", Task: "TASK1/attempt-1", Dir: worktree(t, map[string]string{"go.mod": "module x\n\ngo 1.21\n\ntoolchain go1.27.4\n"})},
		func(phase string, _ int, _ protocol.Version) {
			if len(phases) == 0 || phases[len(phases)-1] != phase {
				phases = append(phases, phase)
			}
		})
	if err != nil {
		t.Fatal(err)
	}
	defer use.Done()
	if use.Reused || use.Installed.Release != goRel(4) || use.Source != "go.dev" || use.Installed.SHA256 != sdktest.Sum(archive) {
		t.Fatalf("use: %+v", use)
	}
	if want := []string{app.PhasePreparing, app.PhaseDownloading, app.PhaseUnpacking, app.PhaseChecking}; !slices.Equal(phases, want) {
		t.Errorf("phases: %v", phases)
	}
	// The SDK is in the data directory, private to the runner's user, and runs from the PATH entry handed out.
	if want := filepath.Join(e.dataDir, "sdks", "go", "1.27.4", "bin"); use.BinDir != want {
		t.Fatalf("bin directory %s, want %s", use.BinDir, want)
	}
	if st, err := os.Stat(filepath.Join(e.dataDir, "sdks")); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("the SDK directory: %v, %v", st.Mode(), err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "version")
	cmd.Env = []string{"PATH=" + use.BinDir + ":/usr/bin:/bin"}
	cmd.Path = filepath.Join(use.BinDir, "go")
	if out, err := cmd.Output(); err != nil || !strings.Contains(string(out), "go1.27.4") {
		t.Fatalf("go version: %q, %v", out, err)
	}
	if len(use.Tools) != 1 || use.Tools[0] != (app.Tool{Name: "go", Version: "1.27.4", Path: filepath.Join(use.BinDir, "go")}) {
		t.Fatalf("tools: %+v", use.Tools)
	}
	if got := e.inst.Tools(); !slices.Equal(got, use.Tools) {
		t.Fatalf("installed tools: %+v", got)
	}

	// Another task with the same version: no request at all.
	before := e.src.Requests()
	again, err := e.ensure("go", "TASK2/attempt-1", map[string]string{".go-version": "1.27.4\n"})
	if err != nil {
		t.Fatal(err)
	}
	defer again.Done()
	if !again.Reused || again.Installed.Release != goRel(4) || again.BinDir != use.BinDir || again.Installed.SHA256 != use.Installed.SHA256 {
		t.Fatalf("second use: %+v", again)
	}
	if e.src.Requests() != before || e.src.Hits(e.src.ArchivePath(goRel(4))) != 1 {
		t.Fatalf("the reuse asked the source: %d requests, %d downloads", e.src.Requests()-before, e.src.Hits(e.src.ArchivePath(goRel(4))))
	}

	// The journal says what, which version, from where, with which checksum and for which task.
	j := e.journal()
	if len(j) != 2 {
		t.Fatalf("journal: %+v", j)
	}
	first := domain.Entry{At: e.clock(), SDK: "go", Tools: []string{"go"}, Version: "1.27.4", Source: "go.dev",
		File: "go1.27.4.linux-amd64.tar.gz", SHA256: sdktest.Sum(archive), Task: "TASK1/attempt-1"}
	second := first
	second.Task, second.Reused = "TASK2/attempt-1", true
	for n, want := range []domain.Entry{first, second} {
		if got := j[n]; !got.At.Equal(want.At) || got.SDK != want.SDK || !slices.Equal(got.Tools, want.Tools) || got.Version != want.Version ||
			got.Source != want.Source || got.File != want.File || got.SHA256 != want.SHA256 || got.Task != want.Task || got.Reused != want.Reused {
			t.Errorf("journal entry %d:\n got %+v\nwant %+v", n, got, want)
		}
	}
}

func TestNodeBringsNpm(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.src.Add(t, nodeRel(22, 11, 0), true)
	e.src.Add(t, nodeRel(26, 15, 1), true)
	e.src.Add(t, nodeRel(27, 1, 0), false)
	use, err := e.ensure("node", "TASK1", map[string]string{"package.json": `{"engines":{"node":">=20 <23"}}`})
	if err != nil {
		t.Fatal(err)
	}
	defer use.Done()
	if use.Installed.Release != nodeRel(22, 11, 0) || use.Source != "nodejs.org" || use.Reused {
		t.Fatalf("use: %+v", use)
	}
	want := []app.Tool{{Name: "node", Version: "22.11.0", Path: filepath.Join(use.BinDir, "node")}, {Name: "npm", Version: "22.11.0", Path: filepath.Join(use.BinDir, "npm")}}
	if !slices.Equal(use.Tools, want) {
		t.Fatalf("tools: %+v", use.Tools)
	}
	if target, err := os.Readlink(filepath.Join(use.BinDir, "npm")); err != nil || target != "../lib/node_modules/npm/bin/npm-cli.js" {
		t.Fatalf("npm: %q, %v", target, err)
	}
	// Without a version file: the newest long-term support release.
	def, err := e.ensure("node", "TASK2", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer def.Done()
	// 22.11.0 is installed and fits "any version": it is reused rather than a newer one downloaded.
	if !def.Reused || def.Installed.Release != nodeRel(22, 11, 0) {
		t.Fatalf("default use: %+v", def)
	}
}

func TestTheDefaultVersionIsTheNewestStableOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.src.Add(t, nodeRel(22, 11, 0), true)
	e.src.Add(t, nodeRel(26, 15, 1), true)
	e.src.Add(t, nodeRel(27, 1, 0), false)
	e.src.Add(t, goRel(4), true)
	e.src.Add(t, goRel(5), true)
	e.src.Add(t, domain.Release{SDK: domain.SDKGo, Version: protocol.Version{Major: 1, Minor: 28}, Platform: linux}, false)
	for sdk, want := range map[string]domain.Release{"node": nodeRel(26, 15, 1), "go": goRel(5)} {
		use, err := e.ensure(sdk, "TASK1", nil)
		if err != nil || use.Installed.Release != want {
			t.Fatalf("%s: %+v, %v", sdk, use.Installed.Release, err)
		}
		use.Done()
	}
}

// Requests for one version at the same time make one download.
func TestParallelRequestsShareOneDownload(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.src.Add(t, nodeRel(26, 15, 1), true)
	const n = 8
	uses := make([]app.Use, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for k := range n {
		wg.Go(func() {
			uses[k], errs[k] = e.inst.Ensure(t.Context(), app.Request{SDK: "node", Task: "TASK" + string(rune('A'+k)), Dir: worktree(t, map[string]string{".nvmrc": "v26.15.1\n"})}, nil)
		})
	}
	wg.Wait()
	fresh := 0
	for k := range n {
		if errs[k] != nil {
			t.Fatalf("request %d: %v", k, errs[k])
		}
		if uses[k].Installed.Release != nodeRel(26, 15, 1) || uses[k].BinDir == "" {
			t.Fatalf("request %d: %+v", k, uses[k])
		}
		if !uses[k].Reused {
			fresh++
		}
		uses[k].Done()
	}
	if got := e.src.Hits(e.src.ArchivePath(nodeRel(26, 15, 1))); got != 1 || fresh != 1 {
		t.Fatalf("%d downloads, %d requests say they installed; want one of each", got, fresh)
	}
	if j := e.journal(); len(j) != n {
		t.Fatalf("%d journal entries, want %d", len(j), n)
	}
}

// Old versions go when a new one is installed; the one an attempt still runs with stays.
func TestOldVersionsAreRemovedExceptTheOnesInUse(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for patch := range 6 {
		e.src.Add(t, goRel(patch), true)
	}
	mod := func(patch int) map[string]string {
		return map[string]string{"go.mod": "module x\ngo 1.21\ntoolchain go1.27." + string(rune('0'+patch)) + "\n"}
	}
	long, err := e.ensure("go", "LONG", mod(0)) // an attempt that runs through all of this
	if err != nil {
		t.Fatal(err)
	}
	for patch := 1; patch <= 4; patch++ {
		e.advance(48 * time.Hour)
		use, err := e.ensure("go", "TASK", mod(patch))
		if err != nil {
			t.Fatal(err)
		}
		use.Done()
	}
	// 1.27.1 was used eight days ago and three newer ones exist: it is gone. 1.27.0 is older still, but in use.
	if got := e.installed("go"); !slices.Equal(got, []string{"1.27.4", "1.27.3", "1.27.2", "1.27.0"}) {
		t.Fatalf("installed: %v", got)
	}
	if _, err := os.Stat(filepath.Join(long.BinDir, "go")); err != nil {
		t.Fatalf("the SDK of the running attempt: %v", err)
	}
	// Once the attempt ended, the next install removes it too.
	long.Done()
	long.Done() // twice is fine
	e.advance(48 * time.Hour)
	use, err := e.ensure("go", "TASK", mod(5))
	if err != nil {
		t.Fatal(err)
	}
	use.Done()
	if got := e.installed("go"); !slices.Equal(got, []string{"1.27.5", "1.27.4", "1.27.3"}) {
		t.Fatalf("installed: %v", got)
	}
	// Versions used within a day are kept whatever their number.
	e2 := newEnv(t)
	for patch := range 5 {
		e2.src.Add(t, goRel(patch), true)
		use, err := e2.ensure("go", "TASK", mod(patch))
		if err != nil {
			t.Fatal(err)
		}
		use.Done()
		e2.advance(time.Hour)
	}
	if got := e2.installed("go"); len(got) != 5 {
		t.Fatalf("installed: %v", got)
	}
}

// A source outside the pinned list is refused and nothing is downloaded or installed.
func TestASourceOutsideTheListIsRefused(t *testing.T) {
	t.Parallel()
	for _, sdk := range []string{"go", "node"} {
		// The client pins the real official hosts; its addresses lead to another host (the test server).
		e := newEnv(t)
		e.hosts = map[string][]string{domain.SDKGo: {"go.dev", "dl.google.com"}, domain.SDKNode: {"nodejs.org"}}
		e.src.Add(t, goRel(5), true)
		e.src.Add(t, nodeRel(26, 15, 1), true)
		_, err := e.ensure(sdk, "TASK1", nil)
		failed(t, err, domain.ErrSource)
		if e.src.Requests() != 0 {
			t.Fatalf("%s: the other host got %d requests", sdk, e.src.Requests())
		}
		e.untouched()
	}
	// The official host redirects the archive elsewhere.
	e := newEnv(t)
	e.src.Add(t, goRel(5), true)
	e.src.Handle("/dl/"+goRel(5).File(), func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://downloads.example.invalid/go.tar.gz", http.StatusFound)
	})
	_, err := e.ensure("go", "TASK1", nil)
	failed(t, err, domain.ErrSource)
	e.untouched()
}

// A checksum or signature that does not match fails with "verification" and leaves the directory as it was.
func TestAMismatchLeavesTheDirectoryUntouched(t *testing.T) {
	t.Parallel()
	other := sdktest.Tar(t, []sdktest.Entry{{Name: "go/bin/go", Body: sdktest.Script("go version go1.27.5 linux/amd64"), Mode: 0o755}})
	for _, c := range []struct {
		name  string
		sdk   string
		spoil func(e *env)
	}{
		{"Go's archive is not the indexed one", "go", func(e *env) { e.src.Set(e.src.ArchivePath(goRel(5)), other) }},
		{"Node's archive is not the signed one", "node", func(e *env) { e.src.Set(e.src.ArchivePath(nodeRel(26, 15, 1)), other) }},
		{"Node's checksums are not signed by a release key", "node", func(e *env) {
			rel := nodeRel(26, 15, 1)
			e.src.Set(e.src.ArchivePath(rel), other)
			sums := []byte(sdktest.Sum(other) + "  " + rel.File() + "\n")
			e.src.Set(e.src.SumsPath(rel), sums)
			e.src.Set(e.src.SumsPath(rel)+".sig", sdktest.Sign(e.t, sdktest.NewKey(e.t, 0), sums))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.src.Add(t, goRel(5), true)
			e.src.Add(t, nodeRel(26, 15, 1), true)
			c.spoil(e)
			use, err := e.ensure(c.sdk, "TASK1", nil)
			failed(t, err, domain.ErrVerification)
			if use.BinDir != "" || use.Done != nil {
				t.Fatalf("a failed install handed out %+v", use)
			}
			e.untouched()
			// The version that was to be installed is known for the report.
			if use.Installed.Release.Version == (protocol.Version{}) {
				t.Error("the failure does not name the version")
			}
		})
	}
	// An archive with a link out of the directory, though its checksum is the published one.
	e := newEnv(t)
	e.src.AddArchive(t, goRel(5), true, sdktest.Tar(t, append(sdktest.Entries(goRel(5)), sdktest.Entry{Name: "go/bin/sh", Type: '2', Link: "/bin/sh"})))
	_, err := e.ensure("go", "TASK1", nil)
	failed(t, err, domain.ErrPackage)
	e.untouched()
}

// The checkout picks a version and nothing else: a URL or a command in its files is not used for anything, and a
// version outside the range is refused before the source is asked.
func TestTheCheckoutCannotNameASourceOrACommand(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.src.Add(t, nodeRel(26, 15, 1), true)
	e.src.Add(t, goRel(5), true)
	marker := filepath.Join(t.TempDir(), "ran")
	use, err := e.ensure("node", "TASK1", map[string]string{
		".nvmrc":        "https://evil.example.invalid/node-v26.15.1-linux-x64.tar.gz\n",
		".node-version": "$(touch " + marker + ")\n",
		"package.json":  `{"engines":{"node":"26.15.1; touch ` + marker + `"},"config":{"node_mirror":"https://evil.example.invalid/dist/"}}`,
		".npmrc":        "registry=https://evil.example.invalid/\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	use.Done()
	if use.Installed.Release != nodeRel(26, 15, 1) || use.Source != "nodejs.org" || !strings.HasPrefix(use.BinDir, e.dataDir) {
		t.Fatalf("use: %+v", use)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("a command of the checkout ran")
	}
	// Outside the range: refused without a request.
	before := e.src.Requests()
	for sdk, files := range map[string]map[string]string{
		"go":   {"go.mod": "module x\ngo 2.0.0\n"},
		"node": {".nvmrc": "18.20.8\n"},
	} {
		use, err := e.ensure(sdk, "TASK2", files)
		failed(t, err, domain.ErrVersion)
		if use.Done != nil {
			t.Fatalf("%s: handed out %+v", sdk, use)
		}
	}
	if e.src.Requests() != before {
		t.Fatalf("the source got %d requests for versions outside the range", e.src.Requests()-before)
	}
	// Inside the range but never published: refused after the index, without a download.
	_, err = e.ensure("go", "TASK3", map[string]string{"go.mod": "module x\ngo 1.27.99\n"})
	failed(t, err, domain.ErrVersion)
	if got := e.installed("go"); len(got) != 0 {
		t.Fatalf("installed: %v", got)
	}
}

// The operator's switch, root and the project's setting turn installing off; what is installed is still used.
func TestSwitchesTurnInstallingOff(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name      string
		change    func(*Config)
		forbidden bool
		off       bool // the runner itself installs nothing
	}{
		{"--sdk-install=off", func(c *Config) { c.Enabled = false }, false, true},
		{"the runner runs as root", func(c *Config) { c.euid = func() int { return 0 } }, false, true},
		{"the project's setting", func(*Config) {}, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t, c.change)
			e.src.Add(t, goRel(5), true)
			if got := e.inst.Installable(); (len(got) == 0) != c.off {
				t.Fatalf("installable: %v", got)
			}
			req := app.Request{SDK: "go", Task: "TASK1", Dir: worktree(t, nil), Forbidden: c.forbidden}
			_, err := e.inst.Ensure(t.Context(), req, nil)
			failed(t, err, domain.ErrDisabled)
			if e.src.Requests() != 0 {
				t.Fatalf("the source got %d requests", e.src.Requests())
			}
			e.untouched()

			// A runner that had installing on left Go in the same data directory: it is used, nothing is downloaded.
			on := newEnv(t)
			on.src.Add(t, goRel(5), true)
			use, err := on.ensure("go", "TASK0", nil)
			if err != nil {
				t.Fatal(err)
			}
			use.Done()
			cfg := on.cfg
			c.change(&cfg)
			off := New(cfg)
			before := on.src.Requests()
			on.advance(2 * domain.RefreshAfter) // even when a newer version would be looked for
			reuse, err := off.Ensure(t.Context(), req, nil)
			if err != nil || !reuse.Reused || reuse.Installed.Release != goRel(5) || on.src.Requests() != before {
				t.Fatalf("reuse while off: %+v, %v", reuse, err)
			}
			reuse.Done()
		})
	}
}

func TestAMachineWithoutAnOfficialBuild(t *testing.T) {
	t.Parallel()
	e := newEnv(t, func(c *Config) { c.Platform = domain.Platform{OS: "freebsd", Arch: "amd64"} })
	if got := e.inst.Installable(); len(got) != 0 {
		t.Fatalf("installable: %v", got)
	}
	_, err := e.ensure("go", "TASK1", nil)
	failed(t, err, domain.ErrPlatform)
	_, err = e.ensure("python3", "TASK1", nil)
	failed(t, err, domain.ErrPlatform)
	// Node has no musl build for arm64, Go runs there.
	alpine := newEnv(t, func(c *Config) { c.Platform = domain.Platform{OS: "linux", Arch: "arm64", Musl: true} })
	if got := alpine.inst.Installable(); !slices.Equal(got, []string{"go"}) {
		t.Fatalf("installable on Alpine arm64: %v", got)
	}
}

// The download goes through the runner's network profile: a strict profile without a proxy, or one that cannot be
// read, fails with "network_profile" before anything is asked.
func TestTheNetworkProfileIsApplied(t *testing.T) {
	t.Parallel()
	for name, profile := range map[string]func() (protocol.NetworkProfile, error){
		"strict without a proxy": func() (protocol.NetworkProfile, error) { return protocol.NetworkProfile{Enforcement: "strict"}, nil },
		"unreadable":             func() (protocol.NetworkProfile, error) { return protocol.NetworkProfile{}, errors.New("broken config") },
	} {
		e := newEnv(t, func(c *Config) { c.Profile, c.source = profile, nil }) // the real official client
		e.src.Add(t, goRel(5), true)
		_, err := e.ensure("go", "TASK1", nil)
		failed(t, err, domain.ErrNetworkProfile)
		if e.src.Requests() != 0 {
			t.Fatalf("%s: the source got %d requests", name, e.src.Requests())
		}
		e.untouched()
	}
	// The profile is read at every install: its proxy reaches the source's client.
	var got []*protocol.NetworkProxy
	proxy := &protocol.NetworkProxy{Scheme: "http", Host: "proxy.internal", Port: 3128}
	e := newEnv(t)
	e.cfg.Profile = func() (protocol.NetworkProfile, error) {
		return protocol.NetworkProfile{Enforcement: "strict", Proxy: proxy}, nil
	}
	e.cfg.source = func(p protocol.NetworkProfile) (app.Source, error) {
		got = append(got, p.Proxy)
		return e.client(p)
	}
	e.inst = New(e.cfg)
	e.src.Add(t, goRel(5), true)
	use, err := e.ensure("go", "TASK1", nil)
	if err != nil || len(got) != 1 || got[0] != proxy {
		t.Fatalf("profile proxies seen: %v, %v", got, err)
	}
	use.Done()
}

// Without a fixed version the installed one answers for a month; then the index is asked, and a source that is
// down does not stop a task that has an SDK.
func TestANewerDefaultIsLookedForAfterAMonth(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.src.Add(t, goRel(4), true)
	first, err := e.ensure("go", "TASK1", nil)
	if err != nil || first.Installed.Release != goRel(4) {
		t.Fatalf("%+v, %v", first, err)
	}
	first.Done()
	e.src.Add(t, goRel(5), true)
	e.advance(domain.RefreshAfter - time.Hour)
	before := e.src.Requests()
	use, err := e.ensure("go", "TASK2", nil)
	if err != nil || !use.Reused || use.Installed.Release != goRel(4) || e.src.Requests() != before {
		t.Fatalf("within the month: %+v, %v", use, err)
	}
	use.Done()

	e.advance(2 * time.Hour)
	e.src.Handle("/dl/", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "down", http.StatusBadGateway) })
	use, err = e.ensure("go", "TASK3", nil)
	if err != nil || !use.Reused || use.Installed.Release != goRel(4) {
		t.Fatalf("source down: %+v, %v", use, err)
	}
	use.Done()

	e.src.Handle("/dl/", nil)
	use, err = e.ensure("go", "TASK4", nil)
	if err != nil || use.Reused || use.Installed.Release != goRel(5) {
		t.Fatalf("after the month: %+v, %v", use, err)
	}
	use.Done()

	// Another month later the index has nothing newer: it is asked once, not by every task from then on. A go.mod's
	// go line is a lower bound, which the installed Go answers too.
	e.advance(domain.RefreshAfter + time.Hour)
	before = e.src.Requests()
	for n, files := range []map[string]string{nil, {"go.mod": "module x\ngo 1.21.0\n"}, nil} {
		use, err = e.ensure("go", "TASK5", files)
		if err != nil || !use.Reused || use.Installed.Release != goRel(5) {
			t.Fatalf("nothing newer, request %d: %+v, %v", n, use, err)
		}
		use.Done()
		e.advance(time.Hour)
	}
	if got := e.src.Hits("/dl/"); e.src.Requests()-before != 1 || got == 0 {
		t.Fatalf("the source got %d requests for three tasks, want one for the index", e.src.Requests()-before)
	}
}

// A stopped attempt fails with "interrupted" and leaves nothing; an attempt that waited for its install runs it
// itself.
func TestAStoppedInstall(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rel := goRel(5)
	archive := e.src.Add(t, rel, true)
	started := make(chan struct{})
	var once sync.Once
	e.src.Handle(e.src.ArchivePath(rel), func(w http.ResponseWriter, r *http.Request) {
		first := false
		once.Do(func() { first = true; close(started) })
		if !first {
			_, _ = w.Write(archive)
			return
		}
		w.Header().Set("Content-Length", "1000000")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "partial")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(t.Context())
	firstErr := make(chan error, 1)
	go func() {
		_, err := e.inst.Ensure(ctx, app.Request{SDK: "go", Task: "STOPPED", Dir: worktree(t, nil)}, nil)
		firstErr <- err
	}()
	<-started
	second := make(chan error, 1)
	var use app.Use
	go func() {
		var err error
		use, err = e.inst.Ensure(t.Context(), app.Request{SDK: "go", Task: "WAITING", Dir: worktree(t, nil)}, nil)
		second <- err
	}()
	cancel()
	failed(t, <-firstErr, domain.ErrInterrupted)
	if err := <-second; err != nil || use.Installed.Release != rel || use.Reused {
		t.Fatalf("the waiting attempt: %+v, %v", use, err)
	}
	use.Done()
	if j := e.journal(); len(j) != 1 || j[0].Task != "WAITING" {
		t.Fatalf("journal: %+v", j)
	}
}

type brokenJournal struct{}

func (brokenJournal) Record(domain.Entry) error { return errors.New("disk full") }

// An SDK whose use cannot be recorded is not handed out.
func TestNoUseWithoutAJournalEntry(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.src.Add(t, goRel(5), true)
	e.inst.Journal = brokenJournal{}
	use, err := e.ensure("go", "TASK1", nil)
	failed(t, err, domain.ErrDirectory)
	if use.Done != nil || use.BinDir != "" {
		t.Fatalf("handed out %+v", use)
	}
}

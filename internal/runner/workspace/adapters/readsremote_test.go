package adapters_test

import (
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/fsstore"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/gitcli"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
)

// TestMain doubles as git's credential helper.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == gitcli.HelperCommand {
		os.Exit(gitcli.HelperMain(os.Args[2:], os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

// fakeGitHub serves repositories over smart HTTP and lets a token read only its own one.
type fakeGitHub struct {
	url, remotes, work string
	requests           atomic.Int64 // answered with data
	sent               atomic.Int64 // bytes
	latency            time.Duration
	bytesPerSecond     int64 // of all answers together; 0: not limited

	mu     sync.Mutex
	tokens map[string]string // "owner/name" → the token that reads it
	free   time.Time         // when the line has sent what it was given
}

func newFakeGitHub(t *testing.T) *fakeGitHub {
	t.Helper()
	f := &fakeGitHub{remotes: t.TempDir(), work: t.TempDir(), tokens: map[string]string{}}
	out, err := exec.CommandContext(t.Context(), "git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(out)), "git-http-backend"),
		Env: []string{"GIT_PROJECT_ROOT=" + f.remotes, "GIT_HTTP_EXPORT_ALL=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(f.latency)
		parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 3)
		f.mu.Lock()
		want := f.tokens[strings.TrimSuffix(strings.Join(parts[:min(2, len(parts))], "/"), ".git")]
		f.mu.Unlock()
		if _, got, _ := r.BasicAuth(); want == "" || got != want {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "auth", http.StatusUnauthorized)
			return
		}
		f.requests.Add(1)
		backend.ServeHTTP(&line{ResponseWriter: w, f: f}, r)
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

// line is the answer as it goes over the slow line.
type line struct {
	http.ResponseWriter
	f *fakeGitHub
}

func (l *line) Write(p []byte) (int, error) {
	l.f.sent.Add(int64(len(p)))
	if l.f.bytesPerSecond > 0 {
		l.f.mu.Lock()
		if now := time.Now(); l.f.free.Before(now) {
			l.f.free = now
		}
		l.f.free = l.f.free.Add(time.Duration(int64(len(p)) * int64(time.Second) / l.f.bytesPerSecond))
		wait := time.Until(l.f.free)
		l.f.mu.Unlock()
		time.Sleep(wait)
	}
	return l.ResponseWriter.Write(p)
}

func (f *fakeGitHub) setToken(repo, token string) { f.mu.Lock(); f.tokens[repo] = token; f.mu.Unlock() }

// publish commits files to dev of repo (created when it is new), which token reads; it returns the commit.
func (f *fakeGitHub) publish(t *testing.T, repo, token string, files map[string]string) string {
	t.Helper()
	src, bare := filepath.Join(f.work, repo), filepath.Join(f.remotes, repo+".git")
	_, err := os.Stat(src)
	if err != nil {
		git(t, f.work, "init", "-q", "-b", "dev", src)
	}
	for p, c := range files {
		write(t, filepath.Join(src, p), c)
	}
	git(t, src, "add", "-A", "-f")
	git(t, src, "commit", "-q", "-m", "change")
	if err != nil {
		git(t, f.remotes, "clone", "-q", "--bare", src, bare)
	} else {
		git(t, src, "push", "-q", bare, "dev")
	}
	f.setToken(repo, token)
	return git(t, src, "rev-parse", "HEAD")
}

// source is text that packs about as well as source code.
func source(r *rand.Rand, size int) string {
	var b strings.Builder
	for b.Len() < size {
		fmt.Fprintf(&b, "\tif value%d := handle%x(ctx, request.Field%d); value%d != nil {\n\t\treturn fmt.Errorf(\"case %x: %%w\", err)\n\t}\n",
			r.IntN(90), r.Uint32(), r.IntN(400), r.IntN(90), r.Uint32())
	}
	return b.String()
}

// TestMeasureReads prints what preparing a project's other repositories takes; it runs only when asked (KIN-345):
//
//	KINDEV_MEASURE_READS=1 go test -count=1 -run TestMeasureReads -v ./internal/runner/workspace/adapters/
func TestMeasureReads(t *testing.T) {
	if os.Getenv("KINDEV_MEASURE_READS") == "" {
		t.Skip("a measurement: set KINDEV_MEASURE_READS=1")
	}
	const repos, files = 20, 1500
	f := newFakeGitHub(t)
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: test data
	var want []app.Read
	for i := range repos {
		tree := map[string]string{}
		for n := range files {
			tree[fmt.Sprintf("pkg%02d/sub%d/file%04d.go", n%40, n%7, n)] = source(r, 1000+r.IntN(16000))
		}
		repo := fmt.Sprintf("acme/r%02d", i)
		f.publish(t, repo, "tok-"+repo, tree)
		git(t, filepath.Join(f.remotes, repo+".git"), "repack", "-adq")
		want = append(want, app.Read{Repository: repo, Base: "dev", Token: app.NewToken("tok-" + repo)})
	}
	f.latency, f.bytesPerSecond = 100*time.Millisecond, 100_000_000/8
	g, err := gitcli.New(f.url, helper(t))
	if err != nil {
		t.Fatal(err)
	}
	data := t.TempDir()
	m := &app.Manager{Git: g, Store: fsstore.Store{DataDir: data}}
	run := func(name string, fence int64) {
		t.Helper()
		f.sent.Store(0)
		start := time.Now()
		_, got := prepareReads(t, m, "p1", 0, fence, want)
		took := time.Since(start)
		for _, c := range got {
			if c.Dir == "" {
				t.Fatalf("%s: %+v", name, c)
			}
		}
		t.Logf("%-28s %6.1f s  %7.1f MB downloaded", name, took.Seconds(), float64(f.sent.Load())/1e6)
		if _, err := m.Finish(t.Context(), "s", fence); err != nil {
			t.Fatal(err)
		}
	}
	run("first attempt", 1)
	run("nothing changed", 2)
	for i := range 3 {
		repo := fmt.Sprintf("acme/r%02d", i)
		change := map[string]string{}
		for n := range 10 {
			change[fmt.Sprintf("pkg%02d/sub%d/file%04d.go", n%40, n%7, n)] = source(r, 8000)
		}
		f.publish(t, repo, "tok-"+repo, change)
	}
	run("3 repositories, 10 files each", 3)
}

func helper(t *testing.T) []string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return []string{exe, gitcli.HelperCommand}
}

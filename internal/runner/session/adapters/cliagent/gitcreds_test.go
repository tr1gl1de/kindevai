//go:build unix

package cliagent

import (
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// fakeGitServer is a smart-HTTP git server (git http-backend) that asks for basic auth on every request and records
// what each one sent: the request path and its Authorization and X-Op headers.
type fakeGitServer struct {
	*httptest.Server
	mu   sync.Mutex
	seen []string // "path auth=<Authorization> op=<X-Op>"
}

func newFakeGitServer(t *testing.T, repos ...string) *fakeGitServer {
	t.Helper()
	exe, err := exec.Command("git", "--exec-path").Output() //nolint:noctx // a bounded local git
	if err != nil {
		t.Skip("git is not installed")
	}
	backend := filepath.Join(strings.TrimSpace(string(exe)), "git-http-backend")
	if _, err := os.Stat(backend); err != nil {
		t.Skip("git http-backend is not installed")
	}
	root := t.TempDir()
	for _, r := range repos {
		gitOut(t, root, "init", "-q", "--bare", r+".git")
		gitOut(t, root, "--git-dir", r+".git", "symbolic-ref", "HEAD", "refs/heads/trunk")
	}
	s := &fakeGitServer{}
	cg := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.seen = append(s.seen, r.URL.Path+" auth="+r.Header.Get("Authorization")+" op="+r.Header.Get("X-Op"))
		s.mu.Unlock()
		if _, _, ok := r.BasicAuth(); !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			http.Error(w, "auth", http.StatusUnauthorized)
			return
		}
		cg.ServeHTTP(w, r)
	}))
	t.Cleanup(s.Close)
	return s
}

// sent is what the requests under path sent: whether any had credentials and whether any had the operator's header.
func (s *fakeGitServer) sent(path string) (requests int, auth, header bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, l := range s.seen {
		if !strings.HasPrefix(l, path) {
			continue
		}
		requests++
		auth = auth || !strings.Contains(l, " auth= ")
		header = header || !strings.HasSuffix(l, " op=")
	}
	return requests, auth, header
}

// credsFixture is a Claude run of safe mode on a pinned worktree whose operator stores credentials for the fake server
// (credential.helper=store), adds a header to every request (http.extraHeader) and rewrites a URL (insteadOf).
type credsFixture struct {
	srv  *fakeGitServer
	r    pinnedRepo
	home string
	env  []string
}

func newCredsFixture(t *testing.T, creds GitCredentials, p domain.Permissions, adapterEnv ...string) credsFixture {
	t.Helper()
	srv := newFakeGitServer(t, "acme/app", "acme/app-x", "partner/tool", "evil/x")
	f := newFixture(t)
	putFile(t, f.home, ".gitconfig", "[credential]\n\thelper = store\n[http]\n\textraHeader = X-Op: secret\n"+
		"[url \""+srv.URL+"/evil/\"]\n\tinsteadOf = https://rewritten.example/\n")
	putFile(t, f.home, ".git-credentials", strings.Replace(srv.URL, "http://", "http://op:s3cret@", 1)+"\n")
	putFile(t, f.home, ".netrc", "machine 127.0.0.1 login op password n3trc\n") // review: curl reads it for any path
	r := newPinnedRepo(t)
	if creds.BaseURL == "" {
		creds.BaseURL = srv.URL
	}
	allow := make([]string, 0, len(creds.Allow)) // SRV stands for the server's URL
	for _, a := range creds.Allow {
		allow = append(allow, strings.ReplaceAll(a, "SRV", srv.URL))
	}
	creds.Allow = allow
	g := &Agents{Adapters: map[string]*Adapter{domain.AgentClaude: f.adapter(Claude{}, adapterEnv...)}, GitCredentials: creds}
	req := f.request(domain.AgentClaude)
	req.Workdir, req.GitDir, req.GitRepositories = r.work, r.admin, []string{"acme/app"}
	cmd, err := g.Prepare(t.TempDir(), req, "hello", p)
	if err != nil {
		t.Fatal(err)
	}
	// A tool never prompts here (the test has no terminal); the CLI's environment has no such variable of its own.
	return credsFixture{srv: srv, r: r, home: f.home, env: append(append([]string{}, cmd.Env...), "GIT_TERMINAL_PROMPT=0")}
}

// tool runs git as a program the CLI runs does: `git` found on the CLI's PATH (the pinned one first), in dir.
func (c credsFixture) tool(dir string, args ...string) (string, error) {
	x := exec.Command("sh", append([]string{"-c", `exec git "$@"`, "git"}, args...)...) //nolint:noctx // a bounded local git
	x.Dir, x.Env = dir, c.env
	out, err := x.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// AC (KIN-495): in safe mode a tool's git fetches the project's repositories and the operator's allowlist with the
// operator's credentials; any other repository on the same host — a sibling whose name only starts the same, one a
// URL rewrite of the operator's would reach — gets none, and the rest of the operator's global configuration (a
// header on every request) is not applied at all.
func TestToolsGetCredentialsOnlyForTheProjectsRepositories(t *testing.T) {
	t.Parallel()
	c := newCredsFixture(t, GitCredentials{Allow: []string{"SRV/partner/"}}, domain.PermissionsSafe)
	if g := envValue(c.env, "GIT_CONFIG_GLOBAL"); g == "" || strings.HasPrefix(g, c.home) {
		t.Errorf("GIT_CONFIG_GLOBAL = %q, want the runner's own", g)
	}
	// An agent-made repository in the worktree whose own configuration asks for the operator's stored credentials.
	planted := filepath.Join(c.r.work, "planted")
	if out, err := c.tool(c.r.work, "init", "-q", planted); err != nil {
		t.Fatal(err, out)
	}
	putFile(t, planted, ".git/config", "[core]\n\trepositoryformatversion = 0\n[credential]\n\thelper = store\n"+
		"[credential \""+c.srv.URL+"\"]\n\thelper = store\n\tuseHttpPath = false\n")
	for _, k := range []struct {
		dir, url string
		ok       bool
	}{
		{c.r.work, c.srv.URL + "/acme/app.git", true},
		{c.r.work, c.srv.URL + "/partner/tool.git", true},
		{c.r.work, c.srv.URL + "/acme/app-x.git", false},
		{c.r.work, c.srv.URL + "/evil/x.git", false},
		{c.r.work, "https://rewritten.example/x.git", false}, // no insteadOf of the operator's: never reaches the server
		{planted, c.srv.URL + "/evil/x.git", false},
	} {
		out, err := c.tool(k.dir, "ls-remote", k.url)
		if (err == nil) != k.ok {
			t.Errorf("ls-remote %s in %s: %v %s", k.url, k.dir, err, out)
		}
	}
	for path, want := range map[string]bool{"/acme/app.git/": true, "/partner/tool.git/": true, "/acme/app-x.git/": false, "/evil/": false} {
		n, auth, header := c.srv.sent(path)
		if n == 0 || auth != want || header {
			t.Errorf("%s: %d requests, credentials sent %v (want %v), the operator's header sent %v", path, n, auth, want, header)
		}
	}
}

// AC (KIN-495): with the operator's opt-out the tools get the operator's own global configuration, as before KIN-495;
// the bypass (the strict sandbox) never gets the scope.
func TestOperatorOptOutKeepsTheOperatorsGitConfiguration(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		creds GitCredentials
		p     domain.Permissions
	}{{"opt-out", GitCredentials{Operator: true}, domain.PermissionsSafe}, {"bypass", GitCredentials{}, domain.PermissionsBypass}} {
		f := newCredsFixture(t, c.creds, c.p)
		if v := envValue(f.env, "GIT_CONFIG_GLOBAL"); v != "" {
			t.Errorf("%s: GIT_CONFIG_GLOBAL = %q", c.name, v)
		}
		if out, err := f.tool(f.r.work, "ls-remote", f.srv.URL+"/evil/x.git"); err != nil {
			t.Errorf("%s: ls-remote: %v %s", c.name, err, out)
		}
		if _, auth, header := f.srv.sent("/evil/"); !auth || !header {
			t.Errorf("%s: the operator's configuration was not used: auth %v header %v", c.name, auth, header)
		}
	}
}

// AC (KIN-495): a tool's git runs the operator's ssh (here GIT_SSH_COMMAND) only for the project's repositories and
// the allowlist, in either URL form; another repository, another port of the host, or an ssh command an agent-made
// repository names never reach it.
func TestToolsUseTheOperatorsSSHOnlyForTheProjectsRepositories(t *testing.T) {
	t.Parallel()
	calls := filepath.Join(t.TempDir(), "calls")
	fake := filepath.Join(t.TempDir(), "fake ssh")
	putFile(t, filepath.Dir(fake), filepath.Base(fake), "#!/bin/sh\necho \"$*\" >> '"+calls+"'\nexit 1\n")
	if err := os.Chmod(fake, 0o700); err != nil {
		t.Fatal(err)
	}
	c := newCredsFixture(t, GitCredentials{Allow: []string{"git@127.0.0.1:partner/"}}, domain.PermissionsSafe,
		"GIT_SSH_COMMAND="+shellQuote(fake))
	if v := envValue(c.env, "GIT_SSH_COMMAND"); !strings.HasSuffix(v, "/"+GitScopeDir+"/ssh'") { // the scope's, not the operator's
		t.Errorf("GIT_SSH_COMMAND = %q", v)
	}
	planted := filepath.Join(c.r.work, "planted")
	if out, err := c.tool(c.r.work, "init", "-q", planted); err != nil {
		t.Fatal(err, out)
	}
	putFile(t, planted, ".git/config", "[core]\n\trepositoryformatversion = 0\n\tsshCommand = "+shellQuote(fake)+"\n")
	for _, k := range []struct {
		dir, url, want string
	}{
		{c.r.work, "ssh://git@127.0.0.1/acme/app.git", "127.0.0.1 git-upload-pack '/acme/app.git'"},
		{c.r.work, "git@127.0.0.1:acme/app.git", "127.0.0.1 git-upload-pack 'acme/app.git'"},
		{c.r.work, "git@127.0.0.1:partner/tool.git", "127.0.0.1 git-upload-pack 'partner/tool.git'"},
		{c.r.work, "git@127.0.0.1:acme/app-x.git", ""},
		{c.r.work, "ssh://git@127.0.0.1:2222/acme/app.git", ""},
		{c.r.work, "git@127.0.0.1:acme/app/../../evil/x.git", ""},
		{c.r.work, "git@127.0.0.1:evil/x.git", ""},
		{planted, "git@127.0.0.1:evil/x.git", ""},
	} {
		_ = os.Remove(calls)
		out, err := c.tool(k.dir, "ls-remote", k.url)
		if err == nil {
			t.Errorf("ls-remote %s: succeeded: %s", k.url, out)
		}
		b, _ := os.ReadFile(calls)
		got := strings.TrimSpace(string(b))
		if k.want == "" && (got != "" || !strings.Contains(out, "outside the project's repositories")) {
			t.Errorf("ls-remote %s in %s: the operator's ssh ran (%q): %s", k.url, k.dir, got, out)
		}
		if k.want != "" && !strings.HasSuffix(got, k.want) {
			t.Errorf("ls-remote %s: the operator's ssh got %q, want %q: %s", k.url, got, k.want, out)
		}
	}
}

// AC (KIN-495 review): a tool that sets GIT_SSH_COMMAND only when it is unset (npm's @npmcli/git does) still gets the
// scope's ssh: the variable is set, so its own ssh with the operator's keys never runs for another repository.
func TestToolsSettingAnSSHCommandOnlyWhenUnsetKeepTheScope(t *testing.T) {
	t.Parallel()
	calls := filepath.Join(t.TempDir(), "calls")
	fake := filepath.Join(t.TempDir(), "fake-ssh")
	putFile(t, filepath.Dir(fake), filepath.Base(fake), "#!/bin/sh\necho \"$*\" >> '"+calls+"'\nexit 1\n")
	if err := os.Chmod(fake, 0o700); err != nil {
		t.Fatal(err)
	}
	c := newCredsFixture(t, GitCredentials{}, domain.PermissionsSafe)
	x := exec.Command("sh", "-c", `: "${GIT_SSH_COMMAND:=$1}"; export GIT_SSH_COMMAND; exec git ls-remote git@127.0.0.1:evil/x.git`, //nolint:noctx // a bounded local git
		"tool", fake)
	x.Dir, x.Env = c.r.work, c.env
	out, err := x.CombinedOutput()
	if err == nil {
		t.Errorf("ls-remote succeeded: %s", out)
	}
	if b, _ := os.ReadFile(calls); len(b) > 0 || !strings.Contains(string(out), "outside the project's repositories") {
		t.Errorf("the tool's own ssh ran (%q): %s", b, out)
	}
}

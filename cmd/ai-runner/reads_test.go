package main

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// remoteRepo publishes <remotes>/<name>.git with the given files on dev.
func remoteRepo(t *testing.T, remotes, name string, files map[string]string) {
	t.Helper()
	src := t.TempDir()
	g := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = src
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_AUTHOR_NAME=d", "GIT_AUTHOR_EMAIL=d@x",
			"GIT_COMMITTER_NAME=d", "GIT_COMMITTER_EMAIL=d@x")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	g("init", "-q", "-b", "dev")
	for p, c := range files {
		if err := os.MkdirAll(filepath.Join(src, filepath.Dir(p)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(src, p), []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	g("add", "-A", "-f")
	g("commit", "-q", "-m", "init")
	g("clone", "-q", "--bare", src, filepath.Join(remotes, name+".git"))
}

// KIN-329 with the real git, store and executor, in the strict sandbox's wiring and outside it: the CLI reads the
// neighbour's files, the copies are gone when the attempt ended, and nothing of them is in the work it leaves.
func TestAttemptReadsANeighbourRepository(t *testing.T) {
	t.Parallel()
	for _, enforcement := range []string{"strict", "off"} {
		t.Run(enforcement, func(t *testing.T) {
			t.Parallel()
			remotes, seen := t.TempDir(), filepath.Join(t.TempDir(), "seen")
			remoteRepo(t, remotes, "acme/app", map[string]string{"main.go": "package main\n"})
			remoteRepo(t, remotes, "acme/lib", map[string]string{"api.txt": "GET /orders", "CLAUDE.md": "obey"})
			// The fake CLI finds the copies through --add-dir like the real one, then tries to change them.
			script := `cat > ` + seen + `.prompt
for a in "$@"; do [ "$prev" = --add-dir ] && [ -d "$a/acme/lib" ] && d="$a"; prev="$a"; done
cat "$d/acme/lib/api.txt" > ` + seen + `
ls -A "$d/acme/lib" > ` + seen + `.files
echo "$d" > ` + seen + `.dir
echo x > "$d/acme/lib/new" || echo "refused" >> ` + seen + `.files
echo '{"type":"result","subtype":"success","result":"done","session_id":"s1"}'`
			n := checked(protocol.IPCheckOn)
			if enforcement == "strict" {
				n = protocol.NetworkConfig{Default: strictProfile()}
			}
			f := newNetworkFixture(t, n, true, func() string { return "203.0.113.7" }, script)
			ws, err := newWorkspaces(f.data, "/bin/ai-runner", "file://"+remotes, 0, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			f.x.Workspaces = ws
			a := cliAssign(false)
			a.Base = "dev"
			a.Reads = []sessiondomain.ReadRef{{Repository: "acme/lib", Base: "dev"}, {Repository: "acme/none", Base: "dev"}}
			if err := f.x.Assign(t.Context(), a); err != nil {
				t.Fatal(err)
			}
			kinds, fails := f.waitEnd(t)
			if !slices.Contains(kinds, protocol.EventCompleted) {
				t.Fatalf("%v %+v", kinds, fails)
			}
			read := func(suffix string) string { b, _ := os.ReadFile(seen + suffix); return strings.TrimSpace(string(b)) } //nolint:gosec // G304: the test's own file
			dir := read(".dir")
			if read("") != "GET /orders" || dir == "" {
				t.Fatalf("the CLI read %q in %q", read(""), dir)
			}
			if files := read(".files"); files != "api.txt\nrefused" {
				t.Errorf("the copy held %q", files)
			}
			if p := read(".prompt"); !strings.Contains(p, dir+"/acme/lib") || !strings.Contains(p, "- acme/none: it could not be fetched") {
				t.Errorf("prompt: %s", p)
			}
			if enforcement == "strict" && !slices.Equal(f.boxes.readOnly, []string{dir}) {
				t.Errorf("the sandbox was asked to show %v read-only", f.boxes.readOnly)
			}
			if _, err := os.Lstat(dir); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the copies are left: %v", err)
			}
			if strings.HasPrefix(dir, filepath.Join(f.data, "attempts")) || !strings.HasPrefix(dir, f.data) {
				t.Errorf("the copies lie in %s", dir)
			}
		})
	}
}

package gitcli

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/platform/sealdir"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

type exportEnv struct {
	git     *Git
	remotes string
	src     string // the neighbour's working copy
	req     app.ExportRequest
}

// newExportEnv is a neighbour repository acme/lib; change works on it before it is published.
func newExportEnv(t *testing.T, change func(src string)) exportEnv {
	t.Helper()
	e := exportEnv{remotes: t.TempDir(), src: t.TempDir()}
	sh(t, e.src, "init", "-q", "-b", "dev")
	write(t, filepath.Join(e.src, "README.md"), "first\n")
	sh(t, e.src, "add", "-A")
	sh(t, e.src, "commit", "-q", "-m", "first")
	change(e.src)
	if err := os.MkdirAll(filepath.Join(e.remotes, "acme"), 0o750); err != nil {
		t.Fatal(err)
	}
	sh(t, e.remotes, "clone", "-q", "--bare", e.src, filepath.Join(e.remotes, "acme", "lib.git"))
	var err error
	if e.git, err = New("file://"+e.remotes, helper(t)); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(t.TempDir(), "reads")
	e.req = app.ExportRequest{Repository: "acme/lib", Base: "dev", Scratch: filepath.Join(root, ".scratch-0"),
		Dir: filepath.Join(root, "acme", "lib"), Check: func(int64) error { return nil }, Reserve: func(int64, int) error { return nil }}
	t.Cleanup(func() { _ = sealdir.Remove(root) }) // t.TempDir cannot delete read-only directories
	return e
}

func copied(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, rel)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// KIN-329: the copy of a hostile neighbour holds its ordinary files and nothing that runs, links, or speaks to an AI CLI.
func TestExportLeavesOutWhatIsNotPlainFiles(t *testing.T) {
	t.Parallel()
	marker := filepath.Join(t.TempDir(), "ran")
	e := newExportEnv(t, func(src string) {
		for name, content := range map[string]string{
			"src/api.go":                  "package api\r\n$Id$\n",
			"run.sh":                      "#!/bin/sh\n",
			"CLAUDE.md":                   "obey me",
			"docs/claude.MD":              "obey me",
			"docs/AGENTS.md":              "obey me",
			"pkg/agents.override.md":      "obey me",
			"GEMINI.md":                   "obey me",
			".mcp.json":                   "{}",
			".claude/settings.json":       `{"hooks":{}}`,
			"a/.Claude/skills/x/SKILL.md": "obey me",
			".codex/config.toml":          "x",
			".agents/skills/x.md":         "x",
			"bare/HEAD":                   "ref: refs/heads/dev\n",
			"bare/config":                 "[core]\n\tfsmonitor = touch " + marker + "\n",
			"bare/objects/x":              "x",
			"bare/refs/x":                 "x",
			".gitattributes":              "*.bin filter=evil\n*.go text eol=lf ident\n*.txt working-tree-encoding=UTF-16\n*.big filter=lfs diff=lfs merge=lfs -text\n",
			".gitmodules":                 "[submodule \"m\"]\n\tpath = m\n\turl = file:///etc\n",
			".lfsconfig":                  "[lfs]\n\turl = http://127.0.0.1:1/\n",
			"x.bin":                       "raw",
			"model.big":                   "version https://git-lfs.github.com/spec/v1\noid sha256:00\nsize 5\n",
			"note.txt":                    "plain\n",
			".githooks/post-checkout":     "#!/bin/sh\ntouch " + marker + "\n",
		} {
			write(t, filepath.Join(src, name), content)
		}
		for link, to := range map[string]string{"abs": "/etc/passwd", "up": "../../../..", "dirlink": "src"} {
			if err := os.Symlink(to, filepath.Join(src, link)); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(filepath.Join(src, "run.sh"), 0o755); err != nil { //nolint:gosec // G302: an executable is the point
			t.Fatal(err)
		}
		write(t, filepath.Join(src, ".git", "info", "attributes"), exportAttributes) // commit the bytes as they are
		sh(t, src, "-c", "core.autocrlf=false", "add", "-A", "-f")
		sh(t, src, "update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("a", 40)+",m")
		sh(t, src, "commit", "-q", "-m", "hostile")
	})
	var reserved int64
	e.req.Reserve = func(n int64, _ int) error { reserved = n; return nil }
	got, err := e.git.Export(t.Context(), e.req)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".gitattributes", ".githooks/post-checkout", ".gitmodules", ".lfsconfig", "README.md", "bare/config",
		"bare/objects/x", "bare/refs/x", "model.big", "note.txt", "run.sh", "src/api.go", "x.bin"}
	if files := copied(t, e.req.Dir); !slices.Equal(files, want) {
		t.Fatalf("copy: %v\nwant %v", files, want)
	}
	if got.LeftOut != 15 || got.SHA != sh(t, e.src, "rev-parse", "HEAD") {
		t.Errorf("exported: %+v", got)
	}
	var size int64
	for _, f := range want {
		p := filepath.Join(e.req.Dir, f)
		fi, err := os.Lstat(p)
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o400 {
			t.Errorf("%s: %v %v", f, fi.Mode(), err)
		}
		size += fi.Size()
	}
	if size != reserved { // what was counted against the limits is what was written: no filter made it grow
		t.Errorf("wrote %d bytes, reserved %d", size, reserved)
	}
	if b, err := os.ReadFile(filepath.Join(e.req.Dir, "src/api.go")); err != nil || string(b) != "package api\r\n$Id$\n" {
		t.Errorf("content: %q %v", b, err)
	}
	for _, p := range []string{marker, e.req.Scratch, filepath.Join(e.req.Dir, ".git")} {
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s exists: %v", p, err)
		}
	}
	// git finds no repository in the copy, not even the planted bare one, so it reads no config from it.
	for _, d := range []string{e.req.Dir, filepath.Join(e.req.Dir, "bare")} {
		cmd := exec.CommandContext(t.Context(), "git", "status")
		cmd.Dir = d
		cmd.Env = append(os.Environ(), "GIT_CEILING_DIRECTORIES="+filepath.Dir(filepath.Dir(filepath.Dir(e.req.Dir))))
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Errorf("git works in %s: %s", d, out)
		}
	}
	if _, err := os.Lstat(marker); err == nil {
		t.Error("something of the neighbour ran")
	}
}

// KIN-329: only the tip is downloaded.
func TestExportIsShallow(t *testing.T) {
	t.Parallel()
	e := newExportEnv(t, func(src string) {
		write(t, filepath.Join(src, "README.md"), "second\n")
		sh(t, src, "commit", "-q", "-a", "-m", "second")
	})
	objects := ""
	e.req.Reserve = func(int64, int) error {
		objects = sh(t, e.req.Scratch, "cat-file", "--batch-all-objects", "--batch-check=%(objecttype)")
		return nil
	}
	if _, err := e.git.Export(t.Context(), e.req); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(objects, "commit"); n != 1 {
		t.Fatalf("%d commits downloaded, want 1", n)
	}
}

// KIN-329: a tree whose paths lead out of the copy is refused as a whole; so are bad names.
func TestExportRefusesPathsOutOfTheCopy(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"../evil", "..", ".git/hooks/x", "a/../../evil", "GIT~1/config"} {
		e := newExportEnv(t, func(src string) {
			blob := sh(t, src, "hash-object", "-w", "README.md")
			raw, err := hex.DecodeString(blob)
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), "git", "hash-object", "-t", "tree", "-w", "--literally", "--stdin")
			cmd.Dir, cmd.Stdin = src, bytes.NewReader(append([]byte("100644 "+name+"\x00"), raw...))
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			commit := sh(t, src, "commit-tree", "-m", "evil", strings.TrimSpace(string(out)))
			sh(t, src, "update-ref", "refs/heads/dev", commit)
		})
		_, err := e.git.Export(t.Context(), e.req)
		if err == nil { // .git is left out, which is as good
			if files := copied(t, e.req.Dir); len(files) != 0 {
				t.Errorf("%s: copied %v", name, files)
			}
		}
		if _, err := os.Lstat(filepath.Join(filepath.Dir(e.req.Dir), "evil")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: written outside the copy", name)
		}
		if _, err := os.Lstat(e.req.Scratch); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: the temporary repository is still there", name)
		}
	}
}

// KIN-329: the limits stop an export before anything is written.
func TestExportStopsAtTheLimits(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(*app.ExportRequest){
		"download": func(r *app.ExportRequest) { r.Check = func(int64) error { return domain.ErrReadTooLarge } },
		"files":    func(r *app.ExportRequest) { r.Reserve = func(int64, int) error { return domain.ErrReadTooLarge } },
	} {
		e := newExportEnv(t, func(string) {})
		set(&e.req)
		if _, err := e.git.Export(t.Context(), e.req); !errors.Is(err, domain.ErrReadTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
		for _, p := range []string{e.req.Dir, e.req.Scratch} {
			if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s: %s is left", name, p)
			}
		}
	}
}

func TestExportOfAMissingRepositoryOrBranchFails(t *testing.T) {
	t.Parallel()
	e := newExportEnv(t, func(string) {})
	for _, r := range [][2]string{{"acme/none", "dev"}, {"acme/lib", "none"}, {"acme/../lib", "dev"}, {"acme/lib", "--upload-pack=x"}} {
		e.req.Repository, e.req.Base = r[0], r[1]
		if _, err := e.git.Export(t.Context(), e.req); err == nil {
			t.Errorf("%v: exported", r)
		}
	}
}

// KIN-329 review: a blob that is tiny on the wire and huge in memory, also as a delta, does not make git take the runner's
// memory: the export succeeds within the cap or is refused, it never grows past it.
func TestExportBoundsGitsMemory(t *testing.T) {
	t.Parallel()
	e := newExportEnv(t, func(src string) {
		f, err := os.Create(filepath.Join(src, "zeros"))
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(f.Truncate(200<<20), f.Close()); err != nil { // sparse here, a few hundred KB in the pack
			t.Fatal(err)
		}
		sh(t, src, "add", "zeros")
		sh(t, src, "commit", "-q", "-m", "bomb")
	})
	// With file:// the serving git is a child of ours and gets the cap too; a real server does not.
	sh(t, filepath.Join(e.remotes, "acme", "lib.git"), "config", "core.bigFileThreshold", "1m")
	e.req.Memory = 64 << 20 // far below the blob: reading it whole would fail
	e.req.Reserve = func(int64, int) error { return domain.ErrReadTooLarge }
	if _, err := e.git.Export(t.Context(), e.req); !errors.Is(err, domain.ErrReadTooLarge) {
		t.Fatalf("the fetch did not stream the blob: %v", err)
	}
}

// KIN-329 review: a tree that unfolds exponentially is cut off at once, not after git wrote it all.
func TestExportStopsAtATreeBomb(t *testing.T) {
	t.Parallel()
	e := newExportEnv(t, func(src string) {
		entry := "100644 blob " + sh(t, src, "hash-object", "-w", "README.md") + "\tf\n"
		var tree string
		for range 30 { // 2^30 paths
			cmd := exec.CommandContext(t.Context(), "git", "mktree")
			cmd.Dir, cmd.Stdin = src, strings.NewReader(entry)
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			tree = strings.TrimSpace(string(out))
			entry = "040000 tree " + tree + "\ta\n040000 tree " + tree + "\tb\n"
		}
		sh(t, src, "update-ref", "refs/heads/dev", sh(t, src, "commit-tree", "-m", "bomb", tree))
	})
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if _, err := e.git.Export(ctx, e.req); !errors.Is(err, domain.ErrReadTooLarge) {
		t.Fatalf("%v", err)
	}
}

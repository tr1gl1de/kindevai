//go:build unix

package cliagent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// transcript writes a session file into dir and returns its path.
func transcript(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "s.jsonl")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("what the agent read from an attachment"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func exists(t *testing.T, p string) bool {
	t.Helper()
	_, err := os.Lstat(p)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

// AC (KIN-239): a purge removes the sessions of all the task's CLIs, also what an agent made read-only, and nothing of
// another task; the task's next attempt starts with an empty store.
func TestSessionStorePurge(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "cli-sessions")
	s := &SessionStore{Root: root}
	var files []string
	for _, agent := range []string{domain.AgentClaude, domain.AgentCodex} {
		st, err := s.Prepare("p", "done", agent)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, transcript(t, filepath.Join(st.Source, "sub")))
		if err := os.Chmod(filepath.Join(st.Source, "sub"), 0o500); err != nil { //nolint:gosec // G302: a read-only directory on purpose
			t.Fatal(err)
		}
	}
	other, err := s.Prepare("p", "open", domain.AgentClaude)
	if err != nil {
		t.Fatal(err)
	}
	kept := transcript(t, other.Source)

	if found, err := s.Detach("p", "done"); err != nil || !found {
		t.Fatalf("detach %v %v", found, err)
	}
	for _, f := range files {
		if exists(t, f) {
			t.Fatalf("%s is still in the task's store", f)
		}
	}
	if err := s.EmptyTrash(); err != nil {
		t.Fatal(err)
	}
	if left, err := os.ReadDir(filepath.Join(root, trashDir)); err != nil || len(left) != 0 {
		t.Fatalf("left in the trash: %v %v", left, err)
	}
	if !exists(t, kept) {
		t.Fatal("another task's session was removed")
	}
	if found, err := s.Detach("p", "done"); err != nil || found {
		t.Fatalf("a second purge: %v %v", found, err)
	}
	if st, err := s.Prepare("p", "done", domain.AgentClaude); err != nil {
		t.Fatal(err)
	} else if left, err := os.ReadDir(st.Source); err != nil || len(left) != 0 {
		t.Fatalf("the next attempt's store: %v %v", left, err)
	}
}

// A runner without any store (nothing sandboxed ran, or macOS) has nothing to purge, and a purge creates nothing.
func TestSessionStorePurgeWithoutStore(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "cli-sessions")
	s := &SessionStore{Root: root}
	if found, err := s.Detach("p", "t"); err != nil || found {
		t.Fatalf("detach %v %v", found, err)
	}
	if err := s.EmptyTrash(); err != nil {
		t.Fatal(err)
	}
	if exists(t, root) {
		t.Fatal("the store was created")
	}
	for _, bad := range [][2]string{{"", "t"}, {"p", ""}} {
		if _, err := s.Detach(bad[0], bad[1]); err == nil {
			t.Errorf("project %q task %q accepted", bad[0], bad[1])
		}
	}
}

// KIN-239: the purge never leaves the runner's own store. A person's sessions (their ~/.claude) stay, whatever id
// the command names and wherever a symlink in the store points.
func TestSessionStorePurgeStaysInside(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	home := filepath.Join(base, "home", ".claude", "projects", "mine")
	own := transcript(t, home)
	link := func(t *testing.T, target, name string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	personal := filepath.Dir(home) // <home>/.claude/projects, with the "task" mine in it
	tests := map[string]struct {
		project, task string
		plant         func(t *testing.T, root string)
		refused       bool
	}{
		"the store itself is a symlink": {"projects", "mine", func(t *testing.T, root string) {
			link(t, filepath.Dir(personal), root)
		}, true},
		"the project is a symlink": {"p", "mine", func(t *testing.T, root string) {
			link(t, personal, filepath.Join(root, "p"))
		}, true},
		"the task is a symlink": {"p", "t", func(t *testing.T, root string) {
			link(t, home, filepath.Join(root, "p", "t"))
		}, true},
		"the trash is a symlink": {"p", "t", func(t *testing.T, root string) {
			transcript(t, filepath.Join(root, "p", "t", "claude"))
			link(t, home, filepath.Join(root, trashDir))
		}, true},
		"a symlink inside the task's store": {"p", "t", func(t *testing.T, root string) {
			transcript(t, filepath.Join(root, "p", "t", "claude"))
			link(t, home, filepath.Join(root, "p", "t", "claude", "out"))
		}, false},
		"ids that are paths": {"../home/.claude/projects", "mine", func(t *testing.T, root string) {
			transcript(t, filepath.Join(root, "p", "t", "claude"))
		}, false},
		"a task id that climbs": {"p", "../../home/.claude/projects/mine", func(t *testing.T, root string) {
			transcript(t, filepath.Join(root, "p", "t", "claude"))
		}, false},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) { //nolint:paralleltest // the cases share the person's home and check it after each
			root := filepath.Join(base, "data-"+storeName(name), "cli-sessions")
			tc.plant(t, root)
			s := &SessionStore{Root: root}
			if _, err := s.Detach(tc.project, tc.task); (err != nil) != tc.refused {
				t.Errorf("detach: %v", err)
			}
			_ = s.EmptyTrash()
			s.Sweep()
			if !exists(t, own) {
				t.Fatal("the person's own session was removed")
			}
		})
	}
}

// What a purge could not finish removing (the runner stopped meanwhile) goes with the next sweep, whatever its age.
func TestSessionStoreSweepEmptiesTheTrash(t *testing.T) {
	t.Parallel()
	s := &SessionStore{Root: filepath.Join(t.TempDir(), "cli-sessions")}
	st, err := s.Prepare("p", "t", domain.AgentClaude)
	if err != nil {
		t.Fatal(err)
	}
	transcript(t, st.Source)
	if found, err := s.Detach("p", "t"); err != nil || !found {
		t.Fatalf("detach %v %v", found, err)
	}
	s.Sweep()
	if left, _ := os.ReadDir(filepath.Join(s.Root, trashDir)); len(left) != 0 {
		t.Fatalf("left in the trash: %v", left)
	}
}

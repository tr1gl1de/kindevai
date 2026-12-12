package attachfs

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/backup"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
)

// AC (KIN-123): an upload is streamed to <root>/<task>/<id> (0600, written as .part and renamed), its size and
// SHA-256 computed on the way; one over the limit leaves nothing behind.
func TestWriteStreamsToDisk(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "attachments")
	s := Store{Root: root}
	body := strings.Repeat("x", 100_000)
	n, sum, err := s.Write(t.Context(), "task1", "att1", strings.NewReader(body), 100_000)
	want := sha256.Sum256([]byte(body))
	if err != nil || n != 100_000 || sum != hex.EncodeToString(want[:]) {
		t.Fatalf("write %d %s %v", n, sum, err)
	}
	fi, err := os.Stat(filepath.Join(root, "task1", "att1"))
	if err != nil || fi.Mode().Perm() != 0o600 || fi.Size() != 100_000 {
		t.Fatalf("stored %v %v", fi, err)
	}
	f, err := s.Open("task1", "att1")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(f)
	_ = f.Close()
	if string(b) != body {
		t.Fatal("content differs")
	}

	if _, _, err := s.Write(t.Context(), "task1", "att2", strings.NewReader(body), 99_999); !errors.Is(err, app.ErrFileTooLarge) {
		t.Fatalf("over the limit: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "task1", "att2")); !os.IsNotExist(err) {
		t.Fatal("an oversized file was kept")
	}
	if _, err := os.Lstat(filepath.Join(root, "task1", "att2.part")); !os.IsNotExist(err) {
		t.Fatal("an oversized part file was kept")
	}
	if _, _, err := s.Write(t.Context(), "task1", "att1", strings.NewReader("again"), 10); err == nil {
		t.Fatal("an existing attachment was overwritten")
	}
}

// Ids never become paths outside the root.
func TestStoreRefusesPathLikeIDs(t *testing.T) {
	t.Parallel()
	s := Store{Root: t.TempDir()}
	for _, ids := range [][2]string{{"..", "x"}, {"t", "../x"}, {"t/u", "x"}, {"", "x"}, {"t", ""}, {"t", "x.part"}} {
		if _, _, err := s.Write(t.Context(), ids[0], ids[1], strings.NewReader("a"), 10); err == nil {
			t.Errorf("write %q accepted", ids)
		}
		if _, err := s.Open(ids[0], ids[1]); err == nil {
			t.Errorf("open %q accepted", ids)
		}
	}
}

// The sweep sees every stored file (and stale part files) with its time; Remove deletes it and an empty task
// directory.
func TestWalkAndRemove(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	s := Store{Root: root}
	for _, id := range []string{"a", "b"} {
		if _, _, err := s.Write(t.Context(), "t1", id, strings.NewReader("1"), 10); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "t1", "c.part"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "stray"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var seen []string
	err := s.Walk(func(task, name string, mod time.Time) error {
		if mod.IsZero() {
			t.Errorf("%s has no time", name)
		}
		seen = append(seen, task+"/"+name)
		return nil
	})
	if err != nil || strings.Join(seen, ",") != "t1/a,t1/b,t1/c.part" {
		t.Fatalf("walk %v %v", seen, err)
	}
	for _, n := range []string{"a", "b", "c.part"} {
		if err := s.Remove("t1", n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(filepath.Join(root, "t1")); !os.IsNotExist(err) {
		t.Fatal("empty task directory kept")
	}
	if err := s.Remove("t1", "a"); err != nil {
		t.Fatalf("removing a missing file: %v", err)
	}
	if err := (Store{Root: filepath.Join(root, "missing")}).Walk(func(string, string, time.Time) error { return nil }); err != nil {
		t.Fatalf("walk without a root: %v", err)
	}
}

// AC: attachments live in the artifacts tree that `ai-platform export` archives.
func TestDirIsInsideTheBackup(t *testing.T) {
	t.Parallel()
	if !strings.HasPrefix(Dir, backup.ArtifactsDir+"/") {
		t.Fatalf("%s is outside %s", Dir, backup.ArtifactsDir)
	}
}

// KIN-253: removing the directory's last file while another upload starts in it never fails that upload (the empty
// directory goes between its creation and the part file's). KIN-299: however many removes there are.
func TestWriteSurvivesAConcurrentRemove(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	s := Store{Root: root}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			s := Store{Root: root} // the server makes a Store per use: they must exclude each other too
			for {
				select {
				case <-stop:
					return
				default:
					_ = s.Remove("card", "gone")
				}
			}
		})
	}
	for i := range 100 {
		id := fmt.Sprintf("f%d", i)
		if _, _, err := s.Write(t.Context(), "card", id, strings.NewReader("x"), 10); err != nil {
			t.Errorf("write %d: %v", i, err)
			break
		}
		if err := s.Remove("card", id); err != nil {
			t.Errorf("remove %d: %v", i, err)
			break
		}
	}
	close(stop)
	wg.Wait()
}

// KIN-299: a task whose last file is removed during the walk is skipped; the walk goes on with the next one.
func TestWalkSurvivesAConcurrentRemove(t *testing.T) {
	t.Parallel()
	s := Store{Root: t.TempDir()}
	for _, task := range []string{"t1", "t2", "t3"} {
		if _, _, err := s.Write(t.Context(), task, "a", strings.NewReader("1"), 10); err != nil {
			t.Fatal(err)
		}
	}
	var seen []string
	err := s.Walk(func(task, _ string, _ time.Time) error {
		seen = append(seen, task)
		if task == "t1" {
			return s.Remove("t2", "a")
		}
		return nil
	})
	if err != nil || strings.Join(seen, ",") != "t1,t3" {
		t.Fatalf("walk %v %v", seen, err)
	}
}

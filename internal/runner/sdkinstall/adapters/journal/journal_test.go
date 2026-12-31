//go:build unix

package journal

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

func entry(task string) domain.Entry {
	return domain.Entry{At: time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC), SDK: domain.SDKNode, Tools: []string{"node", "npm"},
		Version: "26.15.1", Source: "nodejs.org", File: "node-v26.15.1-linux-x64.tar.gz", SHA256: strings.Repeat("ab", 32), Task: task}
}

func read(t *testing.T, path string) []domain.Entry {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []domain.Entry
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		var e domain.Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		out = append(out, e)
	}
	return out
}

// An entry says what was installed, which version, from where, with which checksum and for which task.
func TestRecordAppendsOnePrivateLinePerUse(t *testing.T) {
	t.Parallel()
	f := &File{Path: filepath.Join(t.TempDir(), "sdk-installs.jsonl")}
	reused := entry("task-2/attempt-1")
	reused.Reused = true
	for _, e := range []domain.Entry{entry("task-1/attempt-1"), reused} {
		if err := f.Record(e); err != nil {
			t.Fatal(err)
		}
	}
	got := read(t, f.Path)
	if len(got) != 2 || got[0].Task != "task-1/attempt-1" || got[0].Reused || !got[1].Reused {
		t.Fatalf("journal: %+v", got)
	}
	e := got[0]
	if e.SDK != "node" || len(e.Tools) != 2 || e.Version != "26.15.1" || e.Source != "nodejs.org" || len(e.SHA256) != 64 || e.File == "" || e.At.IsZero() {
		t.Fatalf("entry: %+v", e)
	}
	if st, err := os.Stat(f.Path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v, %v", st.Mode(), err)
	}
}

func TestConcurrentRecordsKeepWholeLines(t *testing.T) {
	t.Parallel()
	f := &File{Path: filepath.Join(t.TempDir(), "sdk-installs.jsonl")}
	var wg sync.WaitGroup
	for n := range 40 {
		wg.Go(func() {
			if err := f.Record(entry(strings.Repeat("t", n+1))); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := read(t, f.Path); len(got) != 40 {
		t.Fatalf("%d entries", len(got))
	}
}

func TestTheJournalIsBounded(t *testing.T) {
	t.Parallel()
	f := &File{Path: filepath.Join(t.TempDir(), "sdk-installs.jsonl")}
	if err := os.WriteFile(f.Path, bytes.Repeat([]byte("{}\n"), MaxSize/3+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.Record(entry("task-1")); err != nil {
		t.Fatal(err)
	}
	if got := read(t, f.Path); len(got) != 1 || got[0].Task != "task-1" {
		t.Fatalf("journal after rotation: %+v", got)
	}
	if st, err := os.Stat(f.Path + ".1"); err != nil || st.Size() < MaxSize {
		t.Fatalf("the previous part: %v", err)
	}
}

func TestRecordRefusesAFileThatIsNotTheRunnersOwn(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	target := filepath.Join(dir, "elsewhere")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := &File{Path: filepath.Join(dir, "link.jsonl")}
	if err := os.Symlink(target, link.Path); err != nil {
		t.Fatal(err)
	}
	if err := link.Record(entry("task-1")); err == nil {
		t.Error("wrote through a link")
	}
	open := &File{Path: filepath.Join(dir, "open.jsonl")}
	if err := os.WriteFile(open.Path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open.Path, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := open.Record(entry("task-1")); err == nil {
		t.Error("wrote to a file others can write")
	}
	if b, _ := os.ReadFile(target); len(b) != 0 {
		t.Error("the link's target was written")
	}
	if err := (&File{Path: filepath.Join(dir, "missing", "x.jsonl")}).Record(entry("task-1")); err == nil {
		t.Error("no error without a directory")
	}
}

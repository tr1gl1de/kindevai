package recording

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var t0 = time.Unix(1_800_000_000, 0)

// AC: asciicast v2 of output only, 0600, under <data>/artifacts/terminal/<runner>/<session>.cast.
func TestRecordingIsAsciicastV2(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "artifacts", "terminal")
	s := &Store{Root: root}
	r, err := s.Start("r1", "s1", 100, 30, t0)
	if err != nil {
		t.Fatal(err)
	}
	r.Write(t0.Add(1500*time.Millisecond), []byte("héllo \xc3")) // split "é"
	r.Write(t0.Add(2*time.Second), []byte("\xa9 world"))
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(root, "r1", "s1.cast")
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file %v %v", fi, err)
	}
	f, _ := os.Open(p)
	defer f.Close()
	sc := bufio.NewScanner(f)
	var lines []string
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	var h header
	if err := json.Unmarshal([]byte(lines[0]), &h); err != nil || h.Version != 2 || h.Width != 100 || h.Height != 30 || h.Timestamp != t0.Unix() {
		t.Fatalf("header %s", lines[0])
	}
	var out strings.Builder
	for _, l := range lines[1:] {
		var ev []any
		if err := json.Unmarshal([]byte(l), &ev); err != nil || len(ev) != 3 || ev[1] != "o" {
			t.Fatalf("event %s", l)
		}
		out.WriteString(ev[2].(string))
	}
	if out.String() != "héllo é world" {
		t.Fatalf("output %q", out.String())
	}
	if lines[1] != `[1.5,"o","héllo "]` {
		t.Fatalf("first event %s", lines[1])
	}
	list, err := s.List("r1")
	if err != nil || len(list) != 1 || list[0].Session != "s1" {
		t.Fatalf("list %+v %v", list, err)
	}
}

// AC: 32 MiB cap per session — output past the cap is not recorded.
func TestRecordingCap(t *testing.T) {
	t.Parallel()
	s := &Store{Root: t.TempDir(), MaxBytes: 200}
	r, _ := s.Start("r1", "s1", 80, 24, t0)
	for range 50 {
		r.Write(t0, []byte("0123456789"))
	}
	_ = r.Close()
	fi, _ := os.Stat(filepath.Join(s.Root, "r1", "s1.cast"))
	if fi.Size() > 200 {
		t.Fatalf("size %d", fi.Size())
	}
}

// AC: retention 30 days.
func TestSweep(t *testing.T) {
	t.Parallel()
	now := t0
	s := &Store{Root: t.TempDir(), Retention: 30 * 24 * time.Hour, Now: func() time.Time { return now }}
	for _, id := range []string{"old", "new"} {
		r, _ := s.Start("r1", id, 80, 24, t0)
		_ = r.Close()
	}
	_ = os.Chtimes(filepath.Join(s.Root, "r1", "old.cast"), t0.Add(-31*24*time.Hour), t0.Add(-31*24*time.Hour))
	_ = os.Chtimes(filepath.Join(s.Root, "r1", "new.cast"), t0.Add(-time.Hour), t0.Add(-time.Hour))
	if err := s.Sweep(); err != nil {
		t.Fatal(err)
	}
	list, _ := s.List("r1")
	if len(list) != 1 || list[0].Session != "new" {
		t.Fatalf("left %+v", list)
	}
	now = t0.Add(31 * 24 * time.Hour)
	if err := s.Sweep(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Root, "r1")); !os.IsNotExist(err) {
		t.Fatal("empty runner directory kept")
	}
}

func TestOpenRefusesTraversal(t *testing.T) {
	t.Parallel()
	s := &Store{Root: t.TempDir()}
	for _, c := range [][2]string{{"..", "x"}, {"r1", "../../etc/passwd"}, {"r1", "missing"}} {
		if _, err := s.Open(c[0], c[1]); !errors.Is(err, ErrNotFound) {
			t.Errorf("%v: %v", c, err)
		}
	}
	if _, err := s.Start("r1", "../x", 80, 24, t0); err == nil {
		t.Fatal("traversal on start")
	}
}

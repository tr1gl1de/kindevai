package journal

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/governor/app"
)

func lines(t *testing.T, path string) []app.Entry {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []app.Entry
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		var e app.Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		out = append(out, e)
	}
	return out
}

func TestAppendWritesPrivateJSONLines(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "workloads")
	j := &File{Path: filepath.Join(dir, "governor-decisions.jsonl")}
	e := app.Entry{ID: "gov-1", At: time.Unix(1, 0).UTC(), Node: "n", RunnerID: "r1", Action: "suspend",
		Reason: "cpu_pressure", Metrics: "cpu 95%", Outcome: app.OutcomeApplied}
	if err := j.Append(t.Context(), e); err != nil {
		t.Fatal(err)
	}
	got := lines(t, j.Path)
	if len(got) != 1 || got[0] != e {
		t.Fatalf("entries = %+v", got)
	}
	if st, _ := os.Stat(j.Path); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", st.Mode())
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode = %v", st.Mode())
	}
}

func TestJournalIsBoundedByRotation(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "d.jsonl")
	j := &File{Path: path, MaxEntries: 5}
	for k := range 12 {
		if err := j.Append(t.Context(), app.Entry{ID: "gov-" + strings.Repeat("x", k+1)}); err != nil {
			t.Fatal(err)
		}
	}
	cur, old := lines(t, path), lines(t, path+".1")
	if len(cur) != 2 || len(old) != 5 || cur[1].ID != "gov-"+strings.Repeat("x", 12) {
		t.Fatalf("current %d, rotated %d", len(cur), len(old))
	}
	// A new journal (an agent restart) counts what the file holds.
	j2 := &File{Path: path, MaxEntries: 5}
	for range 3 {
		if err := j2.Append(t.Context(), app.Entry{ID: "gov-y"}); err != nil {
			t.Fatal(err)
		}
	}
	if cur := lines(t, path); len(cur) != 5 {
		t.Fatalf("restart lost the count: %d", len(cur))
	}
	if _, err := os.Stat(path + ".2"); !os.IsNotExist(err) {
		t.Fatal("more than one rotated file")
	}
}

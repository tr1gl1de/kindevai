package domain

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// KIN-329
func TestReadableKeepsPlainFilesWithinTheLimits(t *testing.T) {
	t.Parallel()
	sha := "1234567890123456789012345678901234567890"
	out := "100644 blob " + sha + "      12\ta b/ö.go\x00" + "100755 blob " + sha + "       3\trun\x00" +
		"120000 blob " + sha + "       4\tlink\x00" + "160000 commit " + sha + "       -\tmod\x00" + "100644 blob " + sha + "       5\tx/CLAUDE.md\x00"
	tree, err := ParseTree([]byte(out))
	if err != nil || len(tree) != 5 {
		t.Fatalf("%+v %v", tree, err)
	}
	files, size, left, err := Readable(tree)
	if err != nil || len(files) != 2 || size != 15 || left != 3 {
		t.Fatalf("%+v %d %d %v", files, size, left, err)
	}
	if got, want := string(IndexInfo(files)), "100644 "+sha+"\ta b/ö.go\x00100644 "+sha+"\trun\x00"; got != want {
		t.Fatalf("index: %q", got)
	}
	big := []TreeEntry{{Mode: "100644", Type: "blob", Size: MaxReadBytes, Path: "a"}, {Mode: "100644", Type: "blob", Size: 1, Path: "b"}}
	if _, _, _, err := Readable(big); !errors.Is(err, ErrReadTooLarge) {
		t.Fatalf("too large: %v", err)
	}
	many := make([]TreeEntry, MaxReadFiles+1)
	for i := range many {
		many[i] = TreeEntry{Mode: "100644", Type: "blob", Path: "f"}
	}
	if _, _, _, err := Readable(many); !errors.Is(err, ErrReadTooLarge) {
		t.Fatalf("too many: %v", err)
	}
	for _, bad := range []string{"x", "100644 blob " + sha + " 1", "100644 blob " + sha + " x\ta", "100644 blob " + sha + " -1\ta"} {
		if _, err := ParseTree([]byte(bad)); err == nil {
			t.Errorf("parsed %q", bad)
		}
	}
}

// KIN-329 review: names another filesystem would take for an instruction file or directory are left out too.
func TestReadableKnowsInstructionFilesByTheirAliases(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"CLAUDE.md.", "claude.md ", "CLAUDE.md::$DATA", "CLA\u200cUDE.md", "x/.claude./settings.json", ".CODEX /c", "AGENTS.MD. ."} {
		files, _, left, err := Readable([]TreeEntry{{Mode: "100644", Type: "blob", Path: p}})
		if err != nil || len(files) != 0 || left != 1 {
			t.Errorf("%q is copied", p)
		}
	}
	if files, _, _, _ := Readable([]TreeEntry{{Mode: "100644", Type: "blob", Path: "docs/claude.md.txt"}}); len(files) != 1 {
		t.Error("an ordinary file is left out")
	}
}

func TestPlainDir(t *testing.T) {
	t.Parallel()
	for p, want := range map[string]bool{"/data/workspaces/.reads/s-1": true, "/home/a b/x": true, "rel": false, "/a*": false, "/a[b]": false,
		"/a\nb": false, "/a(b)": false, `/a"b`: false, "/a,b": false} {
		if PlainDir(p) != want {
			t.Errorf("%q: %v", p, !want)
		}
	}
}

// KIN-345: what is kept goes by age and then by the longest unused, until it fits; what nobody can date goes first.
func TestExpiredPacks(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	pack := func(name string, age time.Duration, size int64) KeptPack {
		return KeptPack{Path: name, Used: now.Add(-age), Size: size}
	}
	gone, rest := ExpiredPacks([]KeptPack{pack("new", time.Hour, MaxKeptBytes/2), pack("old", MaxKeptAge+time.Hour, 1),
		{Path: "junk"}, pack("future", -48*time.Hour, 1), pack("oldest", 3*time.Hour, MaxKeptBytes/2), pack("middle", 2*time.Hour, 1)}, now)
	names := func(ps []KeptPack) (out []string) {
		for _, p := range ps {
			out = append(out, p.Path)
		}
		return out
	}
	if !slices.Equal(names(gone), []string{"old", "junk", "future", "oldest"}) || !slices.Equal(names(rest), []string{"middle", "new"}) {
		t.Fatalf("gone %v, kept %v", names(gone), names(rest))
	}
}

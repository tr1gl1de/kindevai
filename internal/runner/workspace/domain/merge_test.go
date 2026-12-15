package domain

import (
	"bytes"
	"slices"
	"testing"
)

func TestMeasureConflictCountsLinesInsideRegions(t *testing.T) {
	t.Parallel()
	content := []byte("a\n<<<<<<< HEAD\nours\n||||||| base\nbase\n=======\ntheirs\n>>>>>>> dev\nb\n<<<<<<< HEAD\nx\n=======\ny\n>>>>>>> dev\n")
	got := MeasureConflict("f.go", content)
	if got.Binary || got.Lines != 12 || got.Path != "f.go" {
		t.Fatalf("got %+v, want 12 lines of text", got)
	}
}

func TestMeasureConflictMarksBinaryAndHugeFiles(t *testing.T) {
	t.Parallel()
	for name, content := range map[string][]byte{
		"nul":   []byte("PNG\x00\x01"),
		"large": bytes.Repeat([]byte("a\n"), MaxConflictFileBytes),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := MeasureConflict("x", content); !got.Binary || got.Lines != 0 {
				t.Fatalf("got %+v, want binary", got)
			}
		})
	}
}

func TestHasConflictMarkers(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"resolved\n": false,
		"<<<<<<< HEAD\na\n=======\nb\n>>>>>>> dev\n":                 true,
		"<<<<<<< only an opening line\n":                             false,
		">>>>>>> closing first\n<<<<<<< then open\n":                 false,
		"text with <<<<<<< inside a line\n":                          false,
		"<<<<<<< a doc about markers\n>>>>>>> without a separator\n": false,
	}
	for in, want := range cases {
		if got := HasConflictMarkers([]byte(in)); got != want {
			t.Errorf("HasConflictMarkers(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestParseZList(t *testing.T) {
	t.Parallel()
	if got := ParseZList([]byte("a.go\x00dir/b c.go\x00\x00")); !slices.Equal(got, []string{"a.go", "dir/b c.go"}) {
		t.Fatalf("got %q", got)
	}
}

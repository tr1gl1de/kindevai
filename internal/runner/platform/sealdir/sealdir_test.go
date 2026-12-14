package sealdir

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSealAndRemove(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	root := filepath.Join(base, "copy")
	if err := os.MkdirAll(filepath.Join(root, "a", "b"), 0o750); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "a", "b", "run.sh")
	if err := os.WriteFile(file, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // G306: the test wants the x bit gone
		t.Fatal(err)
	}
	if err := Seal(root); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]os.FileMode{root: 0o500, filepath.Dir(file): 0o500, file: 0o400} {
		if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v %v, want %o", p, fi.Mode(), err, want)
		}
	}
	outside := filepath.Join(base, "outside")
	if err := os.Mkdir(outside, 0o500); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0o700); err != nil { //nolint:gosec // G302: an agent outside the sandbox can do this
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	if err := Seal(root); !errors.Is(err, ErrSpecial) {
		t.Fatalf("sealed a tree with a link: %v", err)
	}
	for range 2 { // the second time there is nothing to delete
		if err := Remove(root); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("still there: %v", err)
	}
	if fi, err := os.Stat(outside); err != nil || fi.Mode().Perm() != 0o500 {
		t.Fatalf("what the link pointed to changed: %v %v", fi, err)
	}
}

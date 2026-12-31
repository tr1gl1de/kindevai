//go:build unix

package checkout

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadsTheVersionFilesOfTheRoot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module x\n\ngo 1.27.5\n")
	write(t, filepath.Join(dir, ".nvmrc"), "22\n")
	write(t, filepath.Join(dir, "web/package.json"), `{"engines":{"node":"20"}}`)
	write(t, filepath.Join(dir, "README.md"), "docs")
	got := Read(dir, append(domain.VersionFiles(domain.SDKGo), domain.VersionFiles(domain.SDKNode)...))
	if len(got) != 2 || string(got["go.mod"]) != "module x\n\ngo 1.27.5\n" || string(got[".nvmrc"]) != "22\n" {
		t.Fatalf("read %q", got)
	}
	if got := Read(filepath.Join(dir, "missing"), domain.VersionFiles(domain.SDKGo)); len(got) != 0 {
		t.Fatalf("read from a missing checkout: %q", got)
	}
}

// A checkout cannot make the runner read anything else: not a file outside it, not through a link, not a pipe that
// would hang the runner, not a huge file, and no name beyond the domain's list.
func TestReadsNothingButBoundedRegularFilesOfTheList(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret"), "22.11.0\n")
	dir := t.TempDir()
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(dir, ".nvmrc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("go.mod.real", filepath.Join(dir, "go.mod")); err != nil { // even inside the checkout
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "go.mod.real"), "go 1.27.5\n")
	if err := syscall.Mkfifo(filepath.Join(dir, ".node-version"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".go-version"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), bytes.Repeat([]byte(" "), domain.MaxVersionFile+1), 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "sub/.nvmrc"), "22\n")
	write(t, filepath.Join(dir, "Makefile"), "all:\n")
	names := slices.Concat(domain.VersionFiles(domain.SDKGo), domain.VersionFiles(domain.SDKNode),
		[]string{"Makefile", "go.mod.real", "sub/.nvmrc", "../" + filepath.Base(outside) + "/secret", filepath.Join(outside, "secret"), "/etc/hostname"})
	if got := Read(dir, names); len(got) != 0 {
		t.Fatalf("read %q", got)
	}
}

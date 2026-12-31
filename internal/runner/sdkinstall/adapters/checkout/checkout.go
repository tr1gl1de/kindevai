//go:build unix

// Package checkout reads the version files of an attempt's checkout (go.mod, .nvmrc, …). The checkout is untrusted:
// only the few names the domain lists are read, from the checkout's root, as bounded regular files. A link, a pipe,
// a directory or a file that is too large is treated as absent; nothing outside the checkout is ever opened.
package checkout

import (
	"io"
	"os"
	"slices"
	"syscall"

	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

// Read returns the named version files found in the root of the checkout at dir.
func Read(dir string, names []string) domain.Files {
	out := domain.Files{}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return out
	}
	defer func() { _ = root.Close() }()
	for _, name := range names {
		if !known(name) {
			continue
		}
		if b, ok := read(root, name); ok {
			out[name] = b
		}
	}
	return out
}

// known reports a name of the domain's closed list.
func known(name string) bool {
	return slices.ContainsFunc(domain.SDKs(), func(sdk string) bool { return slices.Contains(domain.VersionFiles(sdk), name) })
}

func read(root *os.Root, name string) ([]byte, bool) {
	if fi, err := root.Lstat(name); err != nil || !fi.Mode().IsRegular() || fi.Size() > domain.MaxVersionFile {
		return nil, false
	}
	// Not through a link put there meanwhile, and without waiting for the writer of a pipe.
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(f, domain.MaxVersionFile+1))
	if err != nil || len(b) > domain.MaxVersionFile {
		return nil, false
	}
	return b, true
}

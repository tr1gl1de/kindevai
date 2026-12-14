package fsstore

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// Kept downloads of other repositories (KIN-345): workspaces/.reads-cache/<project>/<owner>/<name>/<commit>.pack, on the
// filesystem of the copies, counted by the space meter with the workspaces. <project> is a digest, owner and name are in
// lower case: no two projects or repositories share a directory on any filesystem. Outside the strict sandbox an agent can
// write here like everywhere the runner's user can, so nothing read here is believed: no link is followed out of
// workspaces, and the git adapter takes only objects the commit named by the remote leads to.

var _ app.ReadCache = Store{}

const (
	keptDir  = ".reads-cache"
	trashDir = ".reads-trash"
)

var packRe = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})\.pack$`)

// keptPath is where the repository's pack lies, below workspaces; repository "": where all of the project's do.
func keptPath(project, repository string) (string, error) {
	if project == "" {
		return "", errors.New("no project")
	}
	sum := sha256.Sum256([]byte(project))
	dir := path.Join(keptDir, hex.EncodeToString(sum[:16]))
	if repository == "" {
		return dir, nil
	}
	owner, name, err := domain.SplitRepository(strings.ToLower(repository))
	if err != nil {
		return "", err
	}
	return path.Join(dir, owner, name), nil
}

// errNotOurs: something else lies where the runner keeps a directory.
var errNotOurs = errors.New("not a directory the runner made")

// openDir opens a directory and nothing else: opening a pipe would wait for ever.
func openDir(root *os.Root, dir string) (*os.File, error) {
	if fi, err := root.Lstat(dir); err != nil {
		return nil, err
	} else if !fi.IsDir() {
		return nil, fmt.Errorf("%s: %w", dir, errNotOurs)
	}
	return root.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
}

// maxListed bounds a directory of the cache: one with more entries is not the runner's, and goes as a whole.
const maxListed = 1000

func listKept(root *os.Root, dir string) ([]fs.DirEntry, error) {
	d, err := openDir(root, dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = d.Close() }()
	es, err := d.ReadDir(maxListed + 1)
	if len(es) > maxListed {
		return nil, fmt.Errorf("%s: %w", dir, errNotOurs)
	}
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return es, err
}

// removeKept takes p out of the cache at once, whatever it holds: it is moved to the trash, which EmptyTrash deletes. Where a
// directory above p is none, that goes instead: nothing is moved or changed through a link.
func removeKept(root *os.Root, p string) error {
	parts := strings.Split(p, "/")
	for i := 1; i <= len(parts); i++ {
		at := path.Join(parts[:i]...)
		fi, err := root.Lstat(at)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return root.Remove(at)
		}
		_ = root.Chmod(at, 0o700) //nolint:gosec // G302: a directory, owner-only
	}
	if fi, err := root.Lstat(trashDir); err == nil && !fi.IsDir() {
		_ = root.Remove(trashDir)
	}
	if err := root.MkdirAll(trashDir, 0o700); err != nil {
		return err
	}
	_ = root.Chmod(trashDir, 0o700) //nolint:gosec // G302: a directory, owner-only
	return root.Rename(p, path.Join(trashDir, strings.ToLower(rand.Text())))
}

// EmptyTrash implements app.ReadCache. It may take long when someone filled the cache with files.
func (s Store) EmptyTrash() error {
	root, err := os.OpenRoot(s.workspaces())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	// The directory itself stays: removeKept may be moving something in.
	if fi, err := root.Lstat(trashDir); err == nil && fi.IsDir() {
		_ = root.Chmod(trashDir, 0o700) //nolint:gosec // G302: a directory, owner-only
	}
	for {
		d, err := openDir(root, trashDir)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case errors.Is(err, errNotOurs):
			return root.Remove(trashDir)
		case err != nil:
			return err
		}
		es, err := d.ReadDir(maxListed)
		_ = d.Close()
		if len(es) == 0 {
			if errors.Is(err, io.EOF) {
				err = nil
			}
			return err
		}
		var errs []error
		for _, e := range es {
			p := path.Join(trashDir, e.Name())
			if root.RemoveAll(p) != nil {
				unseal(root, p)
				errs = append(errs, root.RemoveAll(p))
			}
		}
		if err := errors.Join(errs...); err != nil {
			return err
		}
	}
}

// unseal makes every directory from p down writable, so that they can be deleted.
func unseal(root *os.Root, p string) {
	if fi, err := root.Lstat(p); err != nil || !fi.IsDir() {
		return
	}
	_ = root.Chmod(p, 0o700) //nolint:gosec // G302: a directory, owner-only
	d, err := openDir(root, p)
	if err != nil {
		return
	}
	defer func() { _ = d.Close() }()
	for {
		es, err := d.ReadDir(maxListed)
		for _, e := range es {
			if e.IsDir() {
				unseal(root, path.Join(p, e.Name()))
			}
		}
		if err != nil || len(es) == 0 {
			return
		}
	}
}

// packDepth is how many names the path of a pack has: cache, project, owner, name, file.
const packDepth = 5

// OpenPack implements app.ReadCache.
func (s Store) OpenPack(project, repository string) (app.Kept, error) {
	dir, err := keptPath(project, repository)
	if err != nil {
		return app.Kept{}, err
	}
	root, err := os.OpenRoot(s.workspaces())
	if err != nil {
		return app.Kept{}, err
	}
	defer func() { _ = root.Close() }()
	for i, parts := 1, strings.Split(dir, "/"); i < len(parts); i++ {
		if fi, err := root.Lstat(path.Join(parts[:i]...)); err != nil {
			return app.Kept{}, err
		} else if !fi.IsDir() {
			return app.Kept{}, errNotOurs
		}
	}
	names, err := listKept(root, dir)
	if err != nil {
		return app.Kept{}, err
	}
	for _, e := range names {
		n := e.Name()
		if !packRe.MatchString(n) {
			continue
		}
		p := path.Join(dir, n)
		f, err := root.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0) // a pipe put there must not hold the attempt
		if err != nil {
			return app.Kept{}, err
		}
		fi, err := f.Stat()
		if err != nil || !fi.Mode().IsRegular() || fi.Size() > domain.MaxReadBytes {
			_ = f.Close()
			return app.Kept{}, fmt.Errorf("%s is not a pack the runner keeps", p)
		}
		now := time.Now()
		_ = root.Chtimes(p, now, now)
		return app.Kept{SHA: strings.TrimSuffix(n, ".pack"), Pack: f, Size: fi.Size()}, nil
	}
	return app.Kept{}, fs.ErrNotExist
}

// KeepPack implements app.ReadCache: file moves in, in place of what was kept for the repository.
func (s Store) KeepPack(project, repository, sha, file string) error {
	dir, err := keptPath(project, repository)
	if err != nil {
		return err
	}
	name := sha + ".pack"
	if !packRe.MatchString(name) {
		return fmt.Errorf("not a commit id: %q", sha)
	}
	rel, err := filepath.Rel(s.workspaces(), file)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(s.workspaces())
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := removeKept(root, dir); err != nil {
		return err
	}
	if err := root.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	now := time.Now()
	return errors.Join(root.Chmod(rel, 0o400), root.Chtimes(rel, now, now), root.Rename(rel, path.Join(dir, name)))
}

// ForgetPacks implements app.ReadCache.
func (s Store) ForgetPacks(project, repository string) error {
	dir, err := keptPath(project, repository)
	if err != nil {
		return err
	}
	return s.RemovePack(domain.KeptPack{Path: dir})
}

// KeptPacks implements app.ReadCache.
func (s Store) KeptPacks() ([]domain.KeptPack, error) {
	root, err := os.OpenRoot(s.workspaces())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	var out []domain.KeptPack
	var walk func(p string, depth int) error
	walk = func(p string, depth int) error {
		es, err := listKept(root, p)
		if err != nil {
			return err
		}
		for _, e := range es {
			k := domain.KeptPack{Path: path.Join(p, e.Name())}
			switch {
			case e.IsDir() && depth < packDepth-1:
				if err := walk(k.Path, depth+1); !errors.Is(err, errNotOurs) && !errors.Is(err, fs.ErrPermission) {
					continue // a passing error says nothing about the packs
				}
			case e.Type().IsRegular() && depth == packDepth-1 && packRe.MatchString(e.Name()):
				if fi, err := e.Info(); err == nil {
					k.Size, k.Used = diskSize(fi), fi.ModTime()
				}
			}
			out = append(out, k) // without a time: not ours
		}
		return nil
	}
	switch err := walk(keptDir, 1); {
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case errors.Is(err, errNotOurs):
		return []domain.KeptPack{{Path: keptDir}}, nil
	case err != nil:
		return nil, err
	}
	return out, nil
}

// RemovePack implements app.ReadCache.
// The directories that are empty then go too.
func (s Store) RemovePack(k domain.KeptPack) error {
	p := path.Clean(k.Path)
	if p != keptDir && !strings.HasPrefix(p, keptDir+"/") {
		return fmt.Errorf("%s is not kept for reading", p)
	}
	root, err := os.OpenRoot(s.workspaces())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if !k.Used.IsZero() {
		if fi, err := root.Lstat(p); err == nil && !fi.ModTime().Equal(k.Used) {
			return nil
		}
	}
	if err := removeKept(root, p); err != nil {
		return err
	}
	for d := path.Dir(p); d != "."; d = path.Dir(d) {
		if root.Remove(d) != nil { // only when empty
			break
		}
	}
	return nil
}

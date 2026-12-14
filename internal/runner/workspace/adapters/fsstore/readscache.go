package fsstore

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/platform/sealdir"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// Kept downloads of other repositories (KIN-345): workspaces/.reads-cache/<project>/<owner>/<name>/<commit>.pack, on the
// filesystem of the copies, counted by the space meter with the workspaces. <project> is a digest, owner and name are in
// lower case: no two projects or repositories share a directory on any filesystem. Outside the strict sandbox an agent can
// write here like everywhere the runner's user can, so nothing read here is believed: no link is followed out of
// workspaces, and the git adapter takes only objects the commit named by the remote leads to.

var _ app.ReadCache = Store{}

const keptDir = ".reads-cache"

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

// removeKept deletes p, also out of directories someone made read-only.
func removeKept(root *os.Root, p string) error {
	parts := strings.Split(p, "/")
	for i := 1; i < len(parts); i++ {
		_ = root.Chmod(path.Join(parts[:i]...), 0o700) //nolint:gosec // G302: a directory, owner-only
	}
	return sealdir.RemoveIn(root, p)
}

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
	d, err := root.Open(dir)
	if err != nil {
		return app.Kept{}, err
	}
	names, err := d.Readdirnames(8) // there is one
	_ = d.Close()
	if err != nil {
		return app.Kept{}, err
	}
	for _, n := range names {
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
	return s.RemovePack(dir)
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
	err = fs.WalkDir(root.FS(), keptDir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil && p == keptDir:
			return err
		case err != nil:
			out = append(out, domain.KeptPack{Path: p}) // cannot be listed: not ours
			return nil
		case d.IsDir():
			return nil
		}
		k := domain.KeptPack{Path: p}
		if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() && strings.Count(p, "/") == 4 && packRe.MatchString(d.Name()) {
			k.Size, k.Used = diskSize(fi), fi.ModTime()
		}
		out = append(out, k)
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return out, err
}

// RemovePack implements app.ReadCache.
func (s Store) RemovePack(p string) error {
	if p = path.Clean(p); !strings.HasPrefix(p, keptDir+"/") {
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

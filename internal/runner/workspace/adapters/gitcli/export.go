package gitcli

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/platform/sealdir"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/secfile"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

var _ app.Exporter = (*Git)(nil)

// exportConfig keeps git from interpreting what it writes: no links, no names that mean .git on another filesystem.
var exportConfig = []string{"core.symlinks=false", "core.fileMode=false", "core.autocrlf=false", "core.protectHFS=true",
	"core.protectNTFS=true", "fetch.recurseSubmodules=false", "submodule.recurse=false", "filter.lfs.smudge=", "filter.lfs.process=",
	// What is small on the wire may be huge unpacked: git streams bigger objects instead of reading them whole, and keeps
	// little of the pack in memory.
	"core.bigFileThreshold=1m", "fetch.unpackLimit=1", "transfer.unpackLimit=1", "pack.threads=1", "core.packedGitWindowSize=16m",
	"core.packedGitLimit=64m", "core.deltaBaseCacheLimit=16m"}

// exportAttributes win over the repository's own .gitattributes: files are written byte for byte, through no filter.
const exportAttributes = "* -text -ident -filter !working-tree-encoding\n"

// exportMemory is how much memory one git command on a neighbour's objects may take. A delta can still unfold to far more
// than it downloads; git then fails, and the repository is missing. macOS does not enforce it.
const exportMemory = 256 << 20

// strict keeps at most max bytes and fails the write beyond them, which ends the command (a tree can unfold exponentially).
type strict struct {
	buf  bytes.Buffer
	max  int
	over bool
}

func (s *strict) Write(p []byte) (int, error) {
	if s.buf.Len()+len(p) > s.max {
		s.over = true
		return 0, domain.ErrReadTooLarge
	}
	return s.buf.Write(p)
}

// watchEvery is how often a download's size is measured.
const watchEvery = 250 * time.Millisecond

// Export implements app.Exporter: the files of base's tip are written to dst (which must not exist) through a shallow
// temporary repository in scratch, removed before it returns.
func (g *Git) Export(ctx context.Context, r app.ExportRequest) (app.Exported, error) {
	if _, _, err := domain.SplitRepository(r.Repository); err != nil {
		return app.Exported{}, err
	}
	bounded := *g // every command on the neighbour's objects gets the memory cap
	if bounded.memory = r.Memory; bounded.memory <= 0 {
		bounded.memory = exportMemory
	}
	g = &bounded
	if err := domain.CheckBase(r.Base); err != nil {
		return app.Exported{}, err
	}
	if err := secfile.EnsureDir(filepath.Dir(r.Scratch)); err != nil {
		return app.Exported{}, err
	}
	defer func() { _ = os.RemoveAll(r.Scratch) }()
	if _, err := g.run(ctx, nil, nil, "init", "--bare", "--quiet", "--template=", "--end-of-options", r.Scratch); err != nil {
		return app.Exported{}, err
	}
	const ref = "refs/heads/read"
	if err := g.fetchShallow(ctx, r, ref); err != nil {
		return app.Exported{}, err
	}
	out, err := g.mirrorRun(ctx, r.Scratch, nil, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return app.Exported{}, err
	}
	sha := strings.TrimSpace(string(out))
	if err := checkSHA(sha); err != nil {
		return app.Exported{}, err
	}
	list := &strict{max: maxOutput}
	if err := g.runTo(ctx, nil, list, nil, exportConfig, "--git-dir="+r.Scratch, "ls-tree", "-r", "-z", "-l", "--full-tree",
		"--end-of-options", sha); err != nil {
		if list.over {
			err = domain.ErrReadTooLarge
		}
		return app.Exported{}, err
	}
	tree, err := domain.ParseTree(list.buf.Bytes())
	if err != nil {
		return app.Exported{}, err
	}
	files, size, left, err := domain.Readable(tree)
	if err != nil {
		return app.Exported{}, err
	}
	if err := r.Reserve(size, len(files)); err != nil {
		return app.Exported{}, err
	}
	if err := g.writeFiles(ctx, r, files); err != nil {
		return app.Exported{}, errors.Join(err, sealdir.Remove(r.Dir)) // no half a copy
	}
	return app.Exported{SHA: sha, LeftOut: left}, nil
}

// fetchShallow downloads the tip of the base only, and stops when the download grows over the limit.
func (g *Git) fetchShallow(ctx context.Context, r app.ExportRequest, ref string) error {
	extra, done, err := g.credentials(ctx, r.Token)
	if err != nil {
		return err
	}
	defer done()
	fctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		t := time.NewTicker(watchEvery)
		defer t.Stop()
		for {
			select {
			case <-fctx.Done():
				return
			case <-t.C:
				if err := r.Check(dirSize(r.Scratch)); err != nil {
					stop(err)
					return
				}
			}
		}
	}()
	_, err = g.mirrorRun(fctx, r.Scratch, append(extra, exportConfig...), "fetch", "--quiet", "--depth=1", "--no-tags",
		"--no-write-fetch-head", "--no-recurse-submodules", "--end-of-options", g.URL(r.Repository), "+refs/heads/"+r.Base+":"+ref)
	cause := context.Cause(fctx)
	stop(nil)
	<-watched
	switch {
	case err != nil && cause != nil && ctx.Err() == nil:
		return cause // the download was stopped
	case err != nil:
		return errors.Join(app.ErrFetch, err)
	}
	return r.Check(dirSize(r.Scratch))
}

// writeFiles checks files out into r.Dir through an index that holds nothing else, then makes the copy read-only.
func (g *Git) writeFiles(ctx context.Context, r app.ExportRequest, files []domain.TreeEntry) error {
	info := filepath.Join(r.Scratch, "info")
	if err := os.MkdirAll(info, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(info, "attributes"), []byte(exportAttributes), 0o600); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(r.Dir), 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(r.Dir, 0o700); err != nil {
		return err
	}
	env := []string{"GIT_DIR=" + r.Scratch, "GIT_WORK_TREE=" + r.Dir, "GIT_ATTR_NOSYSTEM=1"}
	if _, err := g.runStdin(ctx, bytes.NewReader(domain.IndexInfo(files)), env, exportConfig, "update-index", "-z", "--index-info"); err != nil {
		return err
	}
	if _, err := g.run(ctx, env, exportConfig, "checkout-index", "--all", "--quiet"); err != nil {
		return err
	}
	return sealdir.Seal(r.Dir)
}

// dirSize sums the file sizes below dir (links are not followed; what vanishes meanwhile does not count).
func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // git removes its temporary files while it runs
		}
		if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
			n += fi.Size()
		}
		return nil
	})
	return n
}

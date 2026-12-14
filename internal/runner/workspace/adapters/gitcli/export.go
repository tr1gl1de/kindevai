package gitcli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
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
	if r.Kept.Pack != nil {
		defer func() { _ = r.Kept.Pack.Close() }()
	}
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
	if r.Kept.Pack != nil {
		e, refused, err := g.exportKept(ctx, &r)
		if err == nil || refused || ctx.Err() != nil {
			return e, err
		}
		if r.Drop != nil { // damaged, tampered with, or not worth it
			r.Drop()
		}
		if err := os.RemoveAll(r.Scratch); err != nil {
			return app.Exported{}, err
		}
	}
	if err := g.initScratch(ctx, r); err != nil {
		return app.Exported{}, err
	}
	sha, err := g.fetchTip(ctx, r)
	if err != nil {
		return app.Exported{}, err
	}
	return g.copyCommit(ctx, r, sha)
}

func (g *Git) initScratch(ctx context.Context, r app.ExportRequest) error {
	_, err := g.run(ctx, nil, nil, "init", "--bare", "--quiet", "--template=", "--end-of-options", r.Scratch)
	return err
}

// Tip implements app.Exporter. The git directory named does not exist, so git reads no repository's configuration.
func (g *Git) Tip(ctx context.Context, repository, base string, tok app.Token) (string, error) {
	if err := domain.ValidRepository(repository); err != nil {
		return "", err
	}
	if err := domain.CheckBase(base); err != nil {
		return "", err
	}
	extra, done, err := g.credentials(ctx, tok)
	if err != nil {
		return "", err
	}
	defer done()
	ref := "refs/heads/" + base
	out, err := g.mirrorRun(ctx, filepath.Join(os.DevNull, "none"), extra, "ls-remote", "--quiet", "--end-of-options", g.URL(repository), ref)
	if err != nil {
		return "", errors.Join(app.ErrFetch, err)
	}
	for line := range strings.Lines(string(out)) { // git matches the end of names: a longer one may come too
		if sha, name, _ := strings.Cut(strings.TrimSpace(line), "\t"); name == ref {
			return sha, checkSHA(sha)
		}
	}
	return "", fmt.Errorf("%w: the remote has no branch %s", app.ErrFetch, base)
}

const readRef = "refs/heads/read"

// keptTimeout bounds reading a kept pack, so that a bad one does not use up the time for downloading.
const keptTimeout = time.Minute

// exportKept is Export with the objects of the kept pack. Any agent outside the strict sandbox may have written that file,
// so only its bytes are used: index-pack reads them once, computes the name of every object from its content and writes a
// pack of its own into the new temporary repository; the pack's index, references and configuration are never kept. What is
// copied is what the remote's tip leads to by those names, so a changed object is a missing one, and the export fails.
// refused: downloading again would not help, the copy is over the attempt's limits.
func (g *Git) exportKept(ctx context.Context, r *app.ExportRequest) (e app.Exported, refused bool, err error) {
	reserve, reserved := r.Reserve, [2]int64{-1, -1}
	r.Reserve = func(size int64, files int) error { // the same files are counted once, also when they are downloaded after all
		if reserved == [2]int64{size, int64(files)} {
			return nil
		}
		err := reserve(size, files)
		if refused = err != nil; !refused {
			reserved = [2]int64{size, int64(files)}
		}
		return err
	}
	if err := errors.Join(checkSHA(r.Tip), checkSHA(r.Kept.SHA), r.Check(r.Kept.Size)); err != nil {
		return app.Exported{}, false, err
	}
	if err := g.initScratch(ctx, *r); err != nil {
		return app.Exported{}, false, err
	}
	ictx, cancel := context.WithTimeout(ctx, keptTimeout)
	defer cancel()
	if _, err := g.runStdin(ictx, r.Kept.Pack, nil, exportConfig, "--git-dir="+r.Scratch, "index-pack", "--stdin",
		"--max-input-size="+strconv.FormatInt(domain.MaxReadBytes, 10)); err != nil {
		return app.Exported{}, false, err
	}
	// The kept commit was downloaded without its parents; git must not look for them.
	if err := os.WriteFile(filepath.Join(r.Scratch, "shallow"), []byte(r.Kept.SHA+"\n"), 0o600); err != nil {
		return app.Exported{}, false, err
	}
	sha, next := r.Tip, *r
	if sha == r.Kept.SHA {
		next.Keep = nil // it is kept
	} else {
		if _, err := g.mirrorRun(ctx, r.Scratch, nil, "update-ref", "--end-of-options", readRef, r.Kept.SHA); err != nil {
			return app.Exported{}, false, err
		}
		if sha, err = g.fetchTip(ctx, *r); err != nil { // what the remote has more than the kept commit
			return app.Exported{}, false, err
		}
	}
	e, err = g.copyCommit(ctx, next, sha)
	return e, refused, err
}

// fetchTip downloads base's tip and returns it.
func (g *Git) fetchTip(ctx context.Context, r app.ExportRequest) (string, error) {
	if err := g.fetchShallow(ctx, r, readRef); err != nil {
		return "", err
	}
	out, err := g.mirrorRun(ctx, r.Scratch, nil, "rev-parse", "--verify", "--end-of-options", readRef+"^{commit}")
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(string(out))
	return sha, checkSHA(sha)
}

// copyCommit writes the files of sha, which the temporary repository holds, and hands its pack over to be kept.
func (g *Git) copyCommit(ctx context.Context, r app.ExportRequest, sha string) (app.Exported, error) {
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
	if r.Keep != nil {
		if pack, err := g.onePack(ctx, r, sha); err == nil { // else the next attempt downloads it again
			r.Keep(sha, pack)
		}
	}
	return app.Exported{SHA: sha, LeftOut: left}, nil
}

// onePack is a pack in the temporary repository with everything sha needs: the one that was downloaded, or a new one made of
// the kept and the downloaded.
func (g *Git) onePack(ctx context.Context, r app.ExportRequest, sha string) (string, error) {
	packs, err := filepath.Glob(filepath.Join(r.Scratch, "objects", "pack", "pack-*.pack"))
	if err != nil || len(packs) == 1 {
		return strings.Join(packs, ""), err
	}
	if err := r.Check(0); err != nil {
		return "", err
	}
	to := filepath.Join(r.Scratch, "kept")
	out, err := g.runStdin(ctx, strings.NewReader(sha+"\n"), nil, exportConfig, "--git-dir="+r.Scratch, "pack-objects", "--revs",
		"--quiet", "--window=0", "--delta-base-offset", to)
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(string(out))
	return to + "-" + name + ".pack", checkSHA(name)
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

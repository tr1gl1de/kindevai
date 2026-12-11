package gitcli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

var _ app.LeakScanner = (*Git)(nil)

// Leaks implements app.LeakScanner (KIN-229): the paths of files the work changed or added from its merge base
// with the base branch (refs/remotes/origin/<base> of the cache) to head whose content is one of files. It stays
// cheap: only blobs whose size equals a listed file's are read, and those are streamed into SHA-256.
func (g *Git) Leaks(ctx context.Context, mirror, base, head string, files []domain.FileDigest) ([]string, error) {
	if len(files) == 0 {
		return nil, nil
	}
	if err := errors.Join(domain.CheckBase(base), checkSHA(head)); err != nil {
		return nil, err
	}
	sizes, sums := map[int64]bool{}, map[string]bool{}
	for _, f := range files {
		sizes[f.Size], sums[strings.ToLower(f.SHA256)] = true, true
	}
	blobs, err := g.changedBlobs(ctx, mirror, base, head)
	if err != nil || len(blobs) == 0 {
		return nil, err
	}
	var list bytes.Buffer
	for id := range blobs {
		list.WriteString(id + "\n")
	}
	out, err := g.runStdin(ctx, &list, nil, nil, "--git-dir="+mirror, "cat-file", "--batch-check=%(objectname) %(objectsize)")
	if err != nil {
		return nil, err
	}
	var leaked []string
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue // "<id> missing": not a blob of this cache
		}
		size, err := strconv.ParseInt(f[1], 10, 64)
		if err != nil || !sizes[size] {
			continue
		}
		h := sha256.New()
		if err := g.runTo(ctx, nil, h, nil, nil, "--git-dir="+mirror, "cat-file", "blob", f[0]); err != nil {
			return nil, err
		}
		if sums[hex.EncodeToString(h.Sum(nil))] {
			leaked = append(leaked, blobs[f[0]]...)
		}
	}
	sort.Strings(leaked)
	return leaked, nil
}

// changedBlobs maps the blob ids head added or changed since its merge base with the base branch to their paths
// (every file of head when the cache has no merge base).
func (g *Git) changedBlobs(ctx context.Context, mirror, base, head string) (map[string][]string, error) {
	ref := "refs/remotes/origin/" + base
	blobs := map[string][]string{}
	mb, err := g.mirrorRun(ctx, mirror, nil, "merge-base", "--end-of-options", ref, head)
	if err != nil {
		out, err := g.mirrorRun(ctx, mirror, nil, "ls-tree", "-r", "-z", "--full-tree", "--end-of-options", head)
		if err != nil {
			return nil, err
		}
		for e := range bytes.SplitSeq(bytes.TrimSuffix(out, []byte{0}), []byte{0}) {
			meta, path, ok := bytes.Cut(e, []byte{'\t'})
			if f := strings.Fields(string(meta)); ok && len(f) == 3 && f[1] == "blob" {
				blobs[f[2]] = append(blobs[f[2]], string(path))
			}
		}
		return blobs, nil
	}
	out, err := g.mirrorRun(ctx, mirror, nil, "diff", "--raw", "-z", "--no-renames", "--no-abbrev", "--no-ext-diff",
		"--no-textconv", "--diff-filter=AMT", "--end-of-options", strings.TrimSpace(string(mb)), head)
	if err != nil {
		return nil, err
	}
	f := bytes.Split(bytes.TrimSuffix(out, []byte{0}), []byte{0})
	if len(f)%2 != 0 {
		return nil, errors.New("malformed git diff --raw output")
	}
	for i := 0; i < len(f); i += 2 {
		meta := strings.Fields(strings.TrimPrefix(string(f[i]), ":"))
		if len(meta) != 5 {
			return nil, fmt.Errorf("malformed git diff --raw entry %q", f[i])
		}
		if meta[1] == "160000" { // a submodule commit, not a blob
			continue
		}
		blobs[meta[3]] = append(blobs[meta[3]], string(f[i+1]))
	}
	return blobs, nil
}

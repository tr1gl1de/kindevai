package gitcli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/tr1gl1de/kindevai/internal/runner/workspace/domain"
)

// ReadSettings reads the files at paths (repository-relative) from commit of the cache (KIN-423): only regular
// blobs (mode 100644/100755) of at most limit bytes are read; a symlink, submodule or tree is reported, never
// followed, and nothing of a worktree is looked at. The result has one entry per path, in order.
func (g *Git) ReadSettings(ctx context.Context, mirror, commit string, paths []string, limit int) ([]domain.SettingsFile, error) {
	if err := checkSHA(commit); err != nil {
		return nil, err
	}
	args := append([]string{"ls-tree", "-z", "-l", "--full-tree", commit, "--"}, paths...)
	out, err := g.mirrorRun(ctx, mirror, nil, args...)
	if err != nil {
		return nil, fmt.Errorf("listing the settings files: %w", err)
	}
	type entry struct {
		mode, typ, oid string
		size           int64
	}
	found := map[string]entry{}
	for rec := range bytes.SplitSeq(out, []byte{0}) {
		meta, path, ok := strings.Cut(string(rec), "\t") // "<mode> <type> <oid> <size>\t<path>"
		f := strings.Fields(meta)
		if !ok || len(f) != 4 {
			continue
		}
		size, _ := strconv.ParseInt(f[3], 10, 64) // "-" for a tree or submodule
		found[path] = entry{mode: f[0], typ: f[1], oid: f[2], size: size}
	}
	files := make([]domain.SettingsFile, 0, len(paths))
	for _, p := range paths {
		e, ok := found[p]
		f := domain.SettingsFile{Path: p, Present: ok}
		switch {
		case !ok:
		case e.typ != "blob" || e.mode != "100644" && e.mode != "100755":
			f.Problem = domain.SettingsNotRegular
		case e.size > int64(limit):
			f.Problem = domain.SettingsTooLarge
		default:
			buf := &limited{max: limit}
			if err := g.runTo(ctx, nil, buf, nil, nil, "--git-dir="+mirror, "cat-file", "blob", e.oid); err != nil || buf.over {
				f.Problem = domain.SettingsUnreadable
				break
			}
			sum := sha256.Sum256(buf.Bytes())
			f.Data, f.SHA256 = bytes.Clone(buf.Bytes()), hex.EncodeToString(sum[:])
		}
		files = append(files, f)
	}
	return files, nil
}

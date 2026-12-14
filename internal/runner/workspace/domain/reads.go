package domain

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// The project's other repositories an attempt may read (KIN-329, KB KIN-A-21). The agent gets a plain copy of one commit's
// files: no .git, so no remote, git config, hooks or history; no links, which could lead elsewhere; no submodules; no
// executable bits; and none of the files an AI CLI loads by itself. Everything in the copy is untrusted data.

// Limits of the copies. They come on top of the free space every workspace needs.
const (
	MaxReadBytes      = 512 << 20 // one repository: its files, and separately what is downloaded for them
	MaxReadTotalBytes = 1 << 30   // all repositories of one attempt
	MaxReadFiles      = 100_000   // one repository
	MaxReadTotalFiles = 200_000   // all repositories of one attempt
)

// What a runner keeps of the repositories it copied, so that the next attempt downloads only what changed (KIN-345): the pack
// git downloaded, per project and repository. It takes its place out of the free space workspaces need: it goes first.
const (
	MaxKeptBytes = 2 << 30             // all of them together
	MaxKeptAge   = 14 * 24 * time.Hour // since it was last used
)

// KeptPack is one kept download. Used is when an attempt used it last; zero: it is not one of ours and goes.
type KeptPack struct {
	Path string // below the store's directory
	Size int64
	Used time.Time
}

// ExpiredPacks splits ps into what must go now (too old, or over the limit of all together; the longest unused first) and the rest,
// the longest unused first. A time in the future counts as unknown: the files lie where an agent outside the strict sandbox
// may write.
func ExpiredPacks(ps []KeptPack, now time.Time) (expired, rest []KeptPack) {
	var total int64
	for _, p := range ps {
		if p.Used.Before(now.Add(-MaxKeptAge)) || p.Used.After(now.Add(time.Hour)) {
			expired = append(expired, p)
			continue
		}
		total += p.Size
		rest = append(rest, p)
	}
	slices.SortStableFunc(rest, func(a, b KeptPack) int { return a.Used.Compare(b.Used) })
	for len(rest) > 0 && total > MaxKeptBytes {
		total -= rest[0].Size
		expired, rest = append(expired, rest[0]), rest[1:]
	}
	return expired, rest
}

var (
	// ErrReadTooLarge: the repository is over the limits.
	ErrReadTooLarge = errors.New("the repository is too large to copy for reading")
	// ErrReadNoSpace: fetching it would leave less free disk than a workspace needs.
	ErrReadNoSpace = errors.New("not enough free disk space to copy the repository for reading")
)

// TreeEntry is one entry of a commit's tree.
type TreeEntry struct {
	Mode string
	Type string
	SHA  string
	Size int64
	Path string
}

// ParseTree parses `git ls-tree -r -z -l`.
func ParseTree(out []byte) ([]TreeEntry, error) {
	var es []TreeEntry
	for rec := range bytes.SplitSeq(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		meta, path, ok := strings.Cut(string(rec), "\t")
		f := strings.Fields(meta)
		if !ok || path == "" || len(f) != 4 {
			return nil, errors.New("malformed git ls-tree output")
		}
		e := TreeEntry{Mode: f[0], Type: f[1], SHA: f[2], Path: path}
		if f[3] != "-" {
			n, err := strconv.ParseInt(f[3], 10, 64)
			if err != nil || n < 0 {
				return nil, errors.New("malformed git ls-tree output")
			}
			e.Size = n
		}
		es = append(es, e)
	}
	return es, nil
}

// What an AI CLI reads as its own instructions or settings, wherever it lies, and HEAD, without which no directory of the
// copy can pass for a bare git repository (whose config git would obey). Compared without case: macOS ignores it.
var (
	unreadableNames = append(slices.Clone(instructionNames), "GEMINI.md", ".mcp.json", "HEAD")
	unreadableDirs  = []string{".git", ".claude", ".codex", ".agents", ".gemini", ".cursor"}
)

// containsFold compares s as the least strict filesystem would find it: without case, characters HFS+ ignores, and what
// Windows drops at the end of a name or takes for a stream (the data directory may lie on a Windows drive under WSL).
func containsFold(list []string, s string) bool {
	s = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s)
	s, _, _ = strings.Cut(s, ":")
	s = strings.TrimRight(s, " .")
	return slices.ContainsFunc(list, func(x string) bool { return strings.EqualFold(x, s) })
}

// Readable are the regular files of a tree that the copy holds; leftOut counts the rest. ErrReadTooLarge when they are over
// the limits of one repository.
func Readable(tree []TreeEntry) (files []TreeEntry, size int64, leftOut int, err error) {
	for _, e := range tree {
		parts := strings.Split(e.Path, "/")
		if e.Type != "blob" || e.Mode != "100644" && e.Mode != "100755" || containsFold(unreadableNames, parts[len(parts)-1]) ||
			slices.ContainsFunc(parts, func(p string) bool { return containsFold(unreadableDirs, p) }) {
			leftOut++
			continue
		}
		files = append(files, e)
		if size += e.Size; size > MaxReadBytes || len(files) > MaxReadFiles {
			return nil, 0, 0, fmt.Errorf("%w: more than %d MiB or %d files", ErrReadTooLarge, MaxReadBytes>>20, MaxReadFiles)
		}
	}
	return files, size, leftOut, nil
}

// IndexInfo is the input of `git update-index -z --index-info` for files, every one a plain file that cannot be executed.
func IndexInfo(files []TreeEntry) []byte {
	var b bytes.Buffer
	for _, e := range files {
		fmt.Fprintf(&b, "100644 %s\t%s\x00", e.SHA, e.Path)
	}
	return b.Bytes()
}

// PlainDir reports a directory whose path can be named in a CLI's permission rules (which read wildcards).
func PlainDir(p string) bool {
	return strings.HasPrefix(p, "/") && !strings.ContainsAny(p, "*?[]{}()!\\\"'`,") &&
		!strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

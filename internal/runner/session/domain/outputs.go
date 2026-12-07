package domain

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Agent artifacts on the runner (KIN-132, KB KIN-A-29): every CLI attempt that may write gets an outbox,
// <state dir>/OutputsDir (0700, outside the worktree, named to the CLI in $KINDEV_OUTPUTS and in its prompt). What
// the agent leaves there is untrusted: after the CLI exited `ai-runner agent-exec --collect` (inside the attempt's
// sandbox when it has one) takes only regular files and directories, never following a link, packs each top-level
// directory into a zip and writes the result into CollectedDir with a manifest; the runner re-checks every file
// before it uploads it to the Control Plane.

// Outbox names in the attempt's state directory, and the CLI's variable naming the outbox.
const (
	OutputsDir        = "outputs"
	CollectedDir      = "outputs.collected"
	CollectedManifest = "manifest.json"
	OutputsEnv        = "KINDEV_OUTPUTS"
)

// OutputLimits bound what an attempt returns. Files and bytes mirror the Control Plane's defaults (KIN-131);
// Entries and Depth bound a directory packed into a zip; Disk bounds the outbox on disk while the attempt runs
// (the watchdog stops the attempt beyond it) and what a directory may hold before it is packed.
type OutputLimits struct {
	Files     int
	FileBytes int64
	Bytes     int64
	Entries   int
	Depth     int
	Disk      int64
}

// DefaultOutputLimits are the runner's limits.
func DefaultOutputLimits() OutputLimits {
	return OutputLimits{Files: 20, FileBytes: 50 << 20, Bytes: 50 << 20, Entries: 10_000, Depth: 32, Disk: 256 << 20}
}

// Why an entry of the outbox is not returned.
const (
	SkipSymlink     = "symlink"
	SkipHardlink    = "hardlink"
	SkipSpecial     = "not a regular file or directory"
	SkipName        = "invalid name"
	SkipTooLarge    = "too large"
	SkipAttempt     = "the attempt's total size limit is reached"
	SkipTooMany     = "too many files"
	SkipEntries     = "too many entries in the directory"
	SkipDepth       = "directory nested too deep"
	SkipUnreadable  = "unreadable"
	SkipChanged     = "changed while it was collected"
	SkipEmpty       = "empty"
	MaxSkipsListed  = 50
	MaxOutputName   = 255
	MaxManifestSize = 1 << 20
)

// OutputFile is one collected file: Name is what the user sees (the top-level name, ".zip" added to a directory's),
// File its file in CollectedDir.
type OutputFile struct {
	Name   string `json:"name"`
	File   string `json:"file"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// OutputSkip is an entry that is not returned and why (Name is the outbox path, sanitized).
type OutputSkip struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// Collected is CollectedManifest: what the collection took and skipped (at most MaxSkipsListed skips listed,
// MoreSkipped counts the rest).
type Collected struct {
	Files       []OutputFile `json:"files"`
	Skipped     []OutputSkip `json:"skipped,omitempty"`
	MoreSkipped int          `json:"moreSkipped,omitempty"`
}

// Skip records a skipped entry.
func (c *Collected) Skip(name, reason string) {
	if len(c.Skipped) >= MaxSkipsListed {
		c.MoreSkipped++
		return
	}
	c.Skipped = append(c.Skipped, OutputSkip{Name: DisplayOutputName(name), Reason: reason})
}

// collectedFileRe is the name of a file in CollectedDir.
var collectedFileRe = regexp.MustCompile(`^[0-9]{3}$`)

// CollectedFileName is the i-th file's name in CollectedDir.
func CollectedFileName(i int) string { return fmt.Sprintf("%03d", i) }

// Check validates a manifest read back from disk (it was written where the agent can write): file names, display
// names, sizes and digests are bounded.
func (c Collected) Check(lim OutputLimits) error {
	if len(c.Files) > lim.Files || len(c.Skipped) > MaxSkipsListed || c.MoreSkipped < 0 {
		return bad("outputs manifest")
	}
	seen := map[string]bool{}
	for _, f := range c.Files {
		if !collectedFileRe.MatchString(f.File) || seen[f.File] || !ValidOutputName(f.Name) || f.Size <= 0 ||
			f.Size > lim.FileBytes || !sha256Re.MatchString(f.SHA256) {
			return bad("outputs manifest")
		}
		seen[f.File] = true
	}
	return nil
}

// ValidOutputName: a single path component that is valid UTF-8, at most MaxOutputName bytes, without control
// characters and not "." or "..".
func ValidOutputName(n string) bool {
	return n != "" && n != "." && n != ".." && len(n) <= MaxOutputName && utf8.ValidString(n) &&
		!strings.ContainsFunc(n, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '/' || r == '\\' })
}

// DisplayOutputName makes an untrusted outbox path safe to show: control characters replaced, length bounded.
func DisplayOutputName(n string) string {
	n = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == utf8.RuneError {
			return '?'
		}
		return r
	}, strings.ToValidUTF8(n, "?"))
	return Truncate(n, MaxOutputName)
}

// OutputsPrompt tells the CLI where to put the files it returns to the user.
func OutputsPrompt(dir string, lim OutputLimits) string {
	return fmt.Sprintf("\n## Returning files\nTo return files to the user (a report, an export, an image), write them to $%s "+
		"(%s, outside the repository). Each top-level file there is returned as it is; each top-level directory is "+
		"returned as a zip archive of it. At most %d files and %d MiB in total; links, special files and anything "+
		"larger are skipped. Do not put secrets there.\n", OutputsEnv, dir, lim.Files, lim.Bytes>>20)
}

// ReturnedOutput is one artifact the Control Plane stored.
type ReturnedOutput struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// OutputsResult is what became of an attempt's collected files, kept in its journal record while they are uploaded:
// Handled files of the manifest are done (a restarted runner goes on after them), Done once all are; Lost says why
// none (more) could be returned.
type OutputsResult struct {
	Returned    []ReturnedOutput `json:"returned,omitempty"`
	Skipped     []OutputSkip     `json:"skipped,omitempty"`
	MoreSkipped int              `json:"moreSkipped,omitempty"`
	Lost        string           `json:"lost,omitempty"`
	Handled     int              `json:"handled,omitempty"`
	Done        bool             `json:"done,omitempty"`
}

// Skip records a file that was not returned.
func (r *OutputsResult) Skip(name, reason string) {
	if len(r.Skipped) >= MaxSkipsListed {
		r.MoreSkipped++
		return
	}
	r.Skipped = append(r.Skipped, OutputSkip{Name: DisplayOutputName(name), Reason: reason})
}

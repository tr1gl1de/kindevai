package domain

import (
	"path/filepath"
	"slices"
	"strings"
)

// SDKSet is what an attempt got of the step tools (go, node, …) before its CLI starts: the directories that go on
// the CLI's PATH and the SDKs of the runner's data directory it runs with. Everything in it is the runner's own
// finding: a task names no directory, no version source and no download.
type SDKSet struct {
	// PathDirs go on the CLI's PATH after the adapter's own, in this order.
	PathDirs []string
	// Installed are the SDKs of the runner's data directory the attempt runs with, installed for it or reused.
	Installed []SDKInstalled
}

// SDKInstalled is one SDK of the runner's data directory: strict version, the official host it came from and the
// verified checksum of its archive. Reused: nothing was downloaded for this attempt.
type SDKInstalled struct {
	SDK, Version, Source, SHA256 string
	Reused                       bool
}

// MaxPathDirs bounds the directories added to a CLI's PATH.
const MaxPathDirs = 32

// PathWith is the PATH value path with dirs after it: only clean absolute directories without the list separator,
// each once, none that path already has, at most MaxPathDirs.
func PathWith(path string, dirs []string) string {
	have := filepath.SplitList(path)
	added := 0
	for _, d := range dirs {
		if added == MaxPathDirs {
			break
		}
		if !filepath.IsAbs(d) || filepath.Clean(d) != d || strings.ContainsRune(d, filepath.ListSeparator) || slices.Contains(have, d) {
			continue
		}
		have = append(have, d)
		added++
	}
	return strings.Join(have, string(filepath.ListSeparator))
}

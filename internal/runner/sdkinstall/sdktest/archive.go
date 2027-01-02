// Package sdktest builds what the official sources of the SDKs serve, for tests: archives shaped like Go's and
// Node's (their commands are shell scripts that print the version) and a server that plays go.dev and nodejs.org.
package sdktest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

// Entry is one entry of an archive. Type is a tar type flag (0: a regular file); Mode 0 means 0644, or 0755 for a
// directory.
type Entry struct {
	Name string
	Type byte
	Body string
	Link string
	Mode int64
	// Size overrides the size in the header (a header that lies).
	Size int64
}

// Script is a command that prints out.
func Script(out string) string { return "#!/bin/sh\necho '" + out + "'\n" }

// Entries are the entries of the release's archive as its official source builds it: one top directory, the
// commands in bin/, Node's npm and npx as links into lib/.
func Entries(rel domain.Release) []Entry {
	top := rel.Top() + "/"
	es := []Entry{{Name: top, Type: tar.TypeDir}, {Name: top + "bin/", Type: tar.TypeDir}}
	if rel.SDK == domain.SDKNode {
		return append(es,
			Entry{Name: top + "bin/node", Body: Script(rel.Tag()), Mode: 0o755},
			Entry{Name: top + "lib/node_modules/npm/bin/npm-cli.js", Body: "#!/usr/bin/env node\n", Mode: 0o755},
			Entry{Name: top + "lib/node_modules/npm/bin/npx-cli.js", Body: "#!/usr/bin/env node\n", Mode: 0o755},
			Entry{Name: top + "lib/node_modules/npm/package.json", Body: "{}\n"},
			Entry{Name: top + "bin/npm", Type: tar.TypeSymlink, Link: "../lib/node_modules/npm/bin/npm-cli.js"},
			Entry{Name: top + "bin/npx", Type: tar.TypeSymlink, Link: "../lib/node_modules/npm/bin/npx-cli.js"},
			Entry{Name: top + "LICENSE", Body: "license\n"},
		)
	}
	return append(es,
		Entry{Name: top + "bin/go", Body: Script("go version " + rel.Tag() + " " + rel.Platform.OS + "/" + rel.Platform.Arch), Mode: 0o755},
		Entry{Name: top + "bin/gofmt", Body: Script("gofmt"), Mode: 0o755},
		Entry{Name: top + "VERSION", Body: rel.Tag() + "\n"},
		Entry{Name: top + "src/fmt/print.go", Body: "package fmt\n"},
	)
}

// Tar is a .tar.gz of the entries.
func Tar(t testing.TB, entries []Entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: e.Name, Typeflag: e.Type, Linkname: e.Link, Mode: e.Mode, Size: int64(len(e.Body))}
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Mode == 0 {
			h.Mode = 0o644
			if h.Typeflag == tar.TypeDir {
				h.Mode = 0o755
			}
		}
		if h.Typeflag != tar.TypeReg {
			h.Size = 0
		}
		if e.Size != 0 {
			h.Size = e.Size
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatalf("tar header %s: %v", e.Name, err)
		}
		if h.Typeflag == tar.TypeReg && e.Size == 0 {
			if _, err := tw.Write([]byte(e.Body)); err != nil {
				t.Fatalf("tar body %s: %v", e.Name, err)
			}
		}
	}
	// A header that lies about its size leaves the writer unbalanced: what was written so far is the archive.
	_ = tw.Close()
	if err := gz.Close(); err != nil {
		t.Fatalf("gzip: %v", err)
	}
	return buf.Bytes()
}

// Archive is the release's archive.
func Archive(t testing.TB, rel domain.Release) []byte { return Tar(t, Entries(rel)) }

// Sum is the hex SHA-256 of b.
func Sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

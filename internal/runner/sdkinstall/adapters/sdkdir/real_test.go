//go:build unix

package sdkdir

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

// listed rebuilds a real archive from its listing in testdata/listings: every entry of the official archive as
// archive/tar reads it (type flag, mode, size, name, link target, tab-separated), in the archive's order, without
// the files' contents. It also returns the number of entries and the bytes the real archive unpacks to.
func listed(t *testing.T, file string) (archive []byte, entries int, unpacked int64) {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "listings", file+".tsv.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	sc := bufio.NewScanner(zr)
	for sc.Scan() {
		c := strings.Split(sc.Text(), "\t")
		if len(c) != 5 || len(c[0]) != 1 {
			t.Fatalf("%s: line %q", file, sc.Text())
		}
		mode, err1 := strconv.ParseInt(c[1], 8, 64)
		size, err2 := strconv.ParseInt(c[2], 10, 64)
		if err1 != nil || err2 != nil {
			t.Fatalf("%s: line %q", file, sc.Text())
		}
		entries++
		unpacked += size
		if err := tw.WriteHeader(&tar.Header{Typeflag: c[0][0], Mode: mode, Name: c[3], Linkname: c[4]}); err != nil {
			t.Fatalf("%s: %s: %v", file, c[3], err)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), entries, unpacked
}

// The official archives are acceptable as they are: every entry of Go 1.27.5 and of the latest Node of each
// long-term support line (20, 22, 24, 26; Linux's and macOS's tar) is a directory, a regular file or one of the
// release's own links with exactly its target, and the whole stays inside the bounds of an install. The closed
// list of links (domain.Release.Links) is therefore the real one: bin/npm, bin/npx and, up to Node 24,
// bin/corepack; npm's own node_modules/.bin holds no links in the archive.
func TestTheOfficialArchivesAreAcceptable(t *testing.T) {
	t.Parallel()
	node := func(major, minor, patch int, pf domain.Platform) domain.Release {
		return domain.Release{SDK: domain.SDKNode, Version: protocol.Version{Major: major, Minor: minor, Patch: patch}, Platform: pf}
	}
	for _, c := range []struct {
		rel   domain.Release
		links []string
	}{
		{go1275, nil},
		{node(20, 20, 2, linux), []string{"bin/corepack", "bin/npm", "bin/npx"}},
		{node(22, 24, 0, linux), []string{"bin/corepack", "bin/npm", "bin/npx"}},
		{node(24, 24, 0, linux), []string{"bin/corepack", "bin/npm", "bin/npx"}},
		{node(26, 15, 1, linux), []string{"bin/npm", "bin/npx"}},
		{node(26, 15, 1, domain.Platform{OS: "darwin", Arch: "arm64"}), []string{"bin/npm", "bin/npx"}},
	} {
		file := strings.TrimSuffix(c.rel.File(), ".tar.gz")
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			archive, entries, unpacked := listed(t, file)
			if entries < 1000 || entries > domain.MaxFiles/2 || unpacked > domain.MaxUnpacked/2 {
				t.Fatalf("%d entries, %d bytes: the bounds are %d and %d", entries, unpacked, domain.MaxFiles, domain.MaxUnpacked)
			}
			d := newDir(t)
			s, err := d.Begin(t.Context(), c.rel)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err := s.Write(archive); err != nil {
				t.Fatal(err)
			}
			if err := s.Unpack(t.Context(), c.rel); err != nil {
				t.Fatalf("the official archive is refused: %v", err)
			}
			for _, name := range c.links {
				p := filepath.Join(s.tree(), filepath.FromSlash(name))
				target, err := os.Readlink(p)
				if err != nil || target != c.rel.Links()[name] {
					t.Errorf("%s: link to %q, %v", name, target, err)
				}
				if fi, err := os.Stat(p); err != nil || !fi.Mode().IsRegular() {
					t.Errorf("%s leads nowhere: %v", name, err)
				}
			}
			if len(c.links) == 2 {
				if _, err := os.Lstat(filepath.Join(s.tree(), "bin", "corepack")); err == nil {
					t.Error("Node 26 brought corepack")
				}
			}
		})
	}
}

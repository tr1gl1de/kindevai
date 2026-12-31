package official_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/adapters/official"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

// realSums are SHASUMS256.txt and its .sig of real Node releases, as nodejs.org/dist serves them (testdata/shasums,
// December 2026): the first and the latest release each of the ten keys signed inside the allowed range, the latest
// release of every long-term support line, and the releases whose keys changed after they signed (below).
func realSums(t *testing.T) map[string][2][]byte {
	t.Helper()
	files, err := filepath.Glob("testdata/shasums/*.txt")
	if err != nil || len(files) < 20 {
		t.Fatalf("testdata/shasums: %d files, %v", len(files), err)
	}
	out := map[string][2][]byte{}
	for _, f := range files {
		sums, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		sig, err := os.ReadFile(f + ".sig")
		if err != nil {
			t.Fatal(err)
		}
		out[strings.TrimSuffix(filepath.Base(f), ".txt")] = [2][]byte{sums, sig}
	}
	return out
}

// Regression: every real release verifies against the pinned keys. A key used to be judged as of the moment it
// signed, and the library then refuses a key whose self-signature is newer than the release: 74 of the 180 releases
// since Node 20, among them
//   - v22.18.0 and v24.13.1: signed by 5BE8A3F6… between its creation and the self-signature it got in March 2026;
//   - v20.7.0 and v20.19.1: signed by a subkey of A363A499… that expired in June 2025, a day before the primary
//     key's self-signature was renewed, so no single moment has both valid.
func TestRealNodeReleasesVerify(t *testing.T) {
	t.Parallel()
	keys, err := official.ReleaseKeys()
	if err != nil {
		t.Fatal(err)
	}
	real := realSums(t)
	for _, must := range []string{"v20.0.0", "v20.7.0", "v20.19.1", "v20.20.2", "v22.18.0", "v22.24.0", "v24.13.1", "v24.24.0", "v26.15.1"} {
		if _, ok := real[must]; !ok {
			t.Fatalf("testdata/shasums has no %s", must)
		}
	}
	for tag, f := range real {
		t.Run(tag, func(t *testing.T) {
			t.Parallel()
			sums, sig := f[0], f[1]
			if err := official.Verify(keys, sums, sig, time.Now()); err != nil {
				t.Fatalf("the real SHASUMS256.txt of Node %s is refused: %v", tag, err)
			}
			// What the installer asks for is in it, under the name the domain computes.
			v, ok := protocol.ParseVersion(strings.TrimPrefix(tag, "v"))
			if !ok {
				t.Fatalf("%s is not a version", tag)
			}
			for _, pf := range []domain.Platform{{OS: "linux", Arch: "amd64"}, {OS: "linux", Arch: "arm64"}, {OS: "darwin", Arch: "arm64"}} {
				name := domain.Release{SDK: domain.SDKNode, Version: v, Platform: pf}.File()
				if !bytes.Contains(sums, []byte("  "+name+"\n")) {
					t.Errorf("SHASUMS256.txt of %s has no %s", tag, name)
				}
			}
			// The same signature over another list of checksums, and one dated after "now", are refused.
			forged := bytes.Replace(sums, []byte("a"), []byte("b"), 1)
			if bytes.Equal(forged, sums) || official.Verify(keys, forged, sig, time.Now()) == nil {
				t.Error("a changed SHASUMS256.txt was accepted with the real signature")
			}
			if official.Verify(keys, sums, sig, official.OldestNodeSignature) == nil {
				t.Error("a signature from the future was accepted")
			}
		})
	}
}

// Node's official builds for musl (Alpine) on x64 are on nodejs.org/dist since August 2026 (26.8, 24.20, 22.23.3),
// under the name the domain computes; there is none for arm64. A version before them has no such file: the index
// does not list the build, and the install ends with the code "version".
func TestRealNodeReleasesForMusl(t *testing.T) {
	t.Parallel()
	real := realSums(t)
	musl := func(tag, arch string) bool {
		v, _ := protocol.ParseVersion(strings.TrimPrefix(tag, "v"))
		rel := domain.Release{SDK: domain.SDKNode, Version: v, Platform: domain.Platform{OS: "linux", Arch: arch, Musl: true}}
		return bytes.Contains(real[tag][0], []byte("  "+rel.File()+"\n"))
	}
	for _, tag := range []string{"v22.24.0", "v24.24.0", "v26.15.1"} {
		if !musl(tag, "amd64") {
			t.Errorf("%s has no musl build for x64", tag)
		}
		if musl(tag, "arm64") {
			t.Errorf("%s has a musl build for arm64: domain.Spec.Supports refuses it", tag)
		}
	}
	if musl("v20.20.2", "amd64") {
		t.Error("v20.20.2 has a musl build")
	}
}

package sdktest

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"
	"github.com/ProtonMail/go-crypto/openpgp/packet"

	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
)

// Source plays the official sources on one TLS server: go.dev below /dl/ (its files are redirected to
// /dl-files/, as go.dev redirects to dl.google.com) and nodejs.org below /dist/, whose SHASUMS256.txt is signed by
// Key. Tests add releases, replace what a path answers and count the requests.
type Source struct {
	Srv *httptest.Server
	// Key signs SHASUMS256.txt: the "release key" a client of this source pins.
	Key *openpgp.Entity

	mu       sync.Mutex
	goIndex  []map[string]any
	nodeIdx  []map[string]any
	sums     map[string][]string // Node tag → lines of SHASUMS256.txt
	bodies   map[string][]byte   // path → body
	handlers map[string]http.HandlerFunc
	hits     map[string]int
}

// SignedAt is when the test key was made and signs.
var SignedAt = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

// NewKey is a signing key made at SignedAt that lives for lifetime (0: for ever).
func NewKey(t testing.TB, lifetime time.Duration) *openpgp.Entity {
	t.Helper()
	return NewKeyAt(t, SignedAt, lifetime)
}

// NewKeyAt is a signing key made at made that lives for lifetime (0: for ever).
func NewKeyAt(t testing.TB, made time.Time, lifetime time.Duration) *openpgp.Entity {
	t.Helper()
	e, err := openpgp.NewEntity("Test Releaser", "", "releaser@example.invalid", &packet.Config{
		Algorithm: packet.PubKeyAlgoEdDSA, Time: func() time.Time { return made },
		KeyLifetimeSecs: uint32(lifetime / time.Second), //nolint:gosec // G115: a test's small number
	})
	if err != nil {
		t.Fatalf("making a signing key: %v", err)
	}
	return e
}

// Sign is the detached binary signature of b by key, made at SignedAt.
func Sign(t testing.TB, key *openpgp.Entity, b []byte) []byte {
	t.Helper()
	return SignAt(t, key, b, SignedAt)
}

// SignAt is the detached binary signature of b by key that says it was made at at.
func SignAt(t testing.TB, key *openpgp.Entity, b []byte, at time.Time) []byte {
	t.Helper()
	var sig bytes.Buffer
	if err := openpgp.DetachSign(&sig, key, bytes.NewReader(b), &packet.Config{Time: func() time.Time { return at }}); err != nil {
		t.Fatalf("signing: %v", err)
	}
	return sig.Bytes()
}

// NewSource starts the server; it stops with the test.
func NewSource(t testing.TB) *Source {
	t.Helper()
	s := &Source{Key: NewKey(t, 0), sums: map[string][]string{}, bodies: map[string][]byte{}, handlers: map[string]http.HandlerFunc{}, hits: map[string]int{}}
	s.Srv = httptest.NewTLSServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Srv.Close)
	return s
}

// Host is the server's host:port, the one "official host" of this source.
func (s *Source) Host() string { return strings.TrimPrefix(s.Srv.URL, "https://") }

// GoBase and NodeBase are the addresses a client is pointed at.
func (s *Source) GoBase() string   { return s.Srv.URL + "/dl/" }
func (s *Source) NodeBase() string { return s.Srv.URL + "/dist/" }

func (s *Source) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.hits[r.URL.Path]++
	h := s.handlers[r.URL.Path]
	body, ok := s.bodies[r.URL.Path]
	var index any
	switch r.URL.Path {
	case "/dl/":
		index = s.goIndex
	case "/dist/index.json":
		index = s.nodeIdx
	}
	s.mu.Unlock()
	switch {
	case h != nil:
		h(w, r)
	case ok:
		_, _ = w.Write(body)
	case index != nil:
		_ = json.NewEncoder(w).Encode(index)
	case strings.HasPrefix(r.URL.Path, "/dl/"):
		http.Redirect(w, r, "/dl-files/"+strings.TrimPrefix(r.URL.Path, "/dl/"), http.StatusFound) //nolint:gosec // G710: a test server redirecting to itself
	default:
		http.NotFound(w, r)
	}
}

// Add publishes the release with the archive of Entries and returns the archive. stable: a Go release that is not
// a candidate, a Node release of a long-term support line.
func (s *Source) Add(t testing.TB, rel domain.Release, stable bool) []byte {
	t.Helper()
	archive := Archive(t, rel)
	s.AddArchive(t, rel, stable, archive)
	return archive
}

// AddArchive publishes the release with the given archive and its true checksum.
func (s *Source) AddArchive(t testing.TB, rel domain.Release, stable bool, archive []byte) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if rel.SDK == domain.SDKNode {
		var lts any = false
		if stable {
			lts = "Testium"
		}
		s.nodeIdx = append(s.nodeIdx, map[string]any{"version": rel.Tag(), "lts": lts, "files": []string{"headers", rel.IndexKey(), "src"}})
		s.sums[rel.Tag()] = append(s.sums[rel.Tag()], Sum(archive)+"  "+rel.File(), Sum([]byte("xz"))+"  "+strings.TrimSuffix(rel.File(), ".gz")+".xz")
		sums := []byte(strings.Join(s.sums[rel.Tag()], "\n") + "\n")
		dir := "/dist/" + rel.Tag() + "/"
		s.bodies[dir+"SHASUMS256.txt"] = sums
		s.bodies[dir+"SHASUMS256.txt.sig"] = Sign(t, s.Key, sums)
		s.bodies[dir+rel.File()] = archive
		return
	}
	file := map[string]any{"filename": rel.File(), "os": rel.Platform.OS, "arch": rel.Platform.Arch, "kind": "archive", "sha256": Sum(archive), "size": len(archive)}
	listed := false
	for _, r := range s.goIndex {
		if r["version"] == rel.Tag() {
			r["files"] = append(r["files"].([]map[string]any), file)
			listed = true
		}
	}
	if !listed {
		s.goIndex = append(s.goIndex, map[string]any{"version": rel.Tag(), "stable": stable, "files": []map[string]any{
			{"filename": rel.Tag() + ".src.tar.gz", "kind": "source", "sha256": Sum([]byte("src"))}, file,
		}})
	}
	s.bodies["/dl-files/"+rel.File()] = archive
}

// ArchivePath is the path the release's archive is finally served at; SumsPath that of Node's SHASUMS256.txt.
func (s *Source) ArchivePath(rel domain.Release) string {
	if rel.SDK == domain.SDKNode {
		return "/dist/" + rel.Tag() + "/" + rel.File()
	}
	return "/dl-files/" + rel.File()
}

// SumsPath is the path of the Node release's SHASUMS256.txt.
func (s *Source) SumsPath(rel domain.Release) string { return "/dist/" + rel.Tag() + "/SHASUMS256.txt" }

// Set makes path answer body.
func (s *Source) Set(path string, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bodies[path] = body
}

// Body is what path answers.
func (s *Source) Body(path string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bodies[path]
}

// Handle makes h answer path.
func (s *Source) Handle(path string, h http.HandlerFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handlers[path] = h
}

// Hits is the number of requests for path.
func (s *Source) Hits(path string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits[path]
}

// Requests is the number of all requests.
func (s *Source) Requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, c := range s.hits {
		n += c
	}
	return n
}

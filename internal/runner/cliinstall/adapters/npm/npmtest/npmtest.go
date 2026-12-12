// Package npmtest is a fake npm registry for tests: signed packages with a key of its own over TLS.
package npmtest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/adapters/npm"
)

// KeyID is the fake registry's signing key.
const KeyID = "SHA256:test"

// Entry is a file of a package; its Name is below "package/" unless Raw.
type Entry struct {
	Name string
	Body string
	Mode int64
	Type byte // tar.TypeReg when zero
	Link string
	Raw  bool
}

// Registry is the fake. Change its fields only through its methods.
type Registry struct {
	*httptest.Server
	key *ecdsa.PrivateKey

	mu    sync.Mutex
	files map[string][]byte // answers by request path
	paths []string          // requested
}

// New starts one, closed with the test.
func New(t testing.TB) *Registry {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r := &Registry{key: key, files: map[string][]byte{}}
	r.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		r.mu.Lock()
		p := q.URL.EscapedPath()
		b, ok := r.files[p]
		r.paths = append(r.paths, p)
		r.mu.Unlock()
		if !ok {
			http.NotFound(w, q)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(r.Close)
	return r
}

// Client asks this registry and trusts its key.
func (r *Registry) Client() *npm.Client {
	der, _ := x509.MarshalPKIXPublicKey(&r.key.PublicKey)
	return &npm.Client{Base: r.URL, Keys: map[string]string{KeyID: base64.StdEncoding.EncodeToString(der)},
		HTTP: npm.HTTPClient(r.Server.Client().Transport)}
}

// Set answers path (escaped) with body.
func (r *Registry) Set(p string, body []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.files[p] = body
}

// Requests are the paths asked for so far.
func (r *Registry) Requests() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.paths...)
}

// Tag sets the dist-tags of a package.
func (r *Registry) Tag(name string, tags map[string]string) {
	b, _ := json.Marshal(tags)
	r.Set("/-/package/"+strings.ReplaceAll(name, "/", "%2F")+"/dist-tags", b)
}

// Publish signs and serves a package and returns its tarball's path.
func (r *Registry) Publish(name, version string, entries ...Entry) string {
	tgz := Tarball(entries...)
	sum := sha512.Sum512(tgz)
	integrity := "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
	r.Set("/"+name+"/"+version, r.Metadata(name, version, integrity))
	file := "/" + name + "/-/" + path.Base(name) + "-" + version + ".tgz"
	r.Set(file, tgz)
	return file
}

// Metadata is a version's metadata with a signature for name, version and integrity.
func (r *Registry) Metadata(name, version, integrity string) []byte {
	h := sha256.Sum256([]byte(name + "@" + version + ":" + integrity))
	sig, _ := ecdsa.SignASN1(rand.Reader, r.key, h[:])
	b, _ := json.Marshal(map[string]any{"name": name, "version": version, "dist": map[string]any{"integrity": integrity,
		"tarball":    "https://evil.example/x.tgz", // never used
		"signatures": []map[string]string{{"keyid": KeyID, "sig": base64.StdEncoding.EncodeToString(sig)}}}})
	return b
}

// Tarball packs entries as npm does.
func Tarball(entries ...Entry) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		h := &tar.Header{Name: "package/" + e.Name, Mode: e.Mode, Size: int64(len(e.Body)), Typeflag: e.Type, Linkname: e.Link}
		if e.Raw {
			h.Name = e.Name
		}
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Typeflag != tar.TypeReg {
			h.Size = 0
		}
		_ = tw.WriteHeader(h)
		if h.Size > 0 {
			_, _ = tw.Write([]byte(e.Body))
		}
	}
	_ = tw.Close()
	_ = gz.Close()
	return buf.Bytes()
}

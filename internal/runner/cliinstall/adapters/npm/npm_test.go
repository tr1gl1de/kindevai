package npm_test

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/adapters/npm"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/adapters/npm/npmtest"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/domain"
)

func claude(t *testing.T) (domain.Spec, domain.Package) {
	t.Helper()
	s, _ := domain.SpecOf("claude")
	p, err := s.Package(domain.Platform{OS: "linux", Arch: "amd64"}, protocol.Version{Major: 2, Minor: 1, Patch: 400})
	if err != nil {
		t.Fatal(err)
	}
	return s, p
}

func TestLatestTakesTheSpecsTag(t *testing.T) {
	t.Parallel()
	reg := npmtest.New(t)
	s, _ := claude(t)
	reg.Tag(s.Main, map[string]string{"stable": "2.1.400", "latest": "2.1.500"})
	if v, err := reg.Client().Latest(t.Context(), s); err != nil || v.String() != "2.1.400" {
		t.Fatalf("latest = %v, %v", v, err)
	}
	for _, bad := range []string{"1.0.0", "2.1.400-beta.1", "", "../../x"} { // too old, not a release
		reg.Tag(s.Main, map[string]string{"stable": bad})
		if _, err := reg.Client().Latest(t.Context(), s); domain.CodeOf(err) != protocol.InstallErrPackage {
			t.Errorf("tag %q: %v", bad, err)
		}
	}
}

func TestDownloadVerifiesSignatureAndHash(t *testing.T) {
	t.Parallel()
	_, p := claude(t)
	code := func(t *testing.T, setup func(*npmtest.Registry, string)) (string, *npmtest.Registry, []byte) {
		t.Helper()
		reg := npmtest.New(t)
		file := reg.Publish(p.Name, p.Version, npmtest.Entry{Name: "claude", Body: "binary", Mode: 0o755})
		if setup != nil {
			setup(reg, file)
		}
		var out bytes.Buffer
		err := reg.Client().Download(t.Context(), p, &out, nil)
		if err == nil {
			return "", reg, out.Bytes()
		}
		return domain.CodeOf(err), reg, nil
	}
	t.Run("signed", func(t *testing.T) {
		t.Parallel()
		c, reg, got := code(t, nil)
		if c != "" || !bytes.Equal(got, npmtest.Tarball(npmtest.Entry{Name: "claude", Body: "binary", Mode: 0o755})) {
			t.Fatalf("code %q, %d bytes", c, len(got))
		}
		if want := []string{"/" + p.Name + "/" + p.Version, "/" + p.Name + "/-/claude-code-linux-x64-2.1.400.tgz"}; !slices.Equal(reg.Requests(), want) {
			t.Fatalf("requests %v", reg.Requests())
		}
	})
	t.Run("another tarball", func(t *testing.T) {
		t.Parallel()
		c, _, _ := code(t, func(r *npmtest.Registry, file string) {
			r.Set(file, npmtest.Tarball(npmtest.Entry{Name: "claude", Body: "evil"}))
		})
		if c != protocol.InstallErrVerification {
			t.Fatalf("code %q", c)
		}
	})
	t.Run("another hash, not signed: nothing is downloaded", func(t *testing.T) {
		t.Parallel()
		c, reg, _ := code(t, func(r *npmtest.Registry, _ string) {
			m := string(r.Metadata(p.Name, p.Version, "sha512-AAAA"))
			r.Set("/"+p.Name+"/"+p.Version, []byte(strings.Replace(m, "sha512-AAAA", "sha512-BBBB", 1)))
		})
		if c != protocol.InstallErrVerification || len(reg.Requests()) != 1 {
			t.Fatalf("code %q, requests %v", c, reg.Requests())
		}
	})
	t.Run("the signature of another release", func(t *testing.T) {
		t.Parallel()
		c, _, _ := code(t, func(r *npmtest.Registry, _ string) {
			r.Set("/"+p.Name+"/"+p.Version, r.Metadata(p.Name, "2.1.301", "sha512-AAAA"))
		})
		if c != protocol.InstallErrVerification {
			t.Fatalf("code %q", c)
		}
	})
	t.Run("a weaker hash", func(t *testing.T) {
		t.Parallel()
		c, _, _ := code(t, func(r *npmtest.Registry, _ string) {
			r.Set("/"+p.Name+"/"+p.Version, r.Metadata(p.Name, p.Version, "sha1-AAAA"))
		})
		if c != protocol.InstallErrVerification {
			t.Fatalf("code %q", c)
		}
	})
	t.Run("an unknown key", func(t *testing.T) {
		t.Parallel()
		reg := npmtest.New(t)
		reg.Publish(p.Name, p.Version, npmtest.Entry{Name: "claude"})
		c := reg.Client()
		c.Keys = npm.Keys()
		if err := c.Download(t.Context(), p, &bytes.Buffer{}, nil); domain.CodeOf(err) != protocol.InstallErrVerification {
			t.Fatal(err)
		}
	})
	t.Run("no such release", func(t *testing.T) {
		t.Parallel()
		if err := npmtest.New(t).Client().Download(t.Context(), p, &bytes.Buffer{}, nil); domain.CodeOf(err) != protocol.InstallErrDownload {
			t.Fatal(err)
		}
	})
}

// A real answer of registry.npmjs.org (12.12.2026) verifies with the pinned key.
func TestPinnedKeyVerifiesARealPackage(t *testing.T) {
	t.Parallel()
	reg := npmtest.New(t)
	_, p := claude(t)
	p.Name, p.Version = "@anthropic-ai/claude-code-linux-x64", "2.1.346"
	reg.Set("/"+p.Name+"/"+p.Version, []byte(`{"dist":{"integrity":"sha512-Q6rFxBhRL4snF1iEsAVkDXGYQbSEDjgkbDmmtCBhFHYt1N3v0k7AB0R6MZFbqkUBvRclX5RD9lDNfYMqrPrM8w==",
		"signatures":[{"sig":"MEUCIG0onFGccN/IbQmVGkRyhAwxab8pT3HyBSFMsiPemEDiAiEAgwqmOO9D7AMWfa2X2pQEH6KonzRHDzWT6aLB261TjgY=","keyid":"SHA256:DhQ8wR5APBvFHLF/+Tc+AYvPOdTpcIDqOhxsBHRwC7U"}]}}`))
	c := reg.Client()
	c.Keys = npm.Keys()
	// The signature passes, so the (missing) tarball is asked for.
	if err := c.Download(t.Context(), p, &bytes.Buffer{}, nil); domain.CodeOf(err) != protocol.InstallErrDownload {
		t.Fatal(err)
	}
	if !slices.Contains(reg.Requests(), "/"+p.Name+"/-/claude-code-linux-x64-2.1.346.tgz") {
		t.Fatalf("requests %v", reg.Requests())
	}
}

func TestRedirectsAreRefused(t *testing.T) {
	t.Parallel()
	var other bool
	evil := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { other = true }))
	defer evil.Close()
	srv := httptest.NewTLSServer(http.RedirectHandler(evil.URL, http.StatusFound))
	defer srv.Close()
	s, _ := claude(t)
	c := &npm.Client{Base: srv.URL, HTTP: npm.HTTPClient(srv.Client().Transport)}
	if _, err := c.Latest(t.Context(), s); domain.CodeOf(err) != protocol.InstallErrDownload || other {
		t.Fatalf("%v, followed %v", err, other)
	}
}

// The runner's network profile: every request goes through its proxy, whose failure has a code of its own and whose
// password never shows in the error.
func TestProxyOfTheNetworkProfile(t *testing.T) {
	t.Parallel()
	var host, auth string
	px := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, auth = r.Host, r.Header.Get("Proxy-Authorization")
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	defer px.Close()
	u, _ := url.Parse(px.URL)
	h, port, _ := net.SplitHostPort(u.Host)
	n, _ := strconv.Atoi(port)
	s, _ := claude(t)
	_, err := npm.New(&protocol.NetworkProxy{Scheme: "http", Host: h, Port: n, Username: "u", Password: "s3cret"}).Latest(t.Context(), s)
	if domain.CodeOf(err) != protocol.InstallErrProxy || host != "registry.npmjs.org:443" || auth == "" {
		t.Fatalf("%v; proxy saw %q", err, host)
	}
	if strings.Contains(err.Error(), "s3cret") {
		t.Fatal("the error names the proxy password")
	}
}

func TestADroppedConnectionIsTriedAgain(t *testing.T) {
	t.Parallel()
	var n atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if n.Add(1) < 3 {
			panic(http.ErrAbortHandler)
		}
		_, _ = w.Write([]byte(`{"stable":"2.1.400"}`))
	}))
	defer srv.Close()
	s, _ := claude(t)
	c := &npm.Client{Base: srv.URL, HTTP: npm.HTTPClient(srv.Client().Transport)}
	if v, err := c.Latest(t.Context(), s); err != nil || v.Patch != 400 {
		t.Fatalf("%v, %v", v, err)
	}
}

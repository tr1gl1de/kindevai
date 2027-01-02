package official_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp"

	"github.com/tr1gl1de/kindevai/internal/platform/nettest"
	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/adapters/official"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkinstall/sdktest"
)

var linux = domain.Platform{OS: "linux", Arch: "amd64"}

func release(sdk string, major, minor, patch int) domain.Release {
	return domain.Release{SDK: sdk, Version: protocol.Version{Major: major, Minor: minor, Patch: patch}, Platform: linux}
}

var (
	go1275 = release(domain.SDKGo, 1, 27, 5)
	node26 = release(domain.SDKNode, 26, 15, 1)
)

// client is a client for which src is the only official source of both SDKs.
func client(t *testing.T, src *sdktest.Source) *official.Client {
	t.Helper()
	c, err := official.NewWith(src.Srv.Client().Transport)
	if err != nil {
		t.Fatal(err)
	}
	point(c, src)
	return c
}

func point(c *official.Client, src *sdktest.Source) {
	c.GoBase, c.NodeBase = src.GoBase(), src.NodeBase()
	c.Hosts = map[string][]string{domain.SDKGo: {src.Host()}, domain.SDKNode: {src.Host()}}
	c.Keys = openpgp.EntityList{src.Key}
	c.Pause = time.Millisecond
}

// refused checks a download that must fail with code and write nothing.
func refused(t *testing.T, c *official.Client, rel domain.Release, code string) {
	t.Helper()
	var got bytes.Buffer
	sum, err := c.Download(t.Context(), rel, &got, nil)
	if err == nil || domain.CodeOf(err) != code || sum != "" {
		t.Fatalf("download: sum %q, %v; want the code %s", sum, err, code)
	}
	if code != domain.ErrVerification && got.Len() != 0 {
		t.Fatalf("%d bytes were downloaded", got.Len())
	}
}

// The client a runner uses talks to the official hosts only and pins Node's release keys.
func TestTheSourcesAreTheOfficialOnes(t *testing.T) {
	t.Parallel()
	c, err := official.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.GoBase != "https://go.dev/dl/" || c.NodeBase != "https://nodejs.org/dist/" {
		t.Errorf("sources: %s, %s", c.GoBase, c.NodeBase)
	}
	if got := c.Hosts; len(got) != 2 || !slices.Equal(got[domain.SDKGo], []string{"go.dev", "dl.google.com"}) || !slices.Equal(got[domain.SDKNode], []string{"nodejs.org"}) {
		t.Errorf("hosts: %v", got)
	}
	var pinned []string
	for _, k := range c.Keys {
		pinned = append(pinned, fmt.Sprintf("%X", k.PrimaryKey.Fingerprint))
	}
	// "Release keys" of Node's README, December 2026: who signs releases now.
	for _, fp := range []string{
		"5BE8A3F6C8A5C01D106C0AD820B1A390B168D356", "DD792F5973C6DE52C432CBDAC77ABFA00DDBF2B7", "F97B429D4DB00B9643F6A4C645D265CD0412B8B5",
		"890C08DB8579162FEE0DF9DB8BEAB4DFCF555EF4", "C82FA3AE1CBEDC6BE46B9360C43CEC45C17AB93C", "108F52B48DB57BB0CC439B2997B01419BD92F80A",
		"655F3B5C1FB3FA8D1A0CA6BDE4A7D232B936D2FD", "A363A499291CBBC940DD62E41F10027AF002F8B0",
	} {
		if !slices.Contains(pinned, fp) {
			t.Errorf("the release key %s is not pinned", fp)
		}
	}
	if len(pinned) != 30 {
		t.Errorf("%d keys are pinned, the README lists 30", len(pinned))
	}
}

func TestPublishedVersionsAndAVerifiedDownload(t *testing.T) {
	t.Parallel()
	src := sdktest.NewSource(t)
	goArchive := src.Add(t, go1275, true)
	src.Add(t, release(domain.SDKGo, 1, 26, 12), true)
	src.Add(t, release(domain.SDKGo, 1, 28, 0), false) // not stable yet
	src.Add(t, domain.Release{SDK: domain.SDKGo, Version: go1275.Version, Platform: domain.Platform{OS: "darwin", Arch: "arm64"}}, true)
	src.Add(t, domain.Release{SDK: domain.SDKGo, Version: protocol.Version{Major: 1, Minor: 27, Patch: 6}, Platform: domain.Platform{OS: "darwin", Arch: "arm64"}}, true)
	nodeArchive := src.Add(t, node26, true)
	src.Add(t, release(domain.SDKNode, 27, 1, 0), false)
	src.Add(t, domain.Release{SDK: domain.SDKNode, Version: protocol.Version{Major: 26, Minor: 16}, Platform: domain.Platform{OS: "linux", Arch: "arm64"}}, true)
	c := client(t, src)

	got, err := c.Published(t.Context(), domain.SDKGo, linux)
	want := []domain.Published{{Version: go1275.Version, Stable: true}, {Version: protocol.Version{Major: 1, Minor: 26, Patch: 12}, Stable: true}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("published Go: %v, %v", got, err)
	}
	got, err = c.Published(t.Context(), domain.SDKNode, linux)
	want = []domain.Published{{Version: node26.Version, Stable: true}, {Version: protocol.Version{Major: 27, Minor: 1}}}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("published Node: %v, %v", got, err)
	}
	if _, err := c.Published(t.Context(), "python3", linux); domain.CodeOf(err) != domain.ErrPlatform {
		t.Fatalf("published python3: %v", err)
	}
	if _, err := c.Published(t.Context(), domain.SDKGo, domain.Platform{OS: "windows", Arch: "amd64"}); domain.CodeOf(err) != domain.ErrPlatform {
		t.Fatalf("published for Windows: %v", err)
	}

	for rel, archive := range map[domain.Release][]byte{go1275: goArchive, node26: nodeArchive} {
		var out bytes.Buffer
		var last int
		sum, err := c.Download(t.Context(), rel, &out, func(p int) { last = p })
		if err != nil || sum != sdktest.Sum(archive) || !bytes.Equal(out.Bytes(), archive) || last != 100 {
			t.Fatalf("%s: sum %q, %d bytes, progress %d, %v", rel.SDK, sum, out.Len(), last, err)
		}
	}
	if n := src.Hits("/dl/"); n != 1 {
		t.Errorf("Go's index was asked %d times by one client", n)
	}
}

// A request never leaves the pinned hosts: another host, a redirect out of the list and plain http are refused with
// the code "source" and nothing is downloaded.
func TestOnlyThePinnedSourcesAreAsked(t *testing.T) {
	t.Parallel()
	evilHits := 0
	var mu sync.Mutex
	evil := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		evilHits++
		mu.Unlock()
		_, _ = w.Write(sdktest.Archive(t, go1275))
	}))
	t.Cleanup(evil.Close)
	redirect := func(to string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, to, http.StatusFound) }
	}
	for _, c := range []struct {
		name  string
		rel   domain.Release
		setup func(c *official.Client, src *sdktest.Source)
		asked bool // the source itself is asked before the refusal
	}{
		{"another host than the list", go1275, func(c *official.Client, _ *sdktest.Source) {
			c.Hosts = map[string][]string{domain.SDKGo: {"go.dev", "dl.google.com"}, domain.SDKNode: {"nodejs.org"}}
		}, false},
		{"another host than the list, Node", node26, func(c *official.Client, _ *sdktest.Source) {
			c.Hosts = map[string][]string{domain.SDKGo: {"go.dev", "dl.google.com"}, domain.SDKNode: {"nodejs.org"}}
		}, false},
		{"Go's host is not Node's", node26, func(c *official.Client, src *sdktest.Source) {
			c.Hosts = map[string][]string{domain.SDKGo: {src.Host()}, domain.SDKNode: {"nodejs.org"}}
		}, false},
		{"plain http", go1275, func(c *official.Client, src *sdktest.Source) {
			c.GoBase = strings.Replace(src.GoBase(), "https://", "http://", 1)
		}, false},
		{"plain http, Node", node26, func(c *official.Client, src *sdktest.Source) {
			c.NodeBase = strings.Replace(src.NodeBase(), "https://", "http://", 1)
		}, false},
		{"credentials in the address", go1275, func(c *official.Client, src *sdktest.Source) {
			c.GoBase = strings.Replace(src.GoBase(), "https://", "https://user:pw@", 1)
		}, false},
		{"the archive is redirected out of the list", go1275, func(_ *official.Client, src *sdktest.Source) {
			src.Handle("/dl/"+go1275.File(), redirect(evil.URL+"/go.tar.gz"))
		}, true},
		{"the index is redirected out of the list", go1275, func(_ *official.Client, src *sdktest.Source) {
			src.Handle("/dl/", redirect(evil.URL+"/index.json"))
		}, true},
		{"the checksums are redirected out of the list", node26, func(_ *official.Client, src *sdktest.Source) {
			src.Handle(src.SumsPath(node26), redirect(evil.URL+"/SHASUMS256.txt"))
		}, true},
		{"the signature is redirected out of the list", node26, func(_ *official.Client, src *sdktest.Source) {
			src.Handle(src.SumsPath(node26)+".sig", redirect(evil.URL+"/SHASUMS256.txt.sig"))
		}, true},
		{"Node's archive is redirected out of the list", node26, func(_ *official.Client, src *sdktest.Source) {
			src.Handle(src.ArchivePath(node26), redirect(evil.URL+"/node.tar.gz"))
		}, true},
		{"a redirect to http on the same host", go1275, func(_ *official.Client, src *sdktest.Source) {
			src.Handle("/dl/"+go1275.File(), redirect("http://"+src.Host()+"/dl-files/"+go1275.File()))
		}, true},
		{"redirects without an end", go1275, func(_ *official.Client, src *sdktest.Source) {
			src.Handle("/dl/"+go1275.File(), redirect("/dl/"+go1275.File()))
		}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			src := sdktest.NewSource(t)
			src.Add(t, go1275, true)
			src.Add(t, node26, true)
			cl := client(t, src)
			c.setup(cl, src)
			refused(t, cl, c.rel, domain.ErrSource)
			if _, err := cl.Published(t.Context(), c.rel.SDK, linux); !c.asked && domain.CodeOf(err) != domain.ErrSource {
				t.Errorf("published: %v, want the code %s", err, domain.ErrSource)
			}
			if !c.asked && src.Requests() != 0 {
				t.Errorf("the source got %d requests", src.Requests())
			}
			if n := src.Hits(src.ArchivePath(c.rel)); n != 0 && !strings.HasPrefix(c.name, "Node's archive") { // that one redirects itself
				t.Errorf("the archive was asked for %d times", n)
			}
		})
	}
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		if evilHits != 0 {
			t.Errorf("the host outside the list got %d requests", evilHits)
		}
	})
}

// An archive is accepted only with the checksum the official index names; Node's checksums only with a signature
// of a pinned key.
func TestChecksumAndSignatureMismatchAreRefused(t *testing.T) {
	t.Parallel()
	other := sdktest.Tar(t, []sdktest.Entry{{Name: "go/bin/go", Body: sdktest.Script("evil"), Mode: 0o755}})
	for _, c := range []struct {
		name     string
		rel      domain.Release
		spoil    func(t *testing.T, src *sdktest.Source)
		archived bool // the archive is asked for (and then refused)
	}{
		{"Go's archive is another one", go1275, func(_ *testing.T, src *sdktest.Source) { src.Set(src.ArchivePath(go1275), other) }, true},
		{"Go's archive is cut", go1275, func(_ *testing.T, src *sdktest.Source) {
			src.Set(src.ArchivePath(go1275), src.Body(src.ArchivePath(go1275))[:100])
		}, true},
		{"Go's index names no checksum for the file", go1275, func(_ *testing.T, src *sdktest.Source) {
			src.Set("/dl/", []byte(`[{"version":"go1.27.5","stable":true,"files":[{"filename":"go1.27.5.linux-amd64.tar.gz","kind":"archive","sha256":""}]}]`))
		}, false},
		{"Go's index names the checksum for an installer of that name", go1275, func(_ *testing.T, src *sdktest.Source) {
			src.Set("/dl/", []byte(`[{"version":"go1.27.5","stable":true,"files":[{"filename":"go1.27.5.linux-amd64.tar.gz","kind":"installer","sha256":"`+sdktest.Sum(src.Body(src.ArchivePath(go1275)))+`"}]}]`))
		}, false},
		{"Go's index names the checksum under another release", go1275, func(_ *testing.T, src *sdktest.Source) {
			src.Set("/dl/", []byte(`[{"version":"go1.27.4","stable":true,"files":[{"filename":"go1.27.5.linux-amd64.tar.gz","kind":"archive","sha256":"`+sdktest.Sum(src.Body(src.ArchivePath(go1275)))+`"}]}]`))
		}, false},
		{"Node's archive is another one", node26, func(_ *testing.T, src *sdktest.Source) { src.Set(src.ArchivePath(node26), other) }, true},
		{"Node's checksums are changed after signing", node26, func(_ *testing.T, src *sdktest.Source) {
			src.Set(src.ArchivePath(node26), other)
			src.Set(src.SumsPath(node26), []byte(sdktest.Sum(other)+"  "+node26.File()+"\n"))
		}, false},
		{"Node's checksums are signed by an unknown key", node26, func(t *testing.T, src *sdktest.Source) {
			src.Set(src.ArchivePath(node26), other)
			sums := []byte(sdktest.Sum(other) + "  " + node26.File() + "\n")
			src.Set(src.SumsPath(node26), sums)
			src.Set(src.SumsPath(node26)+".sig", sdktest.Sign(t, sdktest.NewKey(t, 0), sums))
		}, false},
		{"Node's signature is of another release's checksums", node26, func(t *testing.T, src *sdktest.Source) {
			src.Set(src.SumsPath(node26)+".sig", sdktest.Sign(t, src.Key, []byte("other")))
		}, false},
		{"Node's signature is not one", node26, func(_ *testing.T, src *sdktest.Source) {
			src.Set(src.SumsPath(node26)+".sig", []byte("-----BEGIN PGP SIGNATURE-----"))
		}, false},
		{"Node's signature is empty", node26, func(_ *testing.T, src *sdktest.Source) { src.Set(src.SumsPath(node26)+".sig", nil) }, false},
		{"Node's checksums do not name the file", node26, func(t *testing.T, src *sdktest.Source) {
			sums := []byte(sdktest.Sum(src.Body(src.ArchivePath(node26))) + "  node-v26.15.1-linux-x64.tar.xz\n")
			src.Set(src.SumsPath(node26), sums)
			src.Set(src.SumsPath(node26)+".sig", sdktest.Sign(t, src.Key, sums))
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			src := sdktest.NewSource(t)
			src.Add(t, go1275, true)
			src.Add(t, node26, true)
			c.spoil(t, src)
			refused(t, client(t, src), c.rel, domain.ErrVerification)
			if n := src.Hits(src.ArchivePath(c.rel)); (n != 0) != c.archived {
				t.Errorf("the archive was asked for %d times", n)
			}
		})
	}
}

// The time a signature says it was made at decides whether its key was valid then, so it is bounded: the holder of
// a pinned key that expired long ago cannot date a signature back into the key's lifetime, nor anyone forward.
func TestASignaturesTimeIsBounded(t *testing.T) {
	t.Parallel()
	if spec, _ := domain.SpecOf(domain.SDKNode); spec.Min != (protocol.Version{Major: 20}) {
		t.Fatalf("Node's oldest allowed version is %s: move official.OldestNodeSignature to its release day", spec.Min)
	}
	other := sdktest.Tar(t, []sdktest.Entry{{Name: node26.Top() + "/bin/node", Body: sdktest.Script("evil"), Mode: 0o755}})
	sums := []byte(sdktest.Sum(other) + "  " + node26.File() + "\n")
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		name   string
		key    *openpgp.Entity
		signed time.Time
		ok     bool
	}{
		{"a former releaser's key, expired in 2022, signs with a date of 2021", sdktest.NewKeyAt(t, old, 2*365*24*time.Hour), old.Add(400 * 24 * time.Hour), false},
		{"a key that never expires signs with a date before the allowed range began", sdktest.NewKeyAt(t, old, 0), official.OldestNodeSignature.Add(-time.Hour), false},
		{"a signature from the future", sdktest.NewKey(t, 0), time.Now().Add(72 * time.Hour), false},
		{"a signature of the range's first day", sdktest.NewKeyAt(t, old, 0), official.OldestNodeSignature.Add(time.Hour), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			src := sdktest.NewSource(t)
			src.Add(t, node26, true)
			src.Key = c.key // the one key the client pins
			src.Set(src.ArchivePath(node26), other)
			src.Set(src.SumsPath(node26), sums)
			src.Set(src.SumsPath(node26)+".sig", sdktest.SignAt(t, c.key, sums, c.signed))
			if !c.ok {
				refused(t, client(t, src), node26, domain.ErrVerification)
				if n := src.Hits(src.ArchivePath(node26)); n != 0 {
					t.Errorf("the archive was asked for %d times", n)
				}
				return
			}
			var out bytes.Buffer
			if sum, err := client(t, src).Download(t.Context(), node26, &out, nil); err != nil || sum != sdktest.Sum(other) {
				t.Fatalf("download: %q, %v", sum, err)
			}
		})
	}
}

// A release signed while its releaser's key was valid stays genuine after the key expired.
func TestAReleaseSignedBeforeItsKeyExpired(t *testing.T) {
	t.Parallel()
	src := sdktest.NewSource(t)
	src.Key = sdktest.NewKey(t, time.Hour) // expired long before the test runs
	archive := src.Add(t, node26, true)
	var out bytes.Buffer
	if sum, err := client(t, src).Download(t.Context(), node26, &out, nil); err != nil || sum != sdktest.Sum(archive) {
		t.Fatalf("download: %q, %v", sum, err)
	}
}

func TestWhatTheSourceAnswersIsBounded(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		rel   domain.Release
		spoil func(src *sdktest.Source)
		code  string
	}{
		{"an archive larger than an SDK's", go1275, func(src *sdktest.Source) {
			src.Handle(src.ArchivePath(go1275), func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Length", strconv.Itoa(domain.MaxArchive+1))
				w.WriteHeader(http.StatusOK)
			})
		}, domain.ErrPackage},
		{"no such archive", go1275, func(src *sdktest.Source) { src.Handle(src.ArchivePath(go1275), http.NotFound) }, domain.ErrDownload},
		{"the index is a page", go1275, func(src *sdktest.Source) { src.Set("/dl/", []byte("<html>")) }, domain.ErrDownload},
		{"the index is empty", go1275, func(src *sdktest.Source) { src.Set("/dl/", []byte("[]")) }, domain.ErrDownload},
		{"no checksums", node26, func(src *sdktest.Source) { src.Handle(src.SumsPath(node26), http.NotFound) }, domain.ErrDownload},
		{"checksums larger than a release's", node26, func(src *sdktest.Source) {
			src.Set(src.SumsPath(node26), bytes.Repeat([]byte("a"), 1<<20+1))
		}, domain.ErrDownload},
		{"a version outside the range", release(domain.SDKNode, 18, 20, 8), func(*sdktest.Source) {}, domain.ErrVersion},
		{"an SDK outside the list", release("python3", 3, 12, 0), func(*sdktest.Source) {}, domain.ErrPlatform},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			src := sdktest.NewSource(t)
			src.Add(t, go1275, true)
			src.Add(t, node26, true)
			c.spoil(src)
			refused(t, client(t, src), c.rel, c.code)
		})
	}
	src := sdktest.NewSource(t)
	src.Set("/dist/index.json", []byte(`{"not":"a list"}`))
	if _, err := client(t, src).Published(t.Context(), domain.SDKNode, linux); domain.CodeOf(err) != domain.ErrDownload {
		t.Fatalf("published: %v", err)
	}
}

// connectProxy is an HTTP proxy that tunnels CONNECT and remembers where to.
func connectProxy(t *testing.T) (*url.URL, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var targets []string
	var conns []net.Conn
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect {
			http.Error(w, "CONNECT only", http.StatusMethodNotAllowed)
			return
		}
		dst, err := (&net.Dialer{}).DialContext(r.Context(), "tcp", r.Host)
		if err != nil {
			http.Error(w, "unreachable", http.StatusBadGateway)
			return
		}
		client, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			_ = dst.Close()
			return
		}
		mu.Lock()
		targets = append(targets, r.Host)
		conns = append(conns, dst, client)
		mu.Unlock()
		_, _ = client.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
		go func() { _, _ = io.Copy(dst, client); _ = dst.Close() }()
		_, _ = io.Copy(client, dst)
		_ = client.Close()
	}))
	t.Cleanup(func() {
		mu.Lock()
		for _, c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
		srv.Close()
	})
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return u, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(targets)
	}
}

func profile(t *testing.T, enforcement string, proxy *url.URL) protocol.NetworkProfile {
	t.Helper()
	p := protocol.NetworkProfile{Enforcement: enforcement}
	if proxy != nil {
		port, err := strconv.Atoi(proxy.Port())
		if err != nil {
			t.Fatal(err)
		}
		p.Proxy = &protocol.NetworkProxy{Scheme: "http", Host: proxy.Hostname(), Port: port}
	}
	return p
}

// The download goes out through the proxy of the runner's network profile; a strict profile without a proxy lets
// nothing out.
func TestTheDownloadGoesThroughTheNetworkProfile(t *testing.T) {
	t.Parallel()
	src := sdktest.NewSource(t)
	archive := src.Add(t, go1275, true)
	src.Add(t, node26, true)
	trust := src.Srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()

	if _, err := official.ForProfile(profile(t, "strict", nil)); domain.CodeOf(err) != domain.ErrNetworkProfile {
		t.Fatalf("a strict profile without a proxy: %v", err)
	}
	if src.Requests() != 0 {
		t.Fatalf("the source got %d requests", src.Requests())
	}

	for _, enforcement := range []string{"strict", "monitor", "off"} {
		proxyURL, targets := connectProxy(t)
		c, err := official.ForProfile(profile(t, enforcement, proxyURL))
		if err != nil {
			t.Fatalf("%s: %v", enforcement, err)
		}
		use(t, c, src, trust)
		var out bytes.Buffer
		if sum, err := c.Download(t.Context(), go1275, &out, nil); err != nil || sum != sdktest.Sum(archive) {
			t.Fatalf("%s: download through the proxy: %q, %v", enforcement, sum, err)
		}
		if _, err := c.Published(t.Context(), domain.SDKNode, linux); err != nil {
			t.Fatalf("%s: Node's index through the proxy: %v", enforcement, err)
		}
		got := targets()
		if len(got) == 0 || slices.ContainsFunc(got, func(h string) bool { return h != src.Host() }) {
			t.Fatalf("%s: the proxy was asked for %v, want only %s", enforcement, got, src.Host())
		}
	}

	// A proxy that does not answer: nothing reaches the source directly.
	before := src.Requests()
	dead, err := url.Parse("http://" + nettest.HoldAddr(t))
	if err != nil {
		t.Fatal(err)
	}
	c, err := official.ForProfile(profile(t, "strict", dead))
	if err != nil {
		t.Fatal(err)
	}
	use(t, c, src, trust)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	if _, err := c.Download(ctx, go1275, io.Discard, nil); domain.CodeOf(err) != domain.ErrProxy {
		t.Fatalf("download through a dead proxy: %v, want the code %s", err, domain.ErrProxy)
	}
	if src.Requests() != before {
		t.Fatal("the source was reached without the proxy")
	}

	// Without a profile's proxy the client is still made (direct, or the environment's proxy).
	if c, err := official.ForProfile(protocol.NetworkProfile{Enforcement: "off"}); err != nil || c.Transport == nil {
		t.Fatalf("no proxy: %v", err)
	}
}

// use points a profile's client at the test source and lets it trust the source's certificate.
func use(t *testing.T, c *official.Client, src *sdktest.Source, trust *tls.Config) {
	t.Helper()
	point(c, src)
	c.Transport.TLSClientConfig = trust
	t.Cleanup(c.Transport.CloseIdleConnections)
}

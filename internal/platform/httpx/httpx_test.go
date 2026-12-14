package httpx

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientIPIgnoresProxyHeaders(t *testing.T) {
	t.Parallel()
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	r.RemoteAddr = "203.0.113.5:4321"
	r.Header.Set("X-Forwarded-For", "127.0.0.1")
	r.Header.Set("Forwarded", "for=127.0.0.1")
	if got := ClientIP(r); got != "203.0.113.5" {
		t.Fatalf("ClientIP = %q", got)
	}
}

func TestDecodeJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, ctype, body string
		ok                bool
		code              int
	}{
		{"ok", "application/json", `{"a":"x"}`, true, 200},
		{"charset ok", "application/json; charset=utf-8", `{"a":"x"}`, true, 200},
		{"trailing", "application/json", `{"a":"x"}{"a":"y"}`, false, 400},
		{"unknown field", "application/json", `{"b":1}`, false, 400},
		{"text/plain", "text/plain", `{"a":"x"}`, false, 415},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := httptest.NewRequestWithContext(t.Context(), "POST", "/", strings.NewReader(tt.body))
			r.Header.Set("Content-Type", tt.ctype)
			rec := httptest.NewRecorder()
			var dst struct {
				A string `json:"a"`
			}
			ok := DecodeJSON(rec, r, &dst)
			if ok != tt.ok {
				t.Fatalf("ok = %v", ok)
			}
			if !ok && rec.Code != tt.code {
				t.Fatalf("code = %d, want %d", rec.Code, tt.code)
			}
			if ok && dst.A != "x" {
				t.Fatalf("dst = %+v", dst)
			}
		})
	}
}

func TestTrustedProxies(t *testing.T) {
	t.Parallel()
	tp, err := ParseTrustedProxies("172.29.240.0/24, 10.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseTrustedProxies("not-a-cidr"); err == nil {
		t.Fatal("want error for a bad CIDR")
	}
	tests := []struct {
		name, peer, xff, want string
	}{
		{"untrusted peer keeps its address", "203.0.113.9:1", "1.2.3.4", "203.0.113.9"},
		{"trusted proxy forwards the client", "172.29.240.5:1", "198.51.100.7", "198.51.100.7"},
		{"spoofed prefix is ignored", "172.29.240.5:1", "127.0.0.1, 198.51.100.7", "198.51.100.7"},
		{"chain of trusted proxies", "172.29.240.5:1", "198.51.100.7, 10.0.0.1", "198.51.100.7"},
		{"proxy address with port", "172.29.240.5:1", "198.51.100.7:4711", "198.51.100.7"},
		{"bracketed IPv6 with port", "172.29.240.5:1", "[2001:db8::7]:443", "2001:db8::7"},
		{"bracketed IPv6", "172.29.240.5:1", "[2001:db8::7]", "2001:db8::7"},
		{"IPv4-mapped IPv6 is unmapped", "172.29.240.5:1", "::ffff:198.51.100.7", "198.51.100.7"},
		{"client garbage left of the real hop is ignored", "172.29.240.5:1", "nonsense, 198.51.100.7", "198.51.100.7"},
		// KIN-177: without a usable client hop the request must not fall back to the proxy's own address (one
		// bucket for every user) nor trust anything the client wrote: it gets the dedicated unknown-client key.
		{"trusted proxy without header", "172.29.240.5:1", "", UnknownClient},
		{"garbage header", "172.29.240.5:1", "nonsense", UnknownClient},
		{"garbage behind trusted hops", "172.29.240.5:1", "198.51.100.7, nonsense, 10.0.0.1", UnknownClient},
		{"only trusted hops", "172.29.240.5:1", "10.0.0.1, 172.29.240.9", UnknownClient},
		{"empty hop", "172.29.240.5:1", "198.51.100.7, ", UnknownClient},
		{"zoned address", "172.29.240.5:1", "fe80::1%eth0", UnknownClient},
		{"unspecified address", "172.29.240.5:1", "0.0.0.0", UnknownClient},
		{"unspecified IPv6", "172.29.240.5:1", "::", UnknownClient},
		{"bad port", "172.29.240.5:1", "198.51.100.7:http", UnknownClient},
		{"host name", "172.29.240.5:1", "client.example", UnknownClient},
		{"RFC 7239 syntax is not X-Forwarded-For", "172.29.240.5:1", "for=198.51.100.7", UnknownClient},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got string
			h := tp.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = ClientIP(r) }))
			r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
			r.RemoteAddr = tt.peer
			if tt.xff != "" {
				r.Header.Set("X-Forwarded-For", tt.xff)
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
			if got != tt.want {
				t.Fatalf("ClientIP = %q, want %q", got, tt.want)
			}
		})
	}
	var empty TrustedProxies
	var got string
	h := empty.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = ClientIP(r) }))
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	r.RemoteAddr = "172.29.240.5:1"
	r.Header.Set("X-Forwarded-For", "198.51.100.7")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if got != "172.29.240.5" {
		t.Fatalf("no trusted proxies configured, but header was used: %q", got)
	}
}

func TestPeerAndForwardedProto(t *testing.T) {
	t.Parallel()
	tp, _ := ParseTrustedProxies("172.29.240.0/24")
	tests := []struct {
		name, peer, xff, proto string
		wantPeer, wantProto    string
	}{
		{"direct request", "127.0.0.1:5", "", "https", "127.0.0.1", ""},
		{"untrusted peer cannot claim https", "203.0.113.9:1", "1.2.3.4", "https", "203.0.113.9", ""},
		{"trusted proxy keeps the TCP peer", "172.29.240.5:1", "198.51.100.7", "HTTPS", "172.29.240.5", "https"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var peer, proto string
			h := tp.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				peer, proto = Peer(r).String(), ForwardedProto(r)
			}))
			r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
			r.RemoteAddr = tt.peer
			r.Header.Set("X-Forwarded-For", tt.xff)
			r.Header.Set("X-Forwarded-Proto", tt.proto)
			h.ServeHTTP(httptest.NewRecorder(), r)
			if peer != tt.wantPeer || proto != tt.wantProto {
				t.Fatalf("peer %q proto %q, want %q %q", peer, proto, tt.wantPeer, tt.wantProto)
			}
		})
	}
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	r.RemoteAddr = "[::1]:9"
	if Peer(r).String() != "::1" || ForwardedProto(r) != "" {
		t.Fatal("without the middleware Peer is RemoteAddr and no proto is trusted")
	}
}

// KIN-129: some proxies (HAProxy, others) append their own X-Forwarded-For line instead of extending the client's.
func TestForwardedForSpansHeaderLines(t *testing.T) {
	t.Parallel()
	tp, _ := ParseTrustedProxies("127.0.0.1")
	var got string
	h := tp.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = ClientIP(r) }))
	r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:5"
	r.Header.Add("X-Forwarded-For", "6.6.6.6") // sent by the client
	r.Header.Add("X-Forwarded-For", "203.0.113.7")
	h.ServeHTTP(httptest.NewRecorder(), r)
	if got != "203.0.113.7" {
		t.Fatalf("client IP = %q: a client must not choose its own address", got)
	}
}

func TestExternalHTTPS(t *testing.T) {
	t.Parallel()
	trusted, _ := ParseTrustedProxies("127.0.0.1")
	origins := PublicOrigins{"https://ai.example.com", "http://127.0.0.1:8080"}
	tests := []struct {
		name, peer, host, proto string
		tls, want               bool
	}{
		{"direct TLS", "203.0.113.9:1", "x", "", true, true},
		{"plain HTTP", "203.0.113.9:1", "x", "", false, false},
		{"trusted proxy says https", "127.0.0.1:1", "x", "https", false, true},
		{"trusted proxy says http", "127.0.0.1:1", "x", "http", false, false},
		{"untrusted peer says https", "203.0.113.9:1", "x", "https", false, false},
		{"https public origin", "203.0.113.9:1", "AI.example.com", "", false, true},
		{"https public origin with its default port", "203.0.113.9:1", "ai.example.com:443", "", false, true},
		{"another port is another origin", "203.0.113.9:1", "ai.example.com:8443", "", false, false},
		{"http public origin", "127.0.0.1:1", "127.0.0.1:8080", "", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got bool
			h := trusted.Middleware(origins.Middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				got = ExternalHTTPS(r)
			})))
			r := httptest.NewRequestWithContext(t.Context(), "GET", "/", nil)
			r.RemoteAddr, r.Host = tt.peer, tt.host
			r.Header.Set("X-Forwarded-Proto", tt.proto)
			if tt.tls {
				r.TLS = &tls.ConnectionState{}
			}
			h.ServeHTTP(httptest.NewRecorder(), r)
			if got != tt.want {
				t.Fatalf("ExternalHTTPS = %v, want %v", got, tt.want)
			}
		})
	}
}

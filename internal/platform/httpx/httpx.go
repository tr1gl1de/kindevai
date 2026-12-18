// Package httpx holds HTTP helpers shared by all bounded contexts' HTTP adapters.
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// ErrorBody is the JSON shape of every API error. Field is set for validation errors.
type ErrorBody struct {
	Error   string `json:"error"`
	Message string `json:"message"`
	Field   string `json:"field,omitempty"`
}

// WriteJSON writes v as a JSON response with the given status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v) // the client is gone if this fails; nothing useful to do
}

// WriteError writes a JSON error with a stable machine code and a human message.
func WriteError(w http.ResponseWriter, status int, code, msg string) {
	WriteJSON(w, status, ErrorBody{Error: code, Message: msg})
}

// Allow wraps a handler so other methods get a JSON 405 with an Allow header.
func Allow(methods []string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !slices.Contains(methods, r.Method) {
			w.Header().Set("Allow", strings.Join(methods, ", "))
			WriteError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		h(w, r)
	})
}

// MaxBodyBytes bounds JSON request bodies.
const MaxBodyBytes = 16 << 10

// DecodeJSON reads a JSON object into dst. It requires Content-Type application/json (which a cross-site
// HTML form cannot send without a CORS preflight), bounds the size and rejects unknown fields. On failure it
// writes the error response and returns false.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		WriteError(w, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			WriteError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body is too large")
			return false
		}
		// Decoder errors name Go types and fields; keep them out of responses.
		WriteError(w, http.StatusBadRequest, "invalid_json", "malformed JSON body or unknown field")
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		WriteError(w, http.StatusBadRequest, "invalid_json", "trailing data after JSON object")
		return false
	}
	return true
}

// ClientIP is the TCP peer address. Proxy headers (X-Forwarded-For, Forwarded, X-Real-IP) are ignored on
// purpose: they are client-controlled and must never grant trust or bypass limits.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// TrustedProxies are reverse proxies (e.g. the Caddy container) whose X-Forwarded-For is believed. Requests from
// any other peer keep their TCP address, so a client can never pick its own IP for rate limiting.
type TrustedProxies []netip.Prefix

// ParseTrustedProxies parses a comma-separated list of CIDRs or single IPs. Empty means none.
func ParseTrustedProxies(s string) (TrustedProxies, error) {
	var out TrustedProxies
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if !strings.Contains(f, "/") {
			a, err := netip.ParseAddr(f)
			if err != nil {
				return nil, fmt.Errorf("trusted proxy %q: %w", f, err)
			}
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(f)
		if err != nil {
			return nil, fmt.Errorf("trusted proxy %q: %w", f, err)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func (tp TrustedProxies) trusted(a netip.Addr) bool {
	a = a.Unmap()
	for _, p := range tp {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// UnknownClient is the ClientIP of a request whose trusted proxy sent no usable client address (no or a malformed
// X-Forwarded-For, KIN-177). Such requests share this one rate-limit key: never the proxy's own address (which would
// put every user into one bucket) and never a value the client wrote (which would let it pick a fresh bucket).
const UnknownClient = "unknown"

// Middleware rewrites RemoteAddr to the real client when the request comes through a trusted proxy: it walks
// X-Forwarded-For from the right, skips trusted proxies and takes the first other hop. Hops are parsed strictly
// (an IP, optionally with a port); if that hop is malformed or there is none, the client is UnknownClient.
func (tp TrustedProxies) Middleware(next http.Handler) http.Handler {
	if len(tp) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err == nil && tp.trusted(peer.Addr()) {
			ctx := context.WithValue(r.Context(), viaProxyKey{}, viaProxy{
				peer: peer.Addr().Unmap(), proto: strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))),
			})
			r = r.Clone(ctx)
			r.RemoteAddr = UnknownClient
			if a, ok := tp.forwardedClient(r.Header.Values("X-Forwarded-For")); ok {
				r.RemoteAddr = netip.AddrPortFrom(a, 0).String()
			}
		}
		next.ServeHTTP(w, r)
	})
}

// forwardedClient is the right-most X-Forwarded-For hop that is not a trusted proxy, over all header lines (a proxy
// may append its own line instead of extending the one the client sent). ok is false when that hop is malformed or
// every hop is trusted.
func (tp TrustedProxies) forwardedClient(lines []string) (netip.Addr, bool) {
	hops := strings.Split(strings.Join(lines, ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		a, ok := parseHop(hops[i])
		if !ok {
			return netip.Addr{}, false
		}
		if !tp.trusted(a) {
			return a, true
		}
	}
	return netip.Addr{}, false
}

// parseHop parses one X-Forwarded-For element: "1.2.3.4", "1.2.3.4:80", "2001:db8::1", "[2001:db8::1]" or
// "[2001:db8::1]:80". Zones, unspecified addresses, names and anything else are refused.
func parseHop(s string) (netip.Addr, bool) {
	s = strings.TrimSpace(s)
	var a netip.Addr
	var err error
	switch {
	case strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]"):
		a, err = netip.ParseAddr(s[1 : len(s)-1])
	case strings.Count(s, ":") == 1 || strings.HasPrefix(s, "["):
		var ap netip.AddrPort
		ap, err = netip.ParseAddrPort(s)
		a = ap.Addr()
	default:
		a, err = netip.ParseAddr(s)
	}
	if err != nil || a.Zone() != "" || a.Unmap().IsUnspecified() {
		return netip.Addr{}, false
	}
	return a.Unmap(), true
}

type viaProxyKey struct{}

type viaProxy struct {
	peer  netip.Addr
	proto string
}

// Peer is the TCP peer of the request, before any trusted-proxy rewrite of RemoteAddr (invalid if unparsable).
func Peer(r *http.Request) netip.Addr {
	if v, ok := r.Context().Value(viaProxyKey{}).(viaProxy); ok {
		return v.peer
	}
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return ap.Addr().Unmap()
}

// ForwardedProto is the lowercase X-Forwarded-Proto set by a trusted proxy (e.g. "https" from Caddy), or "" when
// the request did not come through one: a client can never claim TLS by sending the header itself.
func ForwardedProto(r *http.Request) string {
	if v, ok := r.Context().Value(viaProxyKey{}).(viaProxy); ok {
		return v.proto
	}
	return ""
}

// PublicOrigins are the normalized origins of --public-url, e.g. https://kindevai.example.com.
type PublicOrigins []string

type publicHTTPSKey struct{}

// Middleware marks requests addressed to an https public origin: the operator said that name is served over TLS.
func (po PublicOrigins) Middleware(next http.Handler) http.Handler {
	if len(po) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if slices.Contains(po, "https://"+strings.TrimSuffix(strings.ToLower(r.Host), ":443")) {
			r = r.WithContext(context.WithValue(r.Context(), publicHTTPSKey{}, true))
		}
		next.ServeHTTP(w, r)
	})
}

// ExternalHTTPS reports whether the browser reached the Control Plane over HTTPS, to choose cookie attributes: TLS
// here, a trusted proxy's X-Forwarded-Proto, or an https public origin. The last one rests on the Host header, which
// a client controls, so never use this to decide that a transport is protected (see ForwardedProto for that).
func ExternalHTTPS(r *http.Request) bool {
	marked, _ := r.Context().Value(publicHTTPSKey{}).(bool)
	return r.TLS != nil || ForwardedProto(r) == "https" || marked
}

// Router is the part of http.ServeMux a bounded context's Register needs: adding a route. Modules take it instead of
// the concrete mux so a test can record every registered pattern without reflecting over net/http (KIN-461).
type Router interface {
	Handle(pattern string, handler http.Handler)
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

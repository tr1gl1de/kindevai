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

// Middleware rewrites RemoteAddr to the real client when the request comes through a trusted proxy: it walks
// X-Forwarded-For from the right and takes the first address that is not itself a trusted proxy.
func (tp TrustedProxies) Middleware(next http.Handler) http.Handler {
	if len(tp) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer, err := netip.ParseAddrPort(r.RemoteAddr)
		if err == nil && tp.trusted(peer.Addr()) {
			r = r.WithContext(context.WithValue(r.Context(), viaProxyKey{}, viaProxy{
				peer: peer.Addr().Unmap(), proto: strings.ToLower(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto"))),
			}))
			// All header lines: a proxy may append its own line instead of extending the one the client sent.
			hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
			for i := len(hops) - 1; i >= 0; i-- {
				a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
				if err != nil {
					break
				}
				if !tp.trusted(a) {
					r2 := r.Clone(r.Context())
					r2.RemoteAddr = netip.AddrPortFrom(a.Unmap(), 0).String()
					r = r2
					break
				}
			}
		}
		next.ServeHTTP(w, r)
	})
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

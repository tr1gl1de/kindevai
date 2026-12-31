package tgtransport_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/tgtransport"
)

// Secrets of the tests: none of them may appear in an error or a log line.
const (
	botToken      = "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw_"
	proxyUser     = "proxy-login-7f3a"
	proxyPassword = "pr0xy-P@ss/w0rd+9c1e"
)

// apiServer is a fake Bot API: it counts the requests that reach it and answers getMe.
type apiServer struct {
	*httptest.Server
	hits atomic.Int64
}

func newAPI(t *testing.T) *apiServer {
	t.Helper()
	a := &apiServer{}
	a.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		a.hits.Add(1)
		_, _ = io.WriteString(w, `{"ok":true,"result":{"username":"kindev_bot"}}`)
	}))
	t.Cleanup(a.Close)
	return a
}

func (a *apiServer) getMe() string { return a.URL + "/bot" + botToken + "/getMe" }

// syncBuffer is a log sink several goroutines may write to.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newLogger() (*slog.Logger, *syncBuffer) {
	buf := &syncBuffer{}
	return slog.New(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})), buf
}

func newProvider(t *testing.T, o tgtransport.Options) *tgtransport.Provider {
	t.Helper()
	p := tgtransport.New(o)
	t.Cleanup(p.Close)
	return p
}

// get performs GET url through the provider's current client.
func get(t *testing.T, p *tgtransport.Provider, url string) (*http.Response, error) {
	t.Helper()
	c, err := p.Client(t.Context(), 0)
	if err != nil {
		t.Fatalf("Client: %v", err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(req)
	if resp != nil {
		t.Cleanup(func() { _ = resp.Body.Close() })
	}
	return resp, err
}

func mustOK(t *testing.T, resp *http.Response, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("request failed: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || !bytes.Contains(body, []byte("kindev_bot")) {
		t.Fatalf("answer = %d %s", resp.StatusCode, body)
	}
}

func splitAddr(t *testing.T, addr string) (string, int) {
	t.Helper()
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return host, n
}

func proxyAt(t *testing.T, scheme, addr string) *tgtransport.Proxy {
	t.Helper()
	host, port := splitAddr(t, addr)
	return &tgtransport.Proxy{Scheme: scheme, Host: host, Port: port, Username: proxyUser, Password: proxyPassword}
}

// socksServer is a minimal SOCKS5 server (RFC 1928, username/password of RFC 1929, CONNECT only).
type socksServer struct {
	ln    net.Listener
	wg    sync.WaitGroup
	mu    sync.Mutex
	conns map[net.Conn]struct{}
	creds []string // "user:password" of every authentication attempt
	dests []string // CONNECT targets
}

func newSOCKS(t *testing.T) *socksServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &socksServer{ln: ln, conns: map[net.Conn]struct{}{}}
	s.wg.Go(func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.track(c)
			s.wg.Go(func() { s.serve(c) })
		}
	})
	t.Cleanup(func() {
		_ = ln.Close()
		s.mu.Lock()
		for c := range s.conns {
			_ = c.Close()
		}
		s.mu.Unlock()
		s.wg.Wait()
	})
	return s
}

func (s *socksServer) track(c net.Conn) {
	s.mu.Lock()
	s.conns[c] = struct{}{}
	s.mu.Unlock()
}

func (s *socksServer) seen() (creds, dests []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.creds...), append([]string(nil), s.dests...)
}

func (s *socksServer) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	if err := s.handshake(c); err != nil {
		return
	}
}

var errSOCKS = errors.New("socks: refused")

func (s *socksServer) handshake(c net.Conn) error {
	head := make([]byte, 2)
	if _, err := io.ReadFull(c, head); err != nil || head[0] != 5 {
		return errSOCKS
	}
	methods := make([]byte, head[1])
	if _, err := io.ReadFull(c, methods); err != nil {
		return err
	}
	if !bytes.Contains(methods, []byte{2}) { // only username/password is accepted
		_, _ = c.Write([]byte{5, 0xff})
		return errSOCKS
	}
	if _, err := c.Write([]byte{5, 2}); err != nil {
		return err
	}
	field := func() (string, error) {
		n := make([]byte, 1)
		if _, err := io.ReadFull(c, n); err != nil {
			return "", err
		}
		v := make([]byte, n[0])
		_, err := io.ReadFull(c, v)
		return string(v), err
	}
	if _, err := io.ReadFull(c, head[:1]); err != nil {
		return err
	}
	user, err := field()
	if err != nil {
		return err
	}
	pass, err := field()
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.creds = append(s.creds, user+":"+pass)
	s.mu.Unlock()
	if user != proxyUser || pass != proxyPassword {
		_, _ = c.Write([]byte{1, 1})
		return errSOCKS
	}
	if _, err := c.Write([]byte{1, 0}); err != nil {
		return err
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(c, req); err != nil || req[1] != 1 {
		return errSOCKS
	}
	var host string
	switch req[3] {
	case 1, 4:
		ip := make([]byte, map[byte]int{1: 4, 4: 16}[req[3]])
		if _, err := io.ReadFull(c, ip); err != nil {
			return err
		}
		host = net.IP(ip).String()
	case 3:
		if host, err = field(); err != nil {
			return err
		}
	default:
		return errSOCKS
	}
	port := make([]byte, 2)
	if _, err := io.ReadFull(c, port); err != nil {
		return err
	}
	dest := net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(port))))
	s.mu.Lock()
	s.dests = append(s.dests, dest)
	s.mu.Unlock()
	up, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", dest)
	if err != nil {
		_, _ = c.Write([]byte{5, 4, 0, 1, 0, 0, 0, 0, 0, 0}) // host unreachable
		return err
	}
	s.track(up)
	defer func() { _ = up.Close() }()
	if _, err := c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return err
	}
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(up, c); done <- struct{}{} }()
	go func() { _, _ = io.Copy(c, up); done <- struct{}{} }()
	<-done
	_ = c.Close()
	_ = up.Close()
	<-done
	return nil
}

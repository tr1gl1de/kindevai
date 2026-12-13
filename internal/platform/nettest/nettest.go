// Package nettest gives tests a TCP address that refuses connections for as long as the test runs. The port of a closed
// test server does not: the kernel soon hands it to another test, whose server then answers (KIN-302). Import it only
// from tests.
package nettest

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// HoldAddr returns a loopback address with a port held until the test ends. Its socket is bound but never listens, so
// connections are refused and nobody else is given the port; only Listen can serve on it meanwhile.
func HoldAddr(t testing.TB) string {
	t.Helper()
	addr, err := hold(t, unix.AF_INET, &unix.SockaddrInet4{Addr: netip.MustParseAddr("127.0.0.1").As4()})
	if err != nil { // as in httptest: 127.0.0.1 may be unavailable (WSL2 shares its ports with Windows)
		addr, err = hold(t, unix.AF_INET6, &unix.SockaddrInet6{Addr: netip.IPv6Loopback().As16()})
	}
	if err != nil {
		t.Fatalf("holding a port: %v", err)
	}
	return addr
}

func hold(t testing.TB, family int, sa unix.Sockaddr) (string, error) {
	syscall.ForkLock.RLock() // no child process started meanwhile inherits the socket
	fd, err := unix.Socket(family, unix.SOCK_STREAM, 0)
	if err == nil {
		unix.CloseOnExec(fd)
	}
	syscall.ForkLock.RUnlock()
	if err != nil {
		return "", err
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEPORT, 1); err != nil {
		return "", err
	}
	if err := unix.Bind(fd, sa); err != nil {
		return "", err
	}
	bound, err := unix.Getsockname(fd)
	if err != nil {
		return "", err
	}
	if v6, ok := bound.(*unix.SockaddrInet6); ok {
		return (&net.TCPAddr{IP: v6.Addr[:], Port: v6.Port}).String(), nil
	}
	v4 := bound.(*unix.SockaddrInet4)
	return (&net.TCPAddr{IP: v4.Addr[:], Port: v4.Port}).String(), nil
}

// Listen serves on an address from HoldAddr. Once the listener is closed the address refuses connections again, and
// the next Listen gets the same port. Port 0 is an ordinary listener on a free port.
func Listen(ctx context.Context, addr string) (net.Listener, error) {
	if strings.HasSuffix(addr, ":0") {
		return new(net.ListenConfig).Listen(ctx, "tcp", addr)
	}
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var err error
		if cerr := c.Control(func(fd uintptr) {
			err = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
		}); cerr != nil {
			return cerr
		}
		return err
	}}
	return lc.Listen(ctx, "tcp", addr)
}

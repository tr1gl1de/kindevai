package nettest_test

import (
	"errors"
	"net"
	"syscall"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/platform/nettest"
)

func refused(t *testing.T, addr string) {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err == nil {
		_ = c.Close()
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("dial %s: %v, want a refusal", addr, err)
	}
}

// KIN-302: a held address refuses connections and no other listener can take its port.
func TestHeldAddrRefusesAndStaysTaken(t *testing.T) {
	t.Parallel()
	addr := nettest.HoldAddr(t)
	refused(t, addr)
	if l, err := net.Listen("tcp", addr); !errors.Is(err, syscall.EADDRINUSE) {
		if err == nil {
			_ = l.Close()
		}
		t.Fatalf("a foreign listener on %s: %v, want address in use", addr, err)
	}
	refused(t, addr)
}

// KIN-302: a server restarts on its held address: it is served, refused while the server is down, and served again.
func TestListenAgainOnAHeldAddr(t *testing.T) {
	t.Parallel()
	addr := nettest.HoldAddr(t)
	for range 3 {
		l, err := nettest.Listen(t.Context(), addr)
		if err != nil {
			t.Fatal(err)
		}
		c, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		s, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		_ = s.Close() // the server side closes first: its port lingers in TIME_WAIT
		_ = c.Close()
		_ = l.Close()
		refused(t, addr)
	}
}

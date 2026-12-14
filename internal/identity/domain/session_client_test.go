package domain

import (
	"bytes"
	"crypto/rand"
	"strings"
	"testing"
	"time"
)

// KIN-176: a session has a public id for the sessions list that is neither the token nor its stored hash.
func TestNewSessionHasPublicID(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	plain, s, err := NewSession(rand.Reader, "u1", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.ID) != 32 || strings.Trim(s.ID, "0123456789abcdef") != "" {
		t.Fatalf("id = %q, want 32 lowercase hex characters", s.ID)
	}
	if strings.Contains(plain, s.ID) || bytes.Contains([]byte(plain), []byte(s.ID)) {
		t.Fatalf("id %q is derived from the token", s.ID)
	}
	_, other, _ := NewSession(rand.Reader, "u1", now)
	if other.ID == s.ID {
		t.Fatal("two sessions got the same id")
	}
	if _, _, err := NewSession(bytes.NewReader(make([]byte, 40)), "u1", now); err == nil {
		t.Fatal("a short random source must fail instead of yielding a predictable id")
	}
}

// KIN-176: the address is kept only as its network (IPv4 /24, IPv6 /48) — enough to tell "home" from "elsewhere",
// never the full address and no location.
func TestSessionClientAddressHint(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"203.0.113.77", "203.0.113.0/24"},
		{"::ffff:198.51.100.9", "198.51.100.0/24"},
		{"2001:db8:abcd:12:34::1", "2001:db8:abcd::/48"},
		{"127.0.0.1", "127.0.0.0/24"},
		{"unknown", ""},
		{"", ""},
		{"fe80::1%eth0", "fe80::/48"},
	} {
		if got := NewSessionClient("", tc.in).AddressHint; got != tc.want {
			t.Errorf("hint(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSessionClientUserAgentIsBounded(t *testing.T) {
	t.Parallel()
	c := NewSessionClient("Mozilla/5.0\x00\n(evil)"+strings.Repeat("я", 400), "")
	if strings.ContainsAny(c.UserAgent, "\x00\n") {
		t.Fatalf("control characters kept: %q", c.UserAgent)
	}
	if len(c.UserAgent) > MaxSessionUserAgent || !strings.HasPrefix(c.UserAgent, "Mozilla/5.0(evil)") {
		t.Fatalf("user agent = %d bytes %q", len(c.UserAgent), c.UserAgent[:20])
	}
	if !strings.HasSuffix(c.UserAgent, "я") { // cut on a rune boundary
		t.Fatalf("user agent cut inside a rune: %q", c.UserAgent[len(c.UserAgent)-4:])
	}
}

func TestSessionClientBrowserAndOS(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ ua, browser, os string }{
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome", "Windows"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0", "Edge", "Windows"},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15", "Safari", "macOS"},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "Firefox", "Linux"},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) CriOS/131.0 Mobile/15E148 Safari/604.1", "Chrome", "iOS"},
		{"Mozilla/5.0 (iPad; CPU OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", "Safari", "iPadOS"},
		{"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36 Telegram-Android/11.4.2", "Telegram", "Android"},
		{"Mozilla/5.0 (Linux; Android 14; SM-S918B) AppleWebKit/537.36 (KHTML, like Gecko) SamsungBrowser/26.0 Chrome/122.0.0.0 Mobile Safari/537.36", "Samsung Internet", "Android"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 YaBrowser/24.12.0.0 Safari/537.36", "Yandex Browser", "Windows"},
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 OPR/115.0.0.0", "Opera", "Windows"},
		{"Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Chrome", "ChromeOS"},
		{"curl/8.5.0", "", ""},
		{"", "", ""},
	} {
		c := NewSessionClient(tc.ua, "")
		if c.Browser() != tc.browser || c.OS() != tc.os {
			t.Errorf("%q = %q on %q, want %q on %q", tc.ua, c.Browser(), c.OS(), tc.browser, tc.os)
		}
	}
}

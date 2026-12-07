package domain

import (
	"errors"
	"net/netip"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxSessionUserAgent bounds the stored User-Agent (bytes); browsers send far less.
const MaxSessionUserAgent = 256

// ErrCurrentSession: the sessions list does not end the session that asks — that is logout (KIN-176).
var ErrCurrentSession = errors.New("this is the current session: sign out instead")

// SessionClient is what a session remembers about the browser that opened it (KIN-176): enough for its owner to
// recognise the session in the list, never the full address and no location.
type SessionClient struct {
	UserAgent   string // control characters removed, at most MaxSessionUserAgent bytes
	AddressHint string // the client's network: IPv4 /24 or IPv6 /48; "" when unknown
}

// NewSessionClient keeps a bounded User-Agent and only the network of address.
func NewSessionClient(userAgent, address string) SessionClient {
	ua := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, userAgent)
	for len(ua) > MaxSessionUserAgent {
		_, size := utf8.DecodeLastRuneInString(ua)
		ua = ua[:len(ua)-size]
	}
	return SessionClient{UserAgent: ua, AddressHint: addressHint(address)}
}

func addressHint(address string) string {
	a, err := netip.ParseAddr(address)
	if err != nil {
		return ""
	}
	a = a.WithZone("").Unmap()
	bits := 48
	if a.Is4() {
		bits = 24
	}
	p, err := a.Prefix(bits)
	if err != nil {
		return ""
	}
	return p.String()
}

// Browser names the browser in the User-Agent, or "" when it is not recognised. Order matters: most browsers also
// claim to be Chrome and Safari.
func (c SessionClient) Browser() string {
	ua := c.UserAgent
	for _, b := range []struct{ token, name string }{
		{"Telegram-", "Telegram"}, // Telegram's in-app WebView (Mini App)
		{"Edg", "Edge"},
		{"OPR/", "Opera"},
		{"Opera", "Opera"},
		{"YaBrowser/", "Yandex Browser"},
		{"SamsungBrowser/", "Samsung Internet"},
		{"Firefox/", "Firefox"},
		{"FxiOS/", "Firefox"},
		{"CriOS/", "Chrome"},
		{"Chrome/", "Chrome"},
		{"Chromium/", "Chrome"},
	} {
		if strings.Contains(ua, b.token) {
			return b.name
		}
	}
	if strings.Contains(ua, "Safari/") && strings.Contains(ua, "Version/") {
		return "Safari"
	}
	return ""
}

// OS names the operating system in the User-Agent, or "" when it is not recognised.
func (c SessionClient) OS() string {
	ua := c.UserAgent
	for _, o := range []struct{ token, name string }{
		{"iPhone", "iOS"},
		{"iPod", "iOS"},
		{"iPad", "iPadOS"},
		{"Android", "Android"},
		{"CrOS", "ChromeOS"},
		{"Windows", "Windows"},
		{"Macintosh", "macOS"},
		{"Mac OS X", "macOS"},
		{"Linux", "Linux"},
	} {
		if strings.Contains(ua, o.token) {
			return o.name
		}
	}
	return ""
}

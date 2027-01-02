package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestNewUpdateMode(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]UpdateMode{"on_demand": UpdateOnDemand, "always": UpdateAlways} {
		if got, err := NewUpdateMode(in); err != nil || got != want {
			t.Errorf("NewUpdateMode(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "webhook", "ALWAYS", " always"} {
		var ve *ValidationError
		if _, err := NewUpdateMode(in); !errors.As(err, &ve) || ve.Field != "updateMode" || ve.Code != "update_mode" {
			t.Errorf("NewUpdateMode(%q) error = %v", in, err)
		}
	}
}

// AC: the proxy address is validated: scheme http/https/socks5, a host, a port 1–65535, nothing else.
func TestNewProxyAddressAccepts(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]ProxyAddress{
		"http://proxy.example.com:3128":   {Scheme: ProxyHTTP, Host: "proxy.example.com", Port: 3128},
		"HTTPS://Proxy.Example.com:8443/": {Scheme: ProxyHTTPS, Host: "proxy.example.com", Port: 8443},
		"  socks5://127.0.0.1:1080 ":      {Scheme: ProxySOCKS5, Host: "127.0.0.1", Port: 1080},
		"socks5://[2001:db8::1]:65535":    {Scheme: ProxySOCKS5, Host: "2001:db8::1", Port: 65535},
		"http://localhost:1":              {Scheme: ProxyHTTP, Host: "localhost", Port: 1},
	} {
		got, err := NewProxyAddress(in)
		if err != nil || got != want {
			t.Errorf("NewProxyAddress(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	a, _ := NewProxyAddress("socks5://[2001:db8::1]:1080")
	if a.String() != "socks5://[2001:db8::1]:1080" || a.IsZero() || !(ProxyAddress{}).IsZero() || (ProxyAddress{}).String() != "" {
		t.Errorf("String() = %q", a.String())
	}
}

func TestNewProxyAddressRejects(t *testing.T) {
	t.Parallel()
	const secret = "s3cr3t-value"
	for in, code := range map[string]string{
		"":                                 "proxy_url_required",
		"proxy.example.com:3128":           "proxy_url_format",
		"://x":                             "proxy_url_format",
		"http://proxy.exa\nmple.com:3128":  "proxy_url_format",
		"http://pro xy:3128":               "proxy_url_format",
		"ftp://proxy.example.com:21":       "proxy_scheme",
		"socks4://proxy.example.com:1080":  "proxy_scheme",
		"socks5h://proxy.example.com:1080": "proxy_scheme",
		"http://:3128":                     "proxy_host",
		"http://-bad-.example.com:3128":    "proxy_host",
		"http://exa_mple.com:3128":         "proxy_host",
		"http://" + strings.Repeat("a", 64) + ".example.com:3128": "proxy_host",
		"http://" + strings.Repeat("a.", 140) + "com:3128":        "proxy_url_format",
		"http://proxy.example.com":                                "proxy_port",
		"http://proxy.example.com:0":                              "proxy_port",
		"http://proxy.example.com:65536":                          "proxy_port",
		"http://proxy.example.com:http":                           "proxy_url_format",
		"http://proxy.example.com:3128/path":                      "proxy_url_path",
		"http://proxy.example.com:3128?x=1":                       "proxy_url_query",
		"http://proxy.example.com:3128?":                          "proxy_url_query",
		"http://proxy.example.com:3128#frag":                      "proxy_url_query",
		"http://user:" + secret + "@proxy:3128":                   "proxy_url_credentials",
		"http://user@proxy.example.com:3128":                      "proxy_url_credentials",
		"http:proxy.example.com:3128":                             "proxy_url_format",
	} {
		_, err := NewProxyAddress(in)
		var ve *ValidationError
		if !errors.As(err, &ve) || ve.Field != "proxyUrl" || ve.Code != code {
			t.Errorf("NewProxyAddress(%q) error = %v, want code %s", in, err, code)
			continue
		}
		// AC: a ValidationError never carries the input (it may hold credentials).
		if strings.Contains(err.Error(), secret) || in != "" && len(in) > 8 && strings.Contains(err.Error(), in) {
			t.Errorf("error of %q carries the input: %v", in, err)
		}
	}
}

func TestNewProxyCredentials(t *testing.T) {
	t.Parallel()
	c, err := NewProxyCredentials(" bot ", " pa ss ")
	if err != nil || c.Username != "bot" || c.Password != " pa ss " {
		t.Fatalf("credentials = %#v, %v", c.Username, err)
	}
	if c, err := NewProxyCredentials("token-only", ""); err != nil || c.IsZero() {
		t.Fatalf("empty password = %v", err)
	}
	for _, tc := range []struct{ user, pass, field, code string }{
		{"", "pw", "proxyUsername", "proxy_username_required"},
		{"a:b", "pw", "proxyUsername", "proxy_username_format"},
		{"a\nb", "pw", "proxyUsername", "proxy_username_format"},
		{strings.Repeat("u", 256), "pw", "proxyUsername", "proxy_username_format"},
		{"bot", "p\x00w", "proxyPassword", "proxy_password_format"},
		{"bot", strings.Repeat("p", 256), "proxyPassword", "proxy_password_format"},
	} {
		_, err := NewProxyCredentials(tc.user, tc.pass)
		var ve *ValidationError
		if !errors.As(err, &ve) || ve.Field != tc.field || ve.Code != tc.code {
			t.Errorf("NewProxyCredentials(%q, …) error = %v, want %s/%s", tc.user, err, tc.field, tc.code)
		}
	}
}

// AC: proxy credentials never reach a log line, a formatted string or JSON by accident.
func TestProxyCredentialsAreRedactedEverywhere(t *testing.T) {
	t.Parallel()
	c, err := NewProxyCredentials("proxy-user", "hunter2-secret")
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	l := slog.New(slog.NewJSONHandler(&log, nil))
	l.Info("x", "credentials", c, "ptr", &c)
	js, _ := json.Marshal(struct{ C ProxyCredentials }{c})
	out := log.String() + fmt.Sprintf("%v %+v %#v %s %q %v", c, c, c, c, c, &c) + string(js)
	if strings.Contains(out, "hunter2") || strings.Contains(out, "proxy-user") {
		t.Fatalf("credentials leaked: %s", out)
	}
	back, err := ParseProxyCredentials(c.Encode())
	if err != nil || back != c {
		t.Fatalf("round trip = %v", err)
	}
	if _, err := ParseProxyCredentials("not json: hunter2-secret"); err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Fatalf("parse error = %v", err)
	}
}

func TestDefaultConnectionPollsOnDemandWithoutProxy(t *testing.T) {
	t.Parallel()
	c := DefaultTelegramConnection()
	if c.Mode != UpdateOnDemand || !c.Proxy.IsZero() || c.Generation != 0 {
		t.Fatalf("default = %+v", c)
	}
}

func TestConnectionCheckLifecycle(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	c := NewConnectionCheck("chk1", 7, now)
	if c.State != CheckPending || c.Generation != 7 || !c.RequestedAt.Equal(now) || c.FinishedAt != nil {
		t.Fatalf("new = %+v", c)
	}
	if !c.Waiting(now.Add(ConnectionCheckTimeout-time.Second)) || c.Waiting(now.Add(ConnectionCheckTimeout)) {
		t.Fatal("a pending check waits for ConnectionCheckTimeout")
	}
	// A check nobody finished is shown as failed, not as running forever.
	if v := c.At(now.Add(ConnectionCheckTimeout)); v.State != CheckFailed || v.Reason != CheckReasonExpired || v.FinishedAt == nil {
		t.Fatalf("expired view = %+v", v)
	}
	if v := c.At(now.Add(time.Second)); v.State != CheckPending {
		t.Fatalf("fresh view = %+v", v)
	}

	ok := c
	if !ok.Succeed("@Kindev_Bot", now.Add(time.Second)) || ok.State != CheckOK || ok.BotUsername != "Kindev_Bot" || ok.Reason != "" ||
		ok.FinishedAt == nil || ok.Waiting(now.Add(2*time.Second)) {
		t.Fatalf("ok = %+v", ok)
	}
	if ok.Fail(CheckReasonTimeout, now.Add(3*time.Second)) || ok.State != CheckOK {
		t.Fatal("a finished check does not change")
	}
	// The username comes from the network: anything odd is dropped rather than shown.
	odd := c
	odd.Succeed("<script>alert(1)</script>", now)
	if odd.State != CheckOK || odd.BotUsername != "" {
		t.Fatalf("odd username = %+v", odd)
	}

	for _, r := range CheckReasons {
		f := c
		if !f.Fail(r, now) || f.State != CheckFailed || f.Reason != r || f.BotUsername != "" {
			t.Errorf("fail %s = %+v", r, f)
		}
	}
	f := c
	f.Fail("dial tcp 10.0.0.1: password=hunter2", now)
	if f.Reason != CheckReasonUnknown {
		t.Fatalf("free text became a reason: %q", f.Reason)
	}
}

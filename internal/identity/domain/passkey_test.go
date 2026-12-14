package domain_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/identity/domain"
)

func TestNewPasskeyName(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"  MacBook Touch ID ", "MacBook Touch ID", true},
		{"Ключ", "Ключ", true},
		{strings.Repeat("я", 64), strings.Repeat("я", 64), true},
		{strings.Repeat("я", 65), "", false},
		{"   ", "", false},
		{"bad\nname", "", false},
	} {
		got, err := domain.NewPasskeyName(tc.in)
		if tc.ok != (err == nil) || string(got) != tc.want {
			t.Errorf("NewPasskeyName(%q) = %q, %v", tc.in, got, err)
		}
		var ve *domain.ValidationError
		if !tc.ok && (!errors.As(err, &ve) || ve.Code != "passkey_name_format") {
			t.Errorf("NewPasskeyName(%q) error = %v, want passkey_name_format", tc.in, err)
		}
	}
}

func TestCheckPasskeyLimit(t *testing.T) {
	t.Parallel()
	if err := domain.CheckPasskeyLimit(domain.MaxPasskeysPerUser - 1); err != nil {
		t.Fatalf("9 passkeys: %v", err)
	}
	if err := domain.CheckPasskeyLimit(domain.MaxPasskeysPerUser); !errors.Is(err, domain.ErrPasskeyLimit) {
		t.Fatalf("10 passkeys: %v, want ErrPasskeyLimit", err)
	}
}

func TestNewUserHandleIsRandom64Bytes(t *testing.T) {
	t.Parallel()
	a, err := domain.NewUserHandle(bytes.NewReader(bytes.Repeat([]byte{7}, 64)))
	if err != nil || len(a) != 64 || a[0] != 7 {
		t.Fatalf("handle = %x, %v", a, err)
	}
	if _, err := domain.NewUserHandle(bytes.NewReader(nil)); err == nil {
		t.Fatal("want error from an empty random source")
	}
}

func TestNewChallenge(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	rnd := bytes.NewReader(append(bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)...))
	id, c, err := domain.NewChallenge(rnd, domain.PurposeRegister, "u1", []byte("sess"), "", now)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Value) != 32 || c.Value[0] != 2 {
		t.Errorf("challenge value = %x, want 32 bytes from the random source", c.Value)
	}
	if id == "" || !bytes.Equal(c.IDHash, domain.HashChallengeID(id)) || bytes.Contains([]byte(id), c.Value) {
		t.Errorf("id %q must be opaque and stored only as its hash", id)
	}
	if !c.ExpiresAt.Equal(now.Add(5*time.Minute)) || c.UserID != "u1" || c.Purpose != domain.PurposeRegister {
		t.Errorf("challenge = %+v", c)
	}
	_, l, _ := domain.NewChallenge(bytes.NewReader(make([]byte, 64)), domain.PurposeLogin, "", nil, "", now)
	if !l.ExpiresAt.Equal(now.Add(2 * time.Minute)) {
		t.Errorf("login challenge expires %v, want 2 min", l.ExpiresAt)
	}
	_, su, _ := domain.NewChallenge(bytes.NewReader(make([]byte, 64)), domain.PurposeStepUp, "u1", []byte("sess"), "terminal:r1", now)
	if !su.ExpiresAt.Equal(now.Add(domain.StepUpChallengeTTL)) || su.Scope != "terminal:r1" {
		t.Errorf("step-up challenge = %+v, want scope kept and %v TTL", su, domain.StepUpChallengeTTL)
	}
}

func TestCheckSignCount(t *testing.T) {
	t.Parallel()
	cases := []struct {
		stored, got uint32
		ok          bool
	}{
		{0, 0, true},  // authenticators without a counter (most synced passkeys) always report 0
		{0, 1, true},  // first use of a counting authenticator
		{5, 6, true},  // advanced
		{5, 5, false}, // repeated: a cloned key or a replayed assertion
		{5, 3, false}, // went back
		{5, 0, false}, // a counting authenticator suddenly reports 0
	}
	for _, c := range cases {
		err := domain.CheckSignCount(c.stored, c.got)
		if (err == nil) != c.ok || (err != nil && !errors.Is(err, domain.ErrPasskeyCloned)) {
			t.Errorf("CheckSignCount(%d, %d) = %v, want ok=%v", c.stored, c.got, err, c.ok)
		}
	}
}

func TestRecentSignIn(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	s := domain.Session{CreatedAt: now.Add(-9 * time.Minute), LastSeenAt: now}
	if !s.RecentSignIn(now) {
		t.Error("a session opened 9 min ago is a recent sign-in")
	}
	s.CreatedAt = now.Add(-11 * time.Minute)
	if s.RecentSignIn(now) {
		t.Error("a session opened 11 min ago is not a recent sign-in")
	}
}

func TestNewRelyingParty(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, publicURL string
		wantID          string
		wantOrigins     []string
		unavailable     string
		wantErr         bool
	}{
		{name: "none", publicURL: "", unavailable: ""},
		{name: "one https", publicURL: "https://Kindev.Example.com", wantID: "kindev.example.com",
			wantOrigins: []string{"https://kindev.example.com"}},
		{name: "default port dropped, subdomain kept", publicURL: "https://example.com:443, https://app.example.com:8443",
			wantID: "example.com", wantOrigins: []string{"https://example.com", "https://app.example.com:8443"}},
		{name: "other registrable domain", publicURL: "https://example.com,https://evil.org", wantErr: true},
		{name: "sibling host is not under the RP ID", publicURL: "https://a.example.com,https://b.example.com", wantErr: true},
		{name: "suffix trick", publicURL: "https://example.com,https://notexample.com", wantErr: true},
		{name: "ip host", publicURL: "https://10.0.0.5", unavailable: domain.PasskeyUnavailableIPHost},
		{name: "plain http", publicURL: "http://kindev.lan:8080", unavailable: domain.PasskeyUnavailableInsecure},
		{name: "http localhost", publicURL: "http://localhost:8080", wantID: "localhost",
			wantOrigins: []string{"http://localhost:8080"}},
		{name: "insecure secondary origin dropped", publicURL: "https://example.com,http://example.com",
			wantID: "example.com", wantOrigins: []string{"https://example.com"}},
		{name: "plain http foreign secondary origin", publicURL: "https://example.com,http://evil.test", wantErr: true},
		{name: "path", publicURL: "https://example.com/app", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := domain.NewRelyingParty(tc.publicURL)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("want a startup error, got %+v", cfg)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Unavailable != tc.unavailable {
				t.Fatalf("unavailable = %q, want %q", cfg.Unavailable, tc.unavailable)
			}
			if tc.wantID == "" {
				if cfg.Fixed != nil {
					t.Fatalf("fixed RP = %+v, want none", cfg.Fixed)
				}
				return
			}
			if cfg.Fixed == nil || cfg.Fixed.ID != tc.wantID || strings.Join(cfg.Fixed.Origins, " ") != strings.Join(tc.wantOrigins, " ") {
				t.Fatalf("RP = %+v, want %s %v", cfg.Fixed, tc.wantID, tc.wantOrigins)
			}
		})
	}
}

func TestRelyingPartyConfigFor(t *testing.T) {
	t.Parallel()
	fixed, _ := domain.NewRelyingParty("https://kindev.example.com")
	// A configured RP never depends on the Host the request names.
	rp, err := fixed.For("evil.example.org", false)
	if err != nil || rp.ID != "kindev.example.com" {
		t.Fatalf("fixed RP for a foreign host = %+v, %v", rp, err)
	}
	local, _ := domain.NewRelyingParty("")
	rp, err = local.For("LOCALHOST:8247", true)
	if err != nil || rp.ID != "localhost" || len(rp.Origins) != 1 || rp.Origins[0] != "http://localhost:8247" {
		t.Fatalf("local RP = %+v, %v", rp, err)
	}
	for _, tc := range []struct {
		host     string
		loopback bool
		reason   string
	}{
		{"localhost:8247", false, domain.PasskeyUnavailableNoPublicURL},
		{"kindev.lan:8247", true, domain.PasskeyUnavailableNoPublicURL},
		{"127.0.0.1:8247", true, domain.PasskeyUnavailableIPHost},
	} {
		_, err := local.For(tc.host, tc.loopback)
		var ue *domain.PasskeysUnavailableError
		if !errors.As(err, &ue) || ue.Reason != tc.reason {
			t.Errorf("For(%q, %v) = %v, want unavailable %s", tc.host, tc.loopback, err, tc.reason)
		}
	}
	ip, _ := domain.NewRelyingParty("https://10.0.0.5")
	if _, err := ip.For("10.0.0.5", false); !errors.Is(err, domain.ErrPasskeysUnavailable) {
		t.Fatalf("ip RP = %v, want unavailable", err)
	}
}

func TestLoginChallengeTTL(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	_, c, err := domain.NewChallenge(bytes.NewReader(bytes.Repeat([]byte{1}, 64)), domain.PurposeLogin, "", nil, "", now)
	if err != nil || c.ExpiresAt.Sub(now) != 2*time.Minute || c.UserID != "" || c.SessionHash != nil {
		t.Fatalf("login challenge %+v, %v", c, err)
	}
}

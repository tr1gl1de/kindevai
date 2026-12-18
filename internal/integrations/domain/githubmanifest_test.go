package domain

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

var mt0 = time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)

func openManifest(t *testing.T, o ManifestOptions) GitHubManifest {
	t.Helper()
	m, err := NewGitHubManifest("FLOWID123456", "owner1", []byte("session-a"), o, "https://panel.example.com", 0, mt0)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// AC: the state works once, only for the session that started the flow, and not after it expired.
func TestManifestStateIsSingleUseAndBoundToTheSession(t *testing.T) {
	t.Parallel()
	sess := []byte("session-a")
	m := openManifest(t, ManifestOptions{})
	if err := m.Return("owner1", sess, "", mt0); !errors.Is(err, ErrManifestState) {
		t.Fatalf("return before leaving: %v", err)
	}
	if err := m.Leave("owner1", []byte("session-b"), "s1", mt0); !errors.Is(err, ErrManifestState) {
		t.Fatalf("leave from another session: %v", err)
	}
	for _, st := range []string{"s1", "s2"} {
		if err := m.Leave("owner1", sess, st, mt0); err != nil {
			t.Fatal(err)
		}
	}
	for name, try := range map[string]func(GitHubManifest) error{
		"superseded state": func(m GitHubManifest) error { return m.Return("owner1", sess, "s1", mt0) },
		"wrong state":      func(m GitHubManifest) error { return m.Return("owner1", sess, "nope", mt0) },
		"empty state":      func(m GitHubManifest) error { return m.Return("owner1", sess, "", mt0) },
		"other session":    func(m GitHubManifest) error { return m.Return("owner1", []byte("session-b"), "s2", mt0) },
		"no session":       func(m GitHubManifest) error { return m.Return("owner1", nil, "s2", mt0) },
		"other owner":      func(m GitHubManifest) error { return m.Return("owner2", sess, "s2", mt0) },
		"expired":          func(m GitHubManifest) error { return m.Return("owner1", sess, "s2", mt0.Add(ManifestTTL)) },
	} {
		if err := try(m); !errors.Is(err, ErrManifestState) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := m.Return("owner1", sess, "s2", mt0.Add(time.Minute)); err != nil || m.Status != ManifestExchanging {
		t.Fatalf("return: %v %s", err, m.Status)
	}
	if err := m.Return("owner1", sess, "s2", mt0.Add(time.Minute)); !errors.Is(err, ErrManifestState) {
		t.Fatalf("replayed state: %v", err)
	}
	if ManifestTTL > time.Hour {
		t.Fatal("the state must not outlive GitHub's hour")
	}
}

func TestManifestAtShowsOverdueFlowsAsFailed(t *testing.T) {
	t.Parallel()
	m := openManifest(t, ManifestOptions{})
	if got := m.At(mt0.Add(ManifestTTL)); got.Status != ManifestFailed || got.Code != ManifestExpired {
		t.Fatalf("open: %+v", got)
	}
	_ = m.Leave("owner1", []byte("session-a"), "s", mt0)
	_ = m.Return("owner1", []byte("session-a"), "s", mt0)
	if got := m.At(mt0.Add(ManifestExchangeTTL)); got.Status != ManifestFailed || got.Code != ManifestUnreachable {
		t.Fatalf("exchanging: %+v", got)
	}
	m.Finish("")
	if got := m.At(mt0.Add(24 * time.Hour)); got.Status != ManifestDone {
		t.Fatalf("done: %+v", got)
	}
}

// AC: permissions and events equal the manual guide, Workflows is never asked for, the App is private.
func TestManifestAsksForExactlyWhatIsNeeded(t *testing.T) {
	t.Parallel()
	full := openManifest(t, ManifestOptions{Administration: true, Webhook: true}).Manifest("https://hooks.example.com")
	b, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"name":"Kindevai flowid","url":"https://panel.example.com",` +
		`"description":"Kindevai: plans, pull requests and CI for your repositories.","public":false,` +
		`"redirect_url":"https://panel.example.com/integrations/github/callback","setup_url":"https://hooks.example.com/integrations",` +
		`"hook_attributes":{"url":"https://hooks.example.com/api/webhooks/github","active":true},` +
		`"default_permissions":{"administration":"write","checks":"read","contents":"write","metadata":"read","pull_requests":"write","statuses":"read"},` +
		`"default_events":["push","pull_request","check_suite","check_run"]}`
	if string(b) != want {
		t.Fatalf("manifest:\n%s\nwant\n%s", b, want)
	}
	if len(full.Name) > 34 { // GitHub's limit
		t.Fatalf("name too long: %q", full.Name)
	}
	// Without a webhook the events go too (GitHub refuses events without a hook); Administration can be left out.
	local := openManifest(t, ManifestOptions{}).Manifest("")
	b, _ = json.Marshal(local)
	for _, no := range []string{"hook_attributes", "default_events", "setup_url", "administration", "workflows"} {
		if strings.Contains(string(b), no) {
			t.Errorf("manifest without a webhook has %s: %s", no, b)
		}
	}
	if _, ok := AppPermissions[AdministrationPermission]; ok {
		t.Fatal("Administration must stay optional")
	}
}

func TestManifestURLForPersonalAndOrganisation(t *testing.T) {
	t.Parallel()
	if got := openManifest(t, ManifestOptions{}).ManifestURL("https://github.com", "a b"); got != "https://github.com/settings/apps/new?state=a+b" {
		t.Fatal(got)
	}
	if got := openManifest(t, ManifestOptions{Organization: " acme "}).ManifestURL("https://github.com", "s"); got != "https://github.com/organizations/acme/settings/apps/new?state=s" {
		t.Fatal(got)
	}
	for _, org := range []string{"../evil", "a/b", "-x", "a b", "acme?x=1"} {
		_, err := NewGitHubManifest("f", "o", []byte("s"), ManifestOptions{Organization: org}, "https://x", 0, mt0)
		var ve *ValidationError
		if !errors.As(err, &ve) || ve.Field != "organization" {
			t.Errorf("%q: %v", org, err)
		}
	}
}

func TestWebhookReachable(t *testing.T) {
	t.Parallel()
	for origin, want := range map[string]bool{
		"https://kindevai.example.com": true, "https://203.0.113.9:8443": true, "https://[2001:db8::1]": true,
		"": false, "http://kindevai.example.com": false, "https://localhost:8080": false, "https://127.0.0.1": false,
		"https://10.0.0.4": false, "https://192.168.1.2": false, "https://100.100.1.1": false, "https://[::1]": false,
		"https://[::ffff:10.0.0.1]": false, "https://nas": false, "https://panel.local": false, "https://panel.internal.": false,
	} {
		if got := WebhookReachable(origin); got != want {
			t.Errorf("%q = %v", origin, got)
		}
	}
}

func TestReturnOriginIsThisDashboardOnly(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ origin, host, want string }{
		{"http://localhost:8080", "localhost:8080", "http://localhost:8080"},
		{"https://Panel.example.com", "panel.example.com", "https://panel.example.com"},
		{"https://evil.example.com", "panel.example.com", ""},
		{"", "panel.example.com", ""}, {"null", "panel.example.com", ""},
		{"javascript://panel.example.com", "panel.example.com", ""}, {"https://panel.example.com/x", "panel.example.com", ""},
	} {
		got, err := ReturnOrigin(c.origin, c.host)
		if got != c.want || (err == nil) != (c.want != "") {
			t.Errorf("%q on %q = %q, %v", c.origin, c.host, got, err)
		}
	}
}

func TestNewManifestCodeRefusesPathTricks(t *testing.T) {
	t.Parallel()
	for _, bad := range []string{"", "a/b", "..", "a%2fb", "a b", strings.Repeat("a", 256)} {
		if _, err := NewManifestCode(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := NewManifestCode("a180b1a3d263c81bc6441d7b990bae27d4c10679"); err != nil {
		t.Fatal(err)
	}
}

// AC: an installation that has not approved a permission names it; Administration is reported apart (it is optional).
func TestInstallationStateNamesMissingPermissions(t *testing.T) {
	t.Parallel()
	s := Installation{ID: 7, Account: "acme", URL: "javascript:alert(1)",
		Permissions: map[string]string{"contents": "read", "checks": "write", "metadata": "read"}}.State()
	if !slices.Equal(s.Missing, []string{"contents", "pull_requests"}) || s.Runners || s.URL != "" {
		t.Fatalf("%+v", s)
	}
	s = Installation{URL: "https://github.com/settings/installations/7", Permissions: map[string]string{"contents": "write",
		"pull_requests": "write", "checks": "read", "metadata": "read", "administration": "write"}}.State()
	if len(s.Missing) != 0 || !s.Runners || s.URL == "" {
		t.Fatalf("%+v", s)
	}
}

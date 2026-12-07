package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var recoveryLink = regexp.MustCompile(`https://cp\.example\.com/recover#token=([A-Za-z0-9_-]{43})\n`)

// KIN-149 AC: `recover-owner` on the host works while serve runs and prints only a one-time link; the link sets
// a new Owner password, ends the old sessions and raises the Owner recovery alert.
func TestRecoverOwnerWhileServing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := run(t.Context(), []string{"recover-owner", "--data", dir}, io.Discard, io.Discard, nil); err == nil ||
		!strings.Contains(err.Error(), "no installation") {
		t.Fatalf("recover-owner on an empty directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "db")); !os.IsNotExist(err) {
		t.Fatal("recover-owner must not create a database")
	}
	base, stop := startServe(t, dir)
	defer stop()
	tok, _ := os.ReadFile(filepath.Join(dir, "secrets", "setup-token"))
	if code, body := call(t, "POST", base+"/api/setup", `{"token":"`+strings.TrimSpace(string(tok))+
		`","login":"owner","password":"correct horse battery","platformName":"Acme"}`); code != 201 {
		t.Fatalf("setup = %d %s", code, body)
	}
	old := ownerSession(t, base)

	var stdout, stderr bytes.Buffer
	if err := run(t.Context(), []string{"recover-owner", "--data", dir, "--public-url", "https://cp.example.com"},
		&stdout, &stderr, nil); err != nil {
		t.Fatalf("recover-owner: %v (%s)", err, stderr.String())
	}
	m := recoveryLink.FindStringSubmatch(stdout.String())
	if m == nil || strings.Count(stdout.String(), "\n") != 1 {
		t.Fatalf("stdout = %q, want only the link", stdout.String())
	}
	if !strings.Contains(stderr.String(), "15 minutes") || strings.Contains(stderr.String(), m[1]) {
		t.Fatalf("stderr = %q", stderr.String())
	}

	jar, _ := cookiejar.New(nil)
	s := session{t: t, base: base, client: &http.Client{Jar: jar}}
	if code, body := s.do("POST", "/api/auth/recover", `{"token":"`+m[1]+`","password":"a brand new owner secret"}`); code != 200 {
		t.Fatalf("recover = %d %s", code, body)
	}
	if code, _ := s.do("GET", "/api/auth/me", ""); code != 200 {
		t.Fatalf("recovered session = %d", code)
	}
	if code, _ := old.do("GET", "/api/auth/me", ""); code != 401 {
		t.Fatalf("old session = %d, want 401", code)
	}
	deadline := time.Now().Add(e2eWait)
	for {
		_, body := s.do("GET", "/api/alerts", "")
		if strings.Contains(body, `"owner_recovered"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no owner_recovered alert: %s", body)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestRecoveryOrigin(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"":                        defaultRecoveryOrigin,
		"https://cp.example.com/": "https://cp.example.com",
		"https://cp.example.com/x, https://b.test": "https://cp.example.com",
	} {
		if got, err := recoveryOrigin(in); err != nil || got != want {
			t.Errorf("recoveryOrigin(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := recoveryOrigin("ftp://x"); err == nil {
		t.Error("a non-http origin must be refused")
	}
}

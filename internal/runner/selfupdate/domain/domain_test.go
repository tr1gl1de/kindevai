package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
)

func v(s string) protocol.Version {
	x, ok := protocol.ParseVersion(s)
	if !ok {
		panic(s)
	}
	return x
}

// KIN-232: the runner derives the asset name itself from the validated version and its own platform.
func TestAssetName(t *testing.T) {
	t.Parallel()
	got, err := AssetName(v("1.5.0"), "linux", "amd64")
	if err != nil || got != "kindevai-runner_1.5.0_linux_amd64.tar.gz" {
		t.Fatalf("AssetName = %q, %v", got, err)
	}
	for _, p := range [][2]string{{"windows", "amd64"}, {"linux", "386"}, {"linux/../x", "amd64"}} {
		if _, err := AssetName(v("1.5.0"), p[0], p[1]); err == nil {
			t.Errorf("AssetName(%v) passed", p)
		}
	}
	if u := ReleaseFileURL("https://github.com/tr1gl1de/kindevai/releases/download/", v("1.5.0"), "SHA256SUMS"); u !=
		"https://github.com/tr1gl1de/kindevai/releases/download/v1.5.0/SHA256SUMS" {
		t.Fatalf("url %s", u)
	}
}

func TestChecksumFor(t *testing.T) {
	t.Parallel()
	h := strings.Repeat("ab", 32)
	sums := []byte(strings.Repeat("cd", 32) + "  kindevai_1.5.0_linux_amd64.tar.gz\n" + h + "  kindevai-runner_1.5.0_linux_amd64.tar.gz\n")
	got, err := ChecksumFor(sums, "kindevai-runner_1.5.0_linux_amd64.tar.gz")
	if err != nil || got[0] != 0xab {
		t.Fatalf("ChecksumFor = %x, %v", got, err)
	}
	if _, err := ChecksumFor([]byte(h+" *x.tar.gz\n"), "x.tar.gz"); err != nil {
		t.Fatalf("binary-mode line: %v", err)
	}
	for name, s := range map[string]string{
		"missing":   h + "  other.tar.gz\n",
		"twice":     h + "  x.tar.gz\n" + h + "  x.tar.gz\n",
		"short hex": "abcd  x.tar.gz\n",
		"not hex":   strings.Repeat("zz", 32) + "  x.tar.gz\n",
	} {
		if _, err := ChecksumFor([]byte(s), "x.tar.gz"); !errors.Is(err, ErrChecksum) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestParseRequestIsStrict(t *testing.T) {
	t.Parallel()
	r, err := ParseRequest([]byte(`{"requestId":"r1","version":"1.5.0"}`))
	if err != nil || r.RequestID != "r1" || r.Version != "1.5.0" {
		t.Fatalf("ParseRequest = %+v, %v", r, err)
	}
	for _, s := range []string{`{"requestId":"r1","version":"1.5.0","url":"https://evil"}`,
		`{"requestId":"r1","version":"v1.5.0"}`, `{"requestId":"r1","version":"1.5.0"} {}`, `[]`, ``} {
		if _, err := ParseRequest([]byte(s)); err == nil {
			t.Errorf("ParseRequest(%s) passed", s)
		}
	}
}

func TestCheckTarget(t *testing.T) {
	t.Parallel()
	if err := CheckTarget("1.4.0", v("1.5.0")); err != nil {
		t.Fatal(err)
	}
	if err := CheckTarget("1.5.0", v("1.5.0")); !errors.Is(err, ErrNotNewer) {
		t.Fatalf("same version: %v", err)
	}
	if err := CheckTarget("1.6.0", v("1.5.0")); !errors.Is(err, ErrNotNewer) {
		t.Fatalf("downgrade: %v", err)
	}
	if err := CheckTarget("dev-abc1234", v("1.5.0")); !errors.Is(err, ErrDevBuild) {
		t.Fatalf("dev build: %v", err)
	}
}

func TestVersionOutput(t *testing.T) {
	t.Parallel()
	if !VersionOutputMatches([]byte("ai-runner 1.5.0 linux/amd64\n"), v("1.5.0")) {
		t.Fatal("expected a match")
	}
	for _, s := range []string{"ai-runner 1.5.01 linux/amd64", "ai-runner 1.4.0 linux/amd64", "1.5.0", ""} {
		if VersionOutputMatches([]byte(s), v("1.5.0")) {
			t.Errorf("%q matched", s)
		}
	}
}

func TestAgentStatus(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	b, err := EncodeStatus(AgentStatus{Version: "1.5.0", AuthorizedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	s, err := ParseStatus(b)
	if err != nil || s.Version != "1.5.0" || !s.AuthorizedAt.Equal(at) {
		t.Fatalf("ParseStatus = %+v, %v", s, err)
	}
	if !s.Confirms(v("1.5.0"), at.Add(-time.Second)) || s.Confirms(v("1.5.0"), at.Add(time.Second)) ||
		s.Confirms(v("1.4.0"), at.Add(-time.Second)) {
		t.Fatal("Confirms")
	}
	if _, err := ParseStatus([]byte(`{"version":"1.5.0"}`)); err == nil {
		t.Fatal("status without a time passed")
	}
}

func TestParseResult(t *testing.T) {
	t.Parallel()
	r := protocol.AgentUpdateResult{RequestID: "r1", Version: "1.5.0", From: "1.4.0", Status: protocol.UpdateUpdated,
		At: "2026-12-11T10:00:00Z"}
	b, err := EncodeResult(r)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseResult(b)
	if err != nil || got != r {
		t.Fatalf("ParseResult = %+v, %v", got, err)
	}
	if _, err := ParseResult([]byte(`{"requestId":"r1","version":"1.5.0","status":"pwned","at":"2026-12-11T10:00:00Z"}`)); err == nil {
		t.Fatal("invalid status passed")
	}
}

func TestModes(t *testing.T) {
	t.Parallel()
	for _, m := range []string{"", "system", "user"} {
		if _, err := ParseMode(m); err != nil {
			t.Errorf("%q: %v", m, err)
		}
	}
	if _, err := ParseMode("root"); err == nil {
		t.Fatal("unknown mode passed")
	}
}

// KIN-259: the wait for the new agent is bounded well inside the unit's TimeoutStartSec.
func TestCheckTimeout(t *testing.T) {
	t.Parallel()
	for d, ok := range map[time.Duration]bool{9 * time.Second: false, 10 * time.Second: true, 2 * time.Minute: true,
		10 * time.Minute: true, 10*time.Minute + time.Second: false, 30 * time.Minute: false} {
		if err := CheckTimeout(d); (err == nil) != ok {
			t.Errorf("CheckTimeout(%s) = %v", d, err)
		}
	}
	if MaxTimeout+InstallTimeout+MaxTimeout+6*time.Minute > 45*time.Minute {
		t.Fatal("recovery wait + install + wait + restarts exceed the units' TimeoutStartSec=45min")
	}
}

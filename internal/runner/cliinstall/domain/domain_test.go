package domain_test

import (
	"errors"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runner/cliinstall/domain"
)

func TestPackagePerPlatform(t *testing.T) {
	t.Parallel()
	v := protocol.Version{Major: 2, Minor: 1, Patch: 332}
	for _, c := range []struct {
		cli                  string
		pf                   domain.Platform
		name, version, entry string
	}{
		{"claude", domain.Platform{OS: "linux", Arch: "amd64"}, "@anthropic-ai/claude-code-linux-x64", "2.1.332", "claude"},
		{"claude", domain.Platform{OS: "linux", Arch: "arm64", Musl: true}, "@anthropic-ai/claude-code-linux-arm64-musl", "2.1.332", "claude"},
		{"claude", domain.Platform{OS: "darwin", Arch: "arm64"}, "@anthropic-ai/claude-code-darwin-arm64", "2.1.332", "claude"},
		{"codex", domain.Platform{OS: "linux", Arch: "amd64"}, "@openai/codex", "2.1.332-linux-x64", "vendor/x86_64-unknown-linux-musl/bin/codex"},
		{"codex", domain.Platform{OS: "linux", Arch: "arm64", Musl: true}, "@openai/codex", "2.1.332-linux-arm64", "vendor/aarch64-unknown-linux-musl/bin/codex"},
		{"codex", domain.Platform{OS: "darwin", Arch: "amd64"}, "@openai/codex", "2.1.332-darwin-x64", "vendor/x86_64-apple-darwin/bin/codex"},
	} {
		s, _ := domain.SpecOf(c.cli)
		p, err := s.Package(c.pf, v)
		if err != nil || p.Name != c.name || p.Version != c.version || p.Entry != c.entry {
			t.Errorf("%s on %+v: %+v, %v", c.cli, c.pf, p, err)
		}
	}
	s, _ := domain.SpecOf("claude")
	for _, pf := range []domain.Platform{{OS: "linux", Arch: "386"}, {OS: "freebsd", Arch: "amd64"}, {OS: "windows", Arch: "amd64"}} {
		if _, err := s.Package(pf, v); domain.CodeOf(err) != protocol.InstallErrPlatform {
			t.Errorf("%+v: %v", pf, err)
		}
	}
}

func TestSpecsAreTheInstallableCLIs(t *testing.T) {
	t.Parallel()
	for _, c := range protocol.InstallableCLIs() {
		if s, ok := domain.SpecOf(c); !ok || s.CLI != c {
			t.Errorf("no spec for %s", c)
		}
	}
	if _, ok := domain.SpecOf("gemini"); ok {
		t.Error("an unlisted CLI has a spec")
	}
	if domain.CodeOf(errors.New("x")) != protocol.InstallErrInternal {
		t.Error("an unclassified error is internal")
	}
}

package cliagent

import (
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// The step tools the runner found beside its service's PATH and its own SDKs reach the CLI's PATH, after the
// adapter's own directories and only as clean absolute directories.
func TestPathDirsGoAfterTheAdaptersPath(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	req := f.request(domain.AgentClaude)
	req.PathDirs = []string{"/data/sdks/go/1.27.5/bin", "relative/bin", "/usr/local/go/bin", "/usr/bin", "/a:/b"}
	cmd, err := f.adapter(Claude{}).Command(req, domain.PermissionsSafe)
	if err != nil {
		t.Fatal(err)
	}
	want := "PATH=/usr/bin:/bin:/data/sdks/go/1.27.5/bin:/usr/local/go/bin"
	if !slices.Contains(cmd.Env, want) {
		t.Fatalf("env lacks %s: %v", want, cmd.Env)
	}
	if got := envValue(cmd.Env, "PATH"); "PATH="+got != want {
		t.Fatalf("the last PATH is %q", got)
	}
}

func TestWithoutPathDirsThePathIsTheAdapters(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	cmd, err := f.adapter(Claude{}).Command(f.request(domain.AgentClaude), domain.PermissionsSafe)
	if err != nil {
		t.Fatal(err)
	}
	if got := envValue(cmd.Env, "PATH"); got != "/usr/bin:/bin" {
		t.Fatalf("PATH %q", got)
	}
}

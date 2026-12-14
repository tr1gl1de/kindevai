//go:build integration && linux

package nsbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	egress "github.com/tr1gl1de/kindevai/internal/runner/egress/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// AC (KIN-132): in a real sandbox the CLI writes into the outbox at the same path, and agent-exec collects it there
// after the CLI: the report is taken; a symlink to the host's secret, a hardlink to a runner file in the state
// directory, a FIFO and a `..`-style escape are skipped, never followed.
func TestAgentExecCollectsInsideTheSandbox(t *testing.T) {
	f := newFixture(t)
	outbox := filepath.Join(f.dir, domain.OutputsDir)
	if err := os.Mkdir(outbox, 0o700); err != nil {
		t.Fatal(err)
	}
	prompt, agent := filepath.Join(f.dir, "prompt.md"), filepath.Join(f.dir, "agent")
	bin, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agent, bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prompt, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	box, err := f.m.Open(t.Context(), egress.BoxRequest{Dir: f.dir, Workdir: f.workdir, Profile: f.profile("203.0.113.7")})
	if err != nil {
		t.Fatal(err)
	}
	b := box.(*Box)
	t.Cleanup(b.Release)
	script := `cd "$KINDEV_OUTPUTS" && printf report > report.md && ln -s ` + f.secret + ` secret && ln -s ../prompt.md up &&
		ln ` + prompt + ` hard && mkfifo pipe && mkdir site && printf x > site/a.txt && ln -s / site/root; exit 0`
	cmd, err := b.Command([]string{agent, "--state", f.dir, "--prompt", prompt, "--timeout", "1m", "--collect", outbox, "--",
		"/bin/sh", "-c", script}, []string{"KINDEV_NSBOX_AGENT=exec", "PATH=/usr/bin:/bin", domain.OutputsEnv + "=" + outbox}, f.workdir)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) })
	if err := b.Await(t.Context()); err != nil {
		t.Fatalf("verdict %v %s", err, out.String())
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatal("agent-exec did not end")
	}
	b2, err := os.ReadFile(filepath.Join(f.dir, domain.CollectedDir, domain.CollectedManifest))
	if err != nil {
		t.Fatalf("no manifest: %v (%s)", err, out.String())
	}
	var m domain.Collected
	if err := json.Unmarshal(b2, &m); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range m.Files {
		names = append(names, f.Name)
	}
	reasons := map[string]string{}
	for _, s := range m.Skipped {
		reasons[s.Name] = s.Reason
	}
	if strings.Join(names, ",") != "report.md,site.zip" || reasons["secret"] != domain.SkipSymlink || reasons["up"] != domain.SkipSymlink ||
		reasons["hard"] != domain.SkipHardlink || reasons["pipe"] != domain.SkipSpecial || reasons["site/root"] != domain.SkipSymlink {
		t.Fatalf("manifest %s (output %s)", b2, out.String())
	}
}

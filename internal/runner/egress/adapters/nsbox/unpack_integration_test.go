//go:build integration && linux

package nsbox

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	egress "github.com/tr1gl1de/kindevai/internal/runner/egress/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
)

// AC (KIN-124): in a real sandbox agent-exec unpacks the archive in the attempt's state directory before the CLI,
// the CLI reads it, and the same sandbox hides the host's files from that process.
func TestAgentExecUnpacksInsideTheSandbox(t *testing.T) {
	f := newFixture(t)
	att := filepath.Join(f.dir, "attachments")
	if err := os.Mkdir(att, 0o700); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(att, "01-src.zip")
	zf, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(zf)
	w, _ := zw.Create("hello.txt")
	_, _ = w.Write([]byte("from the archive"))
	_ = zw.Close()
	_ = zf.Close()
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
	cmd, err := b.Command([]string{agent, "--state", f.dir, "--prompt", prompt, "--timeout", "1m", "--unpack", archive, "--",
		"/bin/sh", "-c", "cat " + archive + ".d/hello.txt; test -e " + f.secret + " && echo HOST FILE VISIBLE; exit 0"},
		[]string{"KINDEV_NSBOX_AGENT=exec", "PATH=/usr/bin:/bin"}, f.workdir)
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
	got, _ := os.ReadFile(filepath.Join(f.dir, cliagent.StdoutFile))
	rep, _ := os.ReadFile(filepath.Join(att, "UNPACKED.txt"))
	if string(got) != "from the archive" || !strings.Contains(string(rep), "01-src.zip: unpacked") {
		t.Fatalf("CLI saw %q, report %q, output %s", got, rep, out.String())
	}
}

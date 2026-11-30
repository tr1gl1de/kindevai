//go:build unix

package process

import (
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/session/app"
)

// AC (KIN-124): the launcher itself refuses to unpack archives for an attempt without a sandbox.
func TestLaunchRefusesUnpackingWithoutASandbox(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	l := &Launcher{Program: "/bin/true"}
	_, err := l.Launch(t.Context(), app.LaunchSpec{Dir: dir, Attempt: 1, Agent: &app.AgentCommand{Path: "/bin/true", Dir: dir,
		PromptFile: dir + "/p", Timeout: time.Minute, Unpack: []string{dir + "/a.zip"}}})
	if err == nil || !strings.Contains(err.Error(), "sandbox") {
		t.Fatalf("launched: %v", err)
	}
}

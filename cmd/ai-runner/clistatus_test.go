package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	runnersdomain "github.com/tr1gl1de/kindevai/internal/runners/domain"
)

// KIN-281: the runner names its layout only when it is exactly one of install.sh's, so that the Control Plane's
// sign-in command fits the machine; a path never leaves the runner.
func TestRunnerLayout(t *testing.T) {
	t.Parallel()
	cases := map[string]struct{ exe, home, userHome, want string }{
		"user install":                {"/home/u/.local/bin/ai-runner", "/home/u", "/home/u", protocol.LayoutUser},
		"user install, own CLI home":  {"/home/u/.local/bin/ai-runner", "/home/u/clis", "/home/u", protocol.LayoutCustom},
		"system service":              {"/usr/local/bin/ai-runner", "/var/lib/kindevai-runner-home", "/var/lib/kindevai-runner-home", protocol.LayoutSystem},
		"system binary, personal run": {"/usr/local/bin/ai-runner", "/home/u", "/home/u", protocol.LayoutCustom},
		"another binary":              {"/opt/ai-runner", "/var/lib/kindevai-runner-home", "/", protocol.LayoutCustom},
		"no HOME":                     {"/.local/bin/ai-runner", "/srv/clis", "", protocol.LayoutCustom},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := runnerLayout(c.exe, c.home, c.userHome); got != c.want {
				t.Fatalf("layout %s, want %s", got, c.want)
			}
		})
	}
}

// The layouts' fixed names are the service templates' and the Control Plane's commands.
func TestRunnerLayoutsMatchTheTemplates(t *testing.T) {
	t.Parallel()
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", "deploy", "runner", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	if u := read("kindevai-runner-user.service"); !strings.Contains(u, "ExecStart=%h/"+protocol.UserRunnerBin+" run") {
		t.Error("user unit")
	}
	if u := read("kindevai-runner.service"); !strings.Contains(u, "ExecStart="+protocol.SystemRunnerBin+" run") ||
		!strings.Contains(u, "KINDEV_RUNNER_CLI_HOME="+protocol.SystemCLIHome+"\n") || !strings.Contains(u, "User=kindevai-runner\n") {
		t.Error("system unit")
	}
	last := func(layout string) string {
		c := runnersdomain.CLISignIn("claude", layout, false).Options[0].Commands
		return c[len(c)-1]
	}
	if c := last(protocol.LayoutUser); !strings.HasPrefix(c, "~/"+protocol.UserRunnerBin+" ") {
		t.Errorf("user command %q", c)
	}
	if c := last(protocol.LayoutSystem); !strings.HasPrefix(c, "sudo -u kindevai-runner "+protocol.SystemRunnerBin+" ") ||
		!strings.HasSuffix(c, " --cli-home "+protocol.SystemCLIHome) {
		t.Errorf("system command %q", c)
	}
}

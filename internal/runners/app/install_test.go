package app_test

import (
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
)

// KIN-266: what the Add runner dialog may put into the install command.
func TestNewInstallInfo(t *testing.T) {
	t.Parallel()
	old := []byte("usage\n  --server URL\n  --token-file FILE\n")
	recent := []byte("usage\n  --server URL\n  --ci-workloads           Linux: also run CI workloads\n")
	for _, c := range []struct {
		name, version string
		script        []byte
		want          app.InstallInfo
	}{
		{"a release pins its own version", "1.4.0", recent, app.InstallInfo{Server: "https://k.example.com", Version: "v1.4.0", CIWorkloads: true}},
		{"a tag-style version", "v1.4.0", recent, app.InstallInfo{Server: "https://k.example.com", Version: "v1.4.0", CIWorkloads: true}},
		{"an installer without the flag", "1.4.0", old, app.InstallInfo{Server: "https://k.example.com", Version: "v1.4.0"}},
		{"a dev build installs the latest release, which may lack newer flags", "dev-abc", recent, app.InstallInfo{Server: "https://k.example.com"}},
		{"a pre-release is not pinned", "1.4.0-rc.1", recent, app.InstallInfo{Server: "https://k.example.com"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			if got := app.NewInstallInfo("https://k.example.com", c.version, c.script); got != c.want {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

// Every flag the dashboard emits (web/src/features/runners/install.ts) is an option of this release's install.sh.
func TestInstallCommandFlagsExist(t *testing.T) {
	t.Parallel()
	for _, f := range []string{"--server", "--version", "--ci-workloads"} {
		if !strings.Contains(string(kindevai.InstallScript), "\n  "+f+" ") {
			t.Errorf("install.sh does not document %s", f)
		}
	}
	if !app.NewInstallInfo("", "1.0.0", kindevai.InstallScript).CIWorkloads {
		t.Error("this release's installer supports --ci-workloads")
	}
}

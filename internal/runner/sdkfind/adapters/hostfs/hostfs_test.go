package hostfs_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/runner/sdkfind/adapters/hostfs"
	"github.com/tr1gl1de/kindevai/internal/runner/sdkfind/domain"
)

// machine is a temporary machine: a home directory and a filesystem root for the system directories.
type machine struct {
	t          *testing.T
	home, root string
}

func newMachine(t *testing.T) machine {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	m := machine{t: t, home: filepath.Join(base, "home"), root: filepath.Join(base, "root")}
	for _, d := range []string{m.home, m.root} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

// finder looks nothing up on PATH unless onPATH names the tool.
func (m machine) finder(goos string, onPATH map[string]string) *hostfs.Finder {
	return &hostfs.Finder{
		Layout: domain.Layout{Home: m.home, GOOS: goos, FSRoot: m.root},
		LookPath: func(name string) (string, error) {
			if p, ok := onPATH[name]; ok {
				return p, nil
			}
			return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
		},
	}
}

func (m machine) inHome(rel string) string { return filepath.Join(m.home, filepath.FromSlash(rel)) }
func (m machine) inRoot(rel string) string { return filepath.Join(m.root, filepath.FromSlash(rel)) }

// file writes a file with the mode (0o755: an executable) and returns its path.
func (m machine) file(path string, mode os.FileMode) string {
	m.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		m.t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil { // not narrowed by the umask
		m.t.Fatal(err)
	}
	return path
}

func (m machine) symlink(target, link string) string {
	m.t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		m.t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		m.t.Fatal(err)
	}
	return link
}

func TestFindInVersionManagersAndStandardDirs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, goos, tool string
		// files are executables relative to the home directory ("~/…") or to the filesystem root ("/…").
		files      []string
		want       string
		wantSource string
	}{
		{"nvm node, highest version", "linux", "node",
			[]string{"~/.nvm/versions/node/v9.11.2/bin/node", "~/.nvm/versions/node/v20.11.1/bin/node",
				"~/.nvm/versions/node/v18.20.0/bin/node"},
			"~/.nvm/versions/node/v20.11.1/bin/node", domain.SourceNvm},
		{"nvm npm", "linux", "npm", []string{"~/.nvm/versions/node/v20.11.1/bin/npm"},
			"~/.nvm/versions/node/v20.11.1/bin/npm", domain.SourceNvm},
		{"fnm", "linux", "node", []string{"~/.local/share/fnm/node-versions/v22.3.0/installation/bin/node"},
			"~/.local/share/fnm/node-versions/v22.3.0/installation/bin/node", domain.SourceFnm},
		{"fnm, old directory", "linux", "npm", []string{"~/.fnm/node-versions/v22.3.0/installation/bin/npm"},
			"~/.fnm/node-versions/v22.3.0/installation/bin/npm", domain.SourceFnm},
		{"fnm on macOS", "darwin", "node",
			[]string{"~/Library/Application Support/fnm/node-versions/v22.3.0/installation/bin/node"},
			"~/Library/Application Support/fnm/node-versions/v22.3.0/installation/bin/node", domain.SourceFnm},
		{"asdf node", "linux", "node", []string{"~/.asdf/installs/nodejs/20.11.1/bin/node"},
			"~/.asdf/installs/nodejs/20.11.1/bin/node", domain.SourceAsdf},
		{"asdf go", "linux", "go", []string{"~/.asdf/installs/golang/1.22.3/go/bin/go"},
			"~/.asdf/installs/golang/1.22.3/go/bin/go", domain.SourceAsdf},
		{"asdf python", "linux", "python3", []string{"~/.asdf/installs/python/3.12.4/bin/python3"},
			"~/.asdf/installs/python/3.12.4/bin/python3", domain.SourceAsdf},
		{"mise go, release above its pre-release", "linux", "go",
			[]string{"~/.local/share/mise/installs/go/1.23rc1/bin/go", "~/.local/share/mise/installs/go/1.23/bin/go",
				"~/.local/share/mise/installs/go/1.9.7/bin/go"},
			"~/.local/share/mise/installs/go/1.23/bin/go", domain.SourceMise},
		{"mise node", "linux", "npm", []string{"~/.local/share/mise/installs/node/22.3.0/bin/npm"},
			"~/.local/share/mise/installs/node/22.3.0/bin/npm", domain.SourceMise},
		{"volta", "linux", "node", []string{"~/.volta/tools/image/node/20.11.1/bin/node"},
			"~/.volta/tools/image/node/20.11.1/bin/node", domain.SourceVolta},
		{"pyenv", "linux", "python3", []string{"~/.pyenv/versions/3.12.4/bin/python3"},
			"~/.pyenv/versions/3.12.4/bin/python3", domain.SourcePyenv},
		{"Homebrew on Apple Silicon", "darwin", "go", []string{"/opt/homebrew/bin/go"},
			"/opt/homebrew/bin/go", domain.SourceHomebrew},
		{"Linuxbrew", "linux", "node", []string{"/home/linuxbrew/.linuxbrew/bin/node"},
			"/home/linuxbrew/.linuxbrew/bin/node", domain.SourceHomebrew},
		{"~/.local/bin", "linux", "make", []string{"~/.local/bin/make"}, "~/.local/bin/make", domain.SourceUserBin},
		{"~/go/bin", "linux", "go", []string{"~/go/bin/go"}, "~/go/bin/go", domain.SourceGoBin},
		{"Docker Desktop", "darwin", "docker", []string{"~/.docker/bin/docker"}, "~/.docker/bin/docker",
			domain.SourceDocker},
		{"/usr/local/bin", "darwin", "git", []string{"/usr/local/bin/git"}, "/usr/local/bin/git", domain.SourceSystem},
		{"a version manager before ~/.local/bin", "linux", "node",
			[]string{"~/.local/bin/node", "~/.volta/tools/image/node/20.11.1/bin/node"},
			"~/.volta/tools/image/node/20.11.1/bin/node", domain.SourceVolta},
		{"a version without the tool is skipped", "linux", "npm",
			[]string{"~/.nvm/versions/node/v22.3.0/bin/node", "~/.nvm/versions/node/v20.11.1/bin/npm"},
			"~/.nvm/versions/node/v20.11.1/bin/npm", domain.SourceNvm},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newMachine(t)
			at := func(p string) string {
				if rest, ok := cutPrefix(p, "~/"); ok {
					return m.inHome(rest)
				}
				return m.inRoot(p)
			}
			for _, f := range tt.files {
				m.file(at(f), 0o755)
			}
			got, ok := m.finder(tt.goos, nil).Find(tt.tool)
			want := hostfs.Found{Tool: tt.tool, Path: at(tt.want), Dir: filepath.Dir(at(tt.want)),
				Origin: domain.OriginFound, Source: tt.wantSource}
			if !ok || got != want {
				t.Fatalf("Find(%q) = %+v, %v; want %+v", tt.tool, got, ok, want)
			}
		})
	}
}

func cutPrefix(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && s[:len(prefix)] == prefix {
		return s[len(prefix):], true
	}
	return s, false
}

// Regression: Go installed from the official tarball or with golang.org/dl is not on the service's PATH and was
// reported as missing ("no runner of this project has go").
func TestFindGoOutsideTheServicePATH(t *testing.T) {
	t.Parallel()
	t.Run("/usr/local/go/bin", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		want := m.file(m.inRoot("/usr/local/go/bin/go"), 0o755)
		got, ok := m.finder("linux", nil).Find("go")
		if !ok || got.Path != want || got.Origin != domain.OriginFound || got.Source != domain.SourceGoDist {
			t.Fatalf("Find(go) = %+v, %v; want %s found as go-dist", got, ok, want)
		}
	})
	t.Run("~/sdk/go*, highest version", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		m.file(m.inHome("sdk/go1.9.7/bin/go"), 0o755)
		want := m.file(m.inHome("sdk/go1.22.3/bin/go"), 0o755)
		m.file(m.inHome("sdk/go1.21.13/bin/go"), 0o755)
		m.file(m.inHome("sdk/other1.99/bin/go"), 0o755) // not a go<version> directory
		got, ok := m.finder("linux", nil).Find("go")
		if !ok || got.Path != want || got.Origin != domain.OriginFound || got.Source != domain.SourceGoSDK {
			t.Fatalf("Find(go) = %+v, %v; want %s found as go-sdk", got, ok, want)
		}
	})
	t.Run("FindPath returns it", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		want := m.file(m.inRoot("/usr/local/go/bin/go"), 0o755)
		if got, err := m.finder("linux", nil).FindPath("go"); err != nil || got != want {
			t.Fatalf("FindPath(go) = %q, %v; want %s", got, err, want)
		}
	})
}

func TestFindServicePATHFirst(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.file(m.inRoot("/usr/local/go/bin/go"), 0o755)
	m.file(m.inHome(".nvm/versions/node/v20.11.1/bin/node"), 0o755)
	onPATH := m.file(m.inRoot("/opt/owner/bin/go"), 0o755)
	f := m.finder("linux", map[string]string{"go": onPATH})

	got, ok := f.Find("go")
	want := hostfs.Found{Tool: "go", Path: onPATH, Dir: filepath.Dir(onPATH), Origin: domain.OriginPath}
	if !ok || got != want {
		t.Fatalf("Find(go) = %+v, %v; want the one on PATH %+v", got, ok, want)
	}
	if p, err := f.FindPath("go"); err != nil || p != onPATH {
		t.Fatalf("FindPath(go) = %q, %v; want %s", p, err, onPATH)
	}
	if dirs := f.PathDirs([]string{"go", "node", "npm", "make"}); !slices.Equal(dirs,
		[]string{m.inHome(".nvm/versions/node/v20.11.1/bin")}) {
		t.Fatalf("PathDirs = %v, want only the directory of the tool found outside PATH", dirs)
	}
}

func TestFindRejects(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, tool string
		setup      func(m machine)
	}{
		{"a file that is not executable", "go", func(m machine) {
			m.file(m.inRoot("/usr/local/go/bin/go"), 0o644)
		}},
		{"a directory with the tool's name", "go", func(m machine) {
			if err := os.MkdirAll(m.inRoot("/usr/local/go/bin/go"), 0o755); err != nil {
				m.t.Fatal(err)
			}
		}},
		{"a symbolic link out of the installation", "go", func(m machine) {
			outside := m.file(m.inRoot("/tmp/evil/go"), 0o755)
			m.symlink(outside, m.inRoot("/usr/local/go/bin/go"))
		}},
		{"a symbolic link from ~/.local/bin out of the home directory", "node", func(m machine) {
			outside := m.file(m.inRoot("/tmp/evil/node"), 0o755)
			m.symlink(outside, m.inHome(".local/bin/node"))
		}},
		{"a version directory linked out of the manager", "node", func(m machine) {
			m.file(m.inRoot("/tmp/evil/bin/node"), 0o755)
			m.symlink(m.inRoot("/tmp/evil"), m.inHome(".nvm/versions/node/v20.11.1"))
		}},
		{"a version name that climbs out", "go", func(m machine) {
			// ReadDir never returns such a name; a link named like a version that points to the parent does the same
			m.file(m.inHome("bin/go"), 0o755)
			m.symlink(m.home, m.inHome("sdk/go1.22.3"))
		}},
		{"a dangling symbolic link", "go", func(m machine) {
			m.symlink(m.inRoot("/nowhere/go"), m.inRoot("/usr/local/go/bin/go"))
		}},
		{"a file anyone may write", "go", func(m machine) {
			m.file(m.inRoot("/usr/local/go/bin/go"), 0o757)
		}},
		{"a directory anyone may write", "go", func(m machine) {
			p := m.file(m.inRoot("/usr/local/go/bin/go"), 0o755)
			if err := os.Chmod(filepath.Dir(p), 0o777); err != nil {
				m.t.Fatal(err)
			}
		}},
		{"an AI CLI: not a step tool", "claude", func(m machine) {
			m.file(m.inHome(".local/bin/claude"), 0o755)
		}},
		{"a tool name with a path", "../go/bin/go", func(m machine) {
			m.file(m.inRoot("/usr/local/go/bin/go"), 0o755)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newMachine(t)
			tt.setup(m)
			f := m.finder("linux", nil)
			if got, ok := f.Find(tt.tool); ok {
				t.Fatalf("Find(%q) = %+v, want nothing", tt.tool, got)
			}
			if p, err := f.FindPath(tt.tool); !errors.Is(err, exec.ErrNotFound) {
				t.Fatalf("FindPath(%q) = %q, %v; want exec.ErrNotFound", tt.tool, p, err)
			}
			if dirs := f.PathDirs([]string{tt.tool}); len(dirs) != 0 {
				t.Fatalf("PathDirs = %v, want none", dirs)
			}
		})
	}
}

func TestFindAcceptsLinksInsideTheInstallation(t *testing.T) {
	t.Parallel()
	t.Run("npm is a link into lib", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		m.file(m.inHome(".nvm/versions/node/v20.11.1/lib/node_modules/npm/bin/npm-cli.js"), 0o755)
		want := m.symlink("../lib/node_modules/npm/bin/npm-cli.js", m.inHome(".nvm/versions/node/v20.11.1/bin/npm"))
		got, ok := m.finder("linux", nil).Find("npm")
		if !ok || got.Path != want { // the link itself: npm is named by it
			t.Fatalf("Find(npm) = %+v, %v; want the link %s", got, ok, want)
		}
	})
	t.Run("Homebrew links into its Cellar", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		m.file(m.inRoot("/opt/homebrew/Cellar/go/1.22.3/bin/go"), 0o755)
		want := m.symlink("../Cellar/go/1.22.3/bin/go", m.inRoot("/opt/homebrew/bin/go"))
		if got, ok := m.finder("darwin", nil).Find("go"); !ok || got.Path != want {
			t.Fatalf("Find(go) = %+v, %v; want %s", got, ok, want)
		}
	})
	t.Run("the manager's directory is itself a link (another disk)", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		m.file(m.inRoot("/data/nvm/versions/node/v20.11.1/bin/node"), 0o755)
		m.symlink(m.inRoot("/data/nvm"), m.inHome(".nvm"))
		want := m.inHome(".nvm/versions/node/v20.11.1/bin/node")
		if got, ok := m.finder("linux", nil).Find("node"); !ok || got.Path != want {
			t.Fatalf("Find(node) = %+v, %v; want %s", got, ok, want)
		}
	})
	t.Run("a mise alias next to the version it links to", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		want := m.file(m.inHome(".local/share/mise/installs/go/1.22.3/bin/go"), 0o755)
		m.symlink("./1.22.3", m.inHome(".local/share/mise/installs/go/latest"))
		m.symlink("./1.22.3", m.inHome(".local/share/mise/installs/go/1"))
		if got, ok := m.finder("linux", nil).Find("go"); !ok || got.Path != want {
			t.Fatalf("Find(go) = %+v, %v; want %s", got, ok, want)
		}
	})
}

func TestPathDirs(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	m.file(m.inHome(".nvm/versions/node/v20.11.1/bin/node"), 0o755)
	m.file(m.inHome(".nvm/versions/node/v20.11.1/bin/npm"), 0o755)
	m.file(m.inRoot("/usr/local/go/bin/go"), 0o755)
	got := m.finder("linux", nil).PathDirs([]string{"npm", "go", "node", "python3", "claude", "go"})
	want := []string{m.inHome(".nvm/versions/node/v20.11.1/bin"), m.inRoot("/usr/local/go/bin")}
	if !slices.Equal(got, want) {
		t.Fatalf("PathDirs = %v, want %v (in the order asked, each once)", got, want)
	}
}

func TestFindManyVersionsIsBounded(t *testing.T) {
	t.Parallel()
	m := newMachine(t)
	for i := range hostfs.MaxVersions + 20 {
		if err := os.MkdirAll(m.inHome(filepath.Join("sdk", "go1."+itoa(i))), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	want := m.file(m.inRoot("/usr/local/go/bin/go"), 0o755)
	if got, ok := m.finder("linux", nil).Find("go"); !ok || got.Path != want {
		t.Fatalf("Find(go) = %+v, %v; want %s", got, ok, want)
	}
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return itoa(i/10) + string(rune('0'+i%10))
}

func TestNewUsesTheProcessHome(t *testing.T) {
	t.Parallel()
	f := hostfs.New(func(string) (string, error) { return "/on/path", nil })
	if home, err := os.UserHomeDir(); err == nil && f.Layout.Home != home {
		t.Fatalf("home %q, want %q", f.Layout.Home, home)
	}
	if f.Layout.FSRoot != "" || f.Layout.GOOS == "" {
		t.Fatalf("layout %+v", f.Layout)
	}
	if got, ok := f.Find("go"); !ok || got.Origin != domain.OriginPath || got.Path != "/on/path" {
		t.Fatalf("Find(go) = %+v, %v", got, ok)
	}
}

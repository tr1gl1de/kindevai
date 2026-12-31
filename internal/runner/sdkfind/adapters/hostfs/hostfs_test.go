//go:build unix

package hostfs_test

import (
	"errors"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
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

// self is the user the tests run as: the owner of everything a machine has.
func self() domain.Owner {
	return domain.Owner{UID: uint32(os.Getuid()), GID: uint32(os.Getgid())}
}

// finder looks nothing up on PATH unless onPATH names the tool.
func (m machine) finder(goos string, onPATH map[string]string) *hostfs.Finder {
	return &hostfs.Finder{
		Layout: domain.Layout{Home: m.home, GOOS: goos, FSRoot: m.root},
		Self:   self(),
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
				if rest, ok := strings.CutPrefix(p, "~/"); ok {
					return m.inHome(rest)
				}
				return m.inRoot(p)
			}
			for _, f := range tt.files {
				m.file(at(f), 0o755)
			}
			got, ok := m.finder(tt.goos, nil).Find(tt.tool)
			got.Version = "" // TestFoundVersion
			want := hostfs.Found{Tool: tt.tool, Path: at(tt.want), Dir: filepath.Dir(at(tt.want)),
				Origin: domain.OriginFound, Source: tt.wantSource, InHome: strings.HasPrefix(tt.want, "~/")}
			if !ok || got != want {
				t.Fatalf("Find(%q) = %+v, %v; want %+v", tt.tool, got, ok, want)
			}
		})
	}
}

// The version is known from the directory's name where a version manager keeps one directory per version; it is
// reported with the tool, so the capabilities need not ask the binary again. Elsewhere it is empty.
func TestFoundVersion(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, tool string
		setup      func(m machine)
		want       string
	}{
		{"nvm", "node", func(m machine) { m.file(m.inHome(".nvm/versions/node/v20.11.1/bin/node"), 0o755) }, "20.11.1"},
		{"~/sdk/go*", "go", func(m machine) { m.file(m.inHome("sdk/go1.22.3/bin/go"), 0o755) }, "1.22.3"},
		{"a pre-release", "go", func(m machine) { m.file(m.inHome(".local/share/mise/installs/go/1.23rc1/bin/go"), 0o755) },
			"1.23rc1"},
		{"pyenv", "python3", func(m machine) { m.file(m.inHome(".pyenv/versions/3.12.4/bin/python3"), 0o755) }, "3.12.4"},
		{"only an alias has the tool: no version", "go", func(m machine) {
			m.file(m.inHome(".local/share/mise/installs/go/latest/bin/go"), 0o755)
		}, ""},
		{"a plain directory: no version", "go", func(m machine) { m.file(m.inRoot("/usr/local/go/bin/go"), 0o755) }, ""},
		{"~/.local/bin: no version", "git", func(m machine) { m.file(m.inHome(".local/bin/git"), 0o755) }, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newMachine(t)
			tt.setup(m)
			got, ok := m.finder("linux", nil).Find(tt.tool)
			if !ok || got.Version != tt.want {
				t.Fatalf("Find(%q) = %+v, %v; want version %q", tt.tool, got, ok, tt.want)
			}
		})
	}
	t.Run("on the service's PATH: no version", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		m.file(m.inHome("sdk/go1.22.3/bin/go"), 0o755)
		got, ok := m.finder("linux", map[string]string{"go": "/opt/go/bin/go"}).Find("go")
		if !ok || got.Version != "" || got.InHome {
			t.Fatalf("Find(go) = %+v, %v; want no version", got, ok)
		}
	})
}

// Regression: a system service (systemd without User=, a launchd daemon) often has no HOME. The system directories
// are searched all the same; before, nothing but PATH was, and "no runner of this project has go" stayed.
func TestFindWithoutHome(t *testing.T) {
	t.Parallel()
	for _, home := range []string{"", "relative"} {
		m := newMachine(t)
		wantGo := m.file(m.inRoot("/usr/local/go/bin/go"), 0o755)
		wantGit := m.file(m.inRoot("/usr/local/bin/git"), 0o755)
		wantNode := m.file(m.inRoot("/home/linuxbrew/.linuxbrew/bin/node"), 0o755)
		m.file(m.inHome(".nvm/versions/node/v20.11.1/bin/npm"), 0o755) // in a home directory nobody told us about
		f := m.finder("linux", nil)
		f.Layout.Home = home
		for tool, want := range map[string]string{"go": wantGo, "git": wantGit, "node": wantNode} {
			if got, ok := f.Find(tool); !ok || got.Path != want || got.Origin != domain.OriginFound || got.InHome {
				t.Errorf("home %q: Find(%s) = %+v, %v; want %s", home, tool, got, ok, want)
			}
		}
		if got, ok := f.Find("npm"); ok {
			t.Errorf("home %q: Find(npm) = %+v, want nothing", home, got)
		}
		if dirs := f.PathDirs([]string{"go", "git", "npm"}); !slices.Equal(dirs,
			[]string{filepath.Dir(wantGo), filepath.Dir(wantGit)}) {
			t.Errorf("home %q: PathDirs = %v", home, dirs)
		}
	}
}

// New without HOME takes the home directory from the user database, and without that still searches the system
// directories. Not parallel: it changes the environment.
func TestNewWithoutHOME(t *testing.T) {
	t.Setenv("HOME", "")
	f := hostfs.New(nil)
	want := ""
	if u, err := user.Current(); err == nil && filepath.IsAbs(u.HomeDir) {
		want = u.HomeDir
	}
	if f.Layout.Home != want {
		t.Fatalf("home %q, want the user database's %q", f.Layout.Home, want)
	}
	if f.Self != self() {
		t.Fatalf("self %+v, want %+v", f.Self, self())
	}
	if len(domain.Locations("go", f.Layout)) == 0 {
		t.Fatal("no locations without HOME")
	}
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

// A version manager's directory with more entries than MaxVersions is not looked into at all: which entries a
// partial read returns is up to the filesystem, so the highest version could not be told. The search goes on to the
// next location.
func TestFindManyVersionsIsBounded(t *testing.T) {
	t.Parallel()
	fill := func(m machine, n int) {
		for i := range n - 1 {
			if err := os.MkdirAll(m.inHome("sdk/go1."+strconv.Itoa(i)), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Run("at the limit: the highest version", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		fill(m, hostfs.MaxVersions)
		want := m.file(m.inHome("sdk/go1.9999.1/bin/go"), 0o755)
		m.file(m.inHome("go/bin/go"), 0o755)
		if got, ok := m.finder("linux", nil).Find("go"); !ok || got.Path != want || got.Version != "1.9999.1" {
			t.Fatalf("Find(go) = %+v, %v; want %s", got, ok, want)
		}
	})
	t.Run("over the limit: the location is skipped", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		fill(m, hostfs.MaxVersions+1)
		m.file(m.inHome("sdk/go1.9999.1/bin/go"), 0o755)
		want := m.file(m.inHome("go/bin/go"), 0o755) // tried after ~/sdk
		got, ok := m.finder("linux", nil).Find("go")
		if !ok || got.Path != want || got.Source != domain.SourceGoBin {
			t.Fatalf("Find(go) = %+v, %v; want %s", got, ok, want)
		}
	})
	t.Run("over the limit and nowhere else: not found", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		fill(m, hostfs.MaxVersions+1)
		m.file(m.inHome("sdk/go1.9999.1/bin/go"), 0o755)
		if got, ok := m.finder("linux", nil).Find("go"); ok {
			t.Fatalf("Find(go) = %+v, want nothing", got)
		}
	})
}

// A binary is used only when nobody but root and the runner's user can replace it: the file, its directory and
// every directory up to the installation's root, by owner and by permissions.
func TestFindRejectsWhatAnotherUserCanReplace(t *testing.T) {
	t.Parallel()
	chmod := func(m machine, path string, mode os.FileMode) {
		m.t.Helper()
		if err := os.Chmod(path, mode); err != nil {
			m.t.Fatal(err)
		}
	}
	other := domain.Owner{UID: self().UID + 1, GID: self().GID + 1}
	tests := []struct {
		name, tool string
		self       domain.Owner
		setup      func(m machine)
	}{
		{"the installation's root anyone may write (bin can be renamed)", "go", self(), func(m machine) {
			m.file(m.inRoot("/usr/local/go/bin/go"), 0o755)
			chmod(m, m.inRoot("/usr/local/go"), 0o777)
		}},
		{"a directory between the root and the binary anyone may write", "node", self(), func(m machine) {
			m.file(m.inHome(".nvm/versions/node/v20.11.1/bin/node"), 0o755)
			chmod(m, m.inHome(".nvm/versions"), 0o777)
		}},
		{"the version's directory anyone may write", "node", self(), func(m machine) {
			m.file(m.inHome(".nvm/versions/node/v20.11.1/bin/node"), 0o755)
			chmod(m, m.inHome(".nvm/versions/node/v20.11.1"), 0o757)
		}},
		{"a link's target directory anyone may write", "go", self(), func(m machine) {
			m.file(m.inRoot("/opt/homebrew/Cellar/go/1.22.3/bin/go"), 0o755)
			m.symlink("../Cellar/go/1.22.3/bin/go", m.inRoot("/opt/homebrew/bin/go"))
			chmod(m, m.inRoot("/opt/homebrew/Cellar/go"), 0o777)
		}},
		{"owned by another user than the runner's and root", "go", other, func(m machine) {
			m.file(m.inRoot("/usr/local/go/bin/go"), 0o755)
		}},
		{"a file another group may write", "go", domain.Owner{UID: self().UID, GID: self().GID + 1}, func(m machine) {
			m.file(m.inRoot("/usr/local/go/bin/go"), 0o775)
		}},
		{"a directory another group may write", "go", domain.Owner{UID: self().UID, GID: self().GID + 1},
			func(m machine) {
				m.file(m.inRoot("/usr/local/go/bin/go"), 0o755)
				chmod(m, m.inRoot("/usr/local/go"), 0o775)
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			m := newMachine(t)
			tt.setup(m)
			goos := "linux"
			if strings.Contains(tt.name, "link") {
				goos = "darwin"
			}
			f := m.finder(goos, nil)
			f.Self = tt.self
			if got, ok := f.Find(tt.tool); ok {
				t.Fatalf("Find(%q) = %+v, want nothing", tt.tool, got)
			}
		})
	}
	t.Run("the runner's own group may write (umask 002)", func(t *testing.T) {
		t.Parallel()
		m := newMachine(t)
		want := m.file(m.inHome(".nvm/versions/node/v20.11.1/bin/node"), 0o775)
		for _, d := range []string{".nvm", ".nvm/versions", ".nvm/versions/node", ".nvm/versions/node/v20.11.1",
			".nvm/versions/node/v20.11.1/bin"} {
			chmod(m, m.inHome(d), 0o775)
		}
		if got, ok := m.finder("linux", nil).Find("node"); !ok || got.Path != want {
			t.Fatalf("Find(node) = %+v, %v; want %s", got, ok, want)
		}
	})
	t.Run("a Finder that was not told its user trusts nothing of a user's", func(t *testing.T) {
		t.Parallel()
		if os.Getuid() == 0 {
			t.Skip("the tests run as root")
		}
		m := newMachine(t)
		m.file(m.inRoot("/usr/local/go/bin/go"), 0o755)
		f := m.finder("linux", nil)
		f.Self = domain.Owner{}
		if got, ok := f.Find("go"); ok {
			t.Fatalf("Find(go) = %+v, want nothing", got)
		}
	})
}

func TestNewUsesTheProcessHome(t *testing.T) {
	t.Parallel()
	f := hostfs.New(func(string) (string, error) { return "/on/path", nil })
	if home, err := os.UserHomeDir(); err == nil && f.Layout.Home != home {
		t.Fatalf("home %q, want %q", f.Layout.Home, home)
	}
	if f.Layout.FSRoot != "" || f.Layout.GOOS == "" || f.Self != self() {
		t.Fatalf("layout %+v, self %+v", f.Layout, f.Self)
	}
	if got, ok := f.Find("go"); !ok || got.Origin != domain.OriginPath || got.Path != "/on/path" {
		t.Fatalf("Find(go) = %+v, %v", got, ok)
	}
}

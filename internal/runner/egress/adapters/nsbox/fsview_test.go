package nsbox

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func write(t *testing.T, p, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// gitLayout builds a mirror and one worktree of it like KIN-29's workspace store does.
func gitLayout(t *testing.T) (data, mirror, admin, workdir string) {
	t.Helper()
	data, _ = filepath.EvalSymlinks(t.TempDir())
	mirror = filepath.Join(data, "repos", "o", "n.git")
	workdir = filepath.Join(data, "workspaces", "o", "n", "leaf")
	admin = filepath.Join(mirror, "worktrees", "leaf")
	write(t, filepath.Join(mirror, "HEAD"), "ref: refs/heads/main\n", 0o600)
	if err := os.MkdirAll(filepath.Join(mirror, "objects"), 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(admin, "gitdir"), filepath.Join(workdir, ".git")+"\n", 0o600)
	write(t, filepath.Join(workdir, ".git"), "gitdir: "+admin+"\n", 0o600)
	return data, mirror, admin, workdir
}

func TestGitDirs(t *testing.T) {
	t.Parallel()
	t.Run("a worktree of the mirror", func(t *testing.T) {
		t.Parallel()
		data, mirror, admin, workdir := gitLayout(t)
		m, a, ok := gitDirs(workdir, data)
		if !ok || m != mirror || a != admin {
			t.Fatalf("gitDirs = %q %q %v", m, a, ok)
		}
	})
	t.Run("another project's mirror", func(t *testing.T) {
		t.Parallel()
		data, _, _, workdir := gitLayout(t)
		// An earlier agent rewrote .git to reach another repository whose worktree of the same name points elsewhere.
		other := filepath.Join(data, "repos", "x", "secret.git")
		write(t, filepath.Join(other, "HEAD"), "x", 0o600)
		write(t, filepath.Join(other, "worktrees", "leaf", "gitdir"), filepath.Join(data, "workspaces", "x", "secret", "leaf", ".git"), 0o600)
		write(t, filepath.Join(workdir, ".git"), "gitdir: "+filepath.Join(other, "worktrees", "leaf"), 0o600)
		if _, _, ok := gitDirs(workdir, data); ok {
			t.Fatal("another repository was exposed")
		}
	})
	t.Run("outside the data directory", func(t *testing.T) {
		t.Parallel()
		data, _, _, workdir := gitLayout(t)
		outside := t.TempDir()
		write(t, filepath.Join(outside, "worktrees", "leaf", "gitdir"), filepath.Join(workdir, ".git"), 0o600)
		write(t, filepath.Join(workdir, ".git"), "gitdir: "+filepath.Join(outside, "worktrees", "leaf"), 0o600)
		if _, _, ok := gitDirs(workdir, data); ok {
			t.Fatal("a directory outside the data directory was exposed")
		}
	})
	t.Run("a .git symlink", func(t *testing.T) {
		t.Parallel()
		data, _, _, workdir := gitLayout(t)
		_ = os.Remove(filepath.Join(workdir, ".git"))
		if err := os.Symlink("/etc/hostname", filepath.Join(workdir, ".git")); err != nil {
			t.Fatal(err)
		}
		if _, _, ok := gitDirs(workdir, data); ok {
			t.Fatal("a symlinked .git was followed")
		}
	})
	t.Run("not a worktree", func(t *testing.T) {
		t.Parallel()
		if _, _, ok := gitDirs(t.TempDir(), t.TempDir()); ok {
			t.Fatal("a plain directory has no repository")
		}
	})
}

func TestExpose(t *testing.T) {
	t.Parallel()
	t.Run("a system program needs nothing", func(t *testing.T) {
		t.Parallel()
		sh, err := filepath.EvalSymlinks("/bin/sh")
		if err != nil {
			t.Skip("no /bin/sh")
		}
		got, err := expose(sh, "", nil, nil, nil)
		if err != nil || len(got) != 0 {
			t.Fatalf("expose = %v, %v", got, err)
		}
	})
	t.Run("a native CLI in HOME", func(t *testing.T) {
		t.Parallel()
		home, _ := filepath.EvalSymlinks(t.TempDir())
		bin := filepath.Join(home, ".local", "share", "claude", "versions", "2.1")
		write(t, bin, "\x7fELF", 0o700)
		link := filepath.Join(home, ".local", "bin", "claude")
		if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(bin, link); err != nil {
			t.Fatal(err)
		}
		got, err := expose(link, "", []string{filepath.Join(home, ".local", "share", "kindevai-runner")}, []string{home}, nil)
		if err != nil || len(got) != 1 || got[0] != (exposure{link: link, target: bin, unit: bin}) {
			t.Fatalf("expose = %+v, %v", got, err)
		}
	})
	t.Run("an npm CLI run by env node", func(t *testing.T) {
		t.Parallel()
		home, _ := filepath.EvalSymlinks(t.TempDir())
		prefix := filepath.Join(home, ".nvm", "versions", "node", "v24")
		pkg := filepath.Join(prefix, "lib", "node_modules", "@openai", "codex")
		script := filepath.Join(pkg, "bin", "codex.js")
		write(t, script, "#!/usr/bin/env node\nrequire('../vendor')\n", 0o700)
		node := filepath.Join(prefix, "bin", "node")
		write(t, node, "\x7fELF", 0o700)
		codex := filepath.Join(prefix, "bin", "codex")
		if err := os.Symlink("../lib/node_modules/@openai/codex/bin/codex.js", codex); err != nil {
			t.Fatal(err)
		}
		got, err := expose(codex, "/usr/bin:"+filepath.Dir(codex), nil, []string{home}, nil)
		want := []exposure{{link: codex, target: script, unit: pkg}, {target: node, unit: node}}
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("expose = %+v, %v; want %+v", got, err, want)
		}
	})
	t.Run("an installation holding the data directory", func(t *testing.T) {
		t.Parallel()
		dir, _ := filepath.EvalSymlinks(t.TempDir())
		pkg := filepath.Join(dir, "node_modules", "cli")
		write(t, filepath.Join(pkg, "cli"), "\x7fELF", 0o700)
		if _, err := expose(filepath.Join(pkg, "cli"), "", []string{filepath.Join(pkg, "data")}, nil, nil); err == nil {
			t.Fatal("an installation around the data directory was exposed")
		}
		if _, err := expose(filepath.Join(pkg, "cli"), "", []string{"/nonexistent", dir}, nil, nil); err == nil {
			t.Fatal("a program inside the data directory was exposed")
		}
	})
}

func TestProbes(t *testing.T) {
	t.Parallel()
	home, _ := filepath.EvalSymlinks(t.TempDir())
	for _, p := range []string{".ssh/id_ed25519", ".gitconfig", ".claude/.credentials.json", ".claude/history.jsonl",
		".local/share/kindevai-runner/keys/ed25519.pem", ".local/share/kindevai-runner/workspaces/w/f",
		".local/bin/claude"} {
		write(t, filepath.Join(home, p), "x", 0o600)
	}
	units := []string{filepath.Join(home, ".local/share/kindevai-runner/workspaces/w")}
	points := []string{filepath.Join(home, ".claude/.credentials.json"), filepath.Join(home, ".local/bin/claude")}
	got := probes(home, units, points, 100)
	want := []string{filepath.Join(home, ".claude/history.jsonl"), filepath.Join(home, ".gitconfig"),
		filepath.Join(home, ".local/share/kindevai-runner/keys"), filepath.Join(home, ".ssh")}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("probes = %v\nwant %v", got, want)
	}
	if got := probes(home, units, points, 2); len(got) != 2 {
		t.Fatalf("budget not kept: %v", got)
	}
}

func TestRootProbes(t *testing.T) {
	t.Parallel()
	data, _ := filepath.EvalSymlinks(t.TempDir())
	write(t, filepath.Join(data, "keys", "ed25519.pem"), "k", 0o600)
	write(t, filepath.Join(data, "attempts", "s-1", "prompt"), "p", 0o600)
	tests := []struct {
		name          string
		units, points []string
		want          []string
	}{
		{"nothing visible inside: the root itself", []string{"/usr"}, nil, []string{data}},
		{"an attempt inside: everything else", []string{filepath.Join(data, "attempts", "s-1")}, nil,
			[]string{filepath.Join(data, "keys")}},
		{"inside a visible directory: a certain leak", []string{filepath.Dir(data)}, nil, []string{data}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := rootProbes(data, tc.units, tc.points); !slices.Equal(got, tc.want) {
				t.Fatalf("rootProbes = %v, want %v", got, tc.want)
			}
		})
	}
	if got := rootProbes("", nil, nil); got != nil {
		t.Fatalf("no root: %v", got)
	}
}

// KIN-329: only a plain directory of the runner's data directory that overlaps nothing the agent may write is shown.
func TestCheckReadOnly(t *testing.T) {
	t.Parallel()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	data := filepath.Join(base, "data")
	reads, work := filepath.Join(data, "reads", "s-1"), filepath.Join(data, "workspaces", "w")
	write(t, filepath.Join(reads, "acme", "f"), "x", 0o600)
	write(t, filepath.Join(work, "f"), "x", 0o600)
	write(t, filepath.Join(base, "outside", "f"), "x", 0o600)
	for link, to := range map[string]string{filepath.Join(data, "out"): filepath.Join(base, "outside"), filepath.Join(data, "alias"): work,
		filepath.Join(base, "datalink"): data} {
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		path, data string
		ok         bool
	}{
		"the copies":                     {reads, data, true},
		"a data directory behind a link": {filepath.Join(base, "datalink", "reads", "s-1"), filepath.Join(base, "datalink"), true},
		"outside the data directory":     {filepath.Join(base, "outside"), data, false},
		"a link out of it":               {filepath.Join(data, "out"), data, false},
		"a link to the worktree":         {filepath.Join(data, "alias"), data, false},
		"the data directory itself":      {data, data, false},
		"the worktree":                   {work, data, false},
		"above the worktree":             {filepath.Dir(work), data, false},
		"missing":                        {filepath.Join(data, "none"), data, false},
		"not clean":                      {reads + "/../s-1", data, false},
		"relative":                       {"reads", data, false},
	} {
		if err := checkReadOnly(tc.path, []string{tc.data}, []string{work}); (err == nil) != tc.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Only the releases the agent's PATH names are shown: <sdkDir>/<sdk>/<version>, whatever lies below them on the PATH.
func TestSDKReleases(t *testing.T) {
	t.Parallel()
	const sdks = "/data/sdks"
	for name, tc := range map[string]struct {
		path string
		want []string
	}{
		"a release's bin":          {"/usr/bin:/data/sdks/go/1.27.5/bin", []string{"/data/sdks/go/1.27.5"}},
		"two SDKs, each once":      {"/data/sdks/go/1.27.5/bin:/data/sdks/node/26.15.1/bin:/data/sdks/go/1.27.5/pkg/tool", []string{"/data/sdks/go/1.27.5", "/data/sdks/node/26.15.1"}},
		"the release itself":       {"/data/sdks/go/1.27.5", []string{"/data/sdks/go/1.27.5"}},
		"not the SDK directory":    {"/data/sdks:/data/sdks/go", nil},
		"nothing else of the data": {"/data/keys:/data/sdksx/go/1/bin:/data", nil},
		"no way out with dots":     {"/data/sdks/go/../../keys/bin:/data/sdks/go/1.27.5/../../../keys", nil},
		"relative entries":         {"sdks/go/1.27.5/bin::.", nil},
		"no PATH":                  {"", nil},
	} {
		if got := sdkReleases([]string{"HOME=/h", "PATH=/ignored/first", "PATH=" + tc.path}, sdks); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// A release is shown only as <sdkDir>/<sdk>/<version> of an SDK directory inside the runner's data directory, a
// plain directory that overlaps nothing the agent may write.
func TestCheckSDK(t *testing.T) {
	t.Parallel()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	data := filepath.Join(base, "data")
	sdks, work := filepath.Join(data, "sdks"), filepath.Join(data, "workspaces", "w")
	rel := filepath.Join(sdks, "go", "1.27.5")
	write(t, filepath.Join(rel, "bin", "go"), "x", 0o700)
	write(t, filepath.Join(work, "f"), "x", 0o600)
	write(t, filepath.Join(data, "keys", "id"), "x", 0o600)
	write(t, filepath.Join(base, "outside", "go", "1.0.0", "bin", "go"), "x", 0o700)
	for link, to := range map[string]string{filepath.Join(sdks, "go", "9.9.9"): filepath.Join(data, "keys"),
		filepath.Join(sdks, "evil"): filepath.Join(base, "outside", "go")} {
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		path, sdkDir string
		writable     []string
		ok           bool
	}{
		"a release":                           {rel, sdks, []string{work}, true},
		"its bin directory":                   {filepath.Join(rel, "bin"), sdks, nil, false},
		"the SDK's directory":                 {filepath.Dir(rel), sdks, nil, false},
		"the SDK directory itself":            {sdks, sdks, nil, false},
		"a link to the runner's keys":         {filepath.Join(sdks, "go", "9.9.9"), sdks, nil, false},
		"through a link out of the directory": {filepath.Join(sdks, "evil", "1.0.0"), sdks, nil, false},
		"missing":                             {filepath.Join(sdks, "go", "0.0.1"), sdks, nil, false},
		"not clean":                           {rel + "/../1.27.5", sdks, nil, false},
		"no SDK directory":                    {rel, "", nil, false},
		"an SDK directory outside the data":   {filepath.Join(base, "outside", "go", "1.0.0"), filepath.Join(base, "outside"), nil, false},
		"the data directory as SDK directory": {filepath.Join(data, "keys", "id"), data, nil, false},
		"writable for the agent":              {rel, sdks, []string{rel}, false},
		"inside a writable directory":         {rel, sdks, []string{data}, false},
	} {
		if err := checkSDK(tc.path, tc.sdkDir, []string{data}, tc.writable); (err == nil) != tc.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSystemVisible(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	write(t, filepath.Join(home, "sdk", "go1.27.5", "bin", "go"), "x", 0o700)
	if err := os.Symlink("/bin/sh", filepath.Join(home, "sh")); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{"/bin/sh": true, "/usr/bin/env": true, filepath.Join(home, "sdk", "go1.27.5", "bin", "go"): false,
		filepath.Join(home, "sh"): false, "/usr/bin/no-such-tool-here": false, "bin/sh": false, "": false, "/etc/passwd": false} {
		if got := SystemVisible(p); got != want {
			t.Errorf("%q: %v", p, got)
		}
	}
}

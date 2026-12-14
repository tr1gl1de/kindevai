//go:build unix

package cliagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	clistatus "github.com/tr1gl1de/kindevai/internal/runner/clistatus/app"
)

// LoginStatus tells, for every AI CLI, whether it is installed, its version and whether it is signed in (KIN-281, KB
// KIN-A-22). It asks the CLI's documented status command and looks only at the exit code: the output, which may name
// an account, is never read. A login in the runner's own store, and a CLI version without that command, are judged by
// the file's metadata; the content of a login file is never read here nor given to the CLI asked. What is not clear stays unknown.
type LoginStatus struct {
	// Home is the CLIs' HOME and LookPath finds a CLI (as for the attempts' adapters).
	Home     string
	LookPath func(string) (string, error)
	GOOS     string
	// Layout is how this runner is installed (protocol.LayoutUser, …), reported with the states.
	Layout  string
	Timeout time.Duration // of one CLI call; DefaultStatusTimeout when zero
	// UserBins are patterns (filepath.Glob) of the directories people install CLIs to (UserBinDirs). A CLI found only
	// there is reported as outside the PATH, never run. Nil: not looked for.
	UserBins []string
	// Managed tells a CLI the runner installed itself from the machine owner's (KIN-290); nil: none.
	Managed func(path string) bool

	mu       sync.Mutex
	versions map[string]string // printed version by binary (fileID)
}

// DefaultStatusTimeout bounds one call of a CLI.
const DefaultStatusTimeout = 15 * time.Second

// The first versions with a documented status command (exit code 0: signed in, 1: not). An older one is never asked:
// it could take the words for a prompt.
const (
	MinClaudeStatusVersion = "2.1.41" // claude auth status
	MinCodexStatusVersion  = "0.20.0" // codex login status (verified in its source at this release)
)

// StatusArgs is Claude Code's sign-in status command, nil when the version printed by the CLI predates it.
func (Claude) StatusArgs(version string) []string {
	if !versionAtLeast(version, MinClaudeStatusVersion) {
		return nil
	}
	return []string{"auth", "status"}
}

// LoginFiles are where, relative to HOME, a login of the CLI is kept, the CLI's own file first.
func (Claude) LoginFiles() []string { return []string{".claude/.credentials.json", ClaudeTokenFile} }

// StoredLogin: the token of `ai-runner cli-login claude`, private to this user (else it is never used) and within its
// lifetime since it was written. Whether it was revoked shows only when a task uses it.
func (Claude) StoredLogin(home string, now time.Time) bool {
	fi, err := os.Lstat(filepath.Join(home, ClaudeTokenFile))
	return err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o077 == 0 && now.Before(fi.ModTime().Add(ClaudeTokenLifetime))
}

// StatusArgs is Codex's sign-in status command, nil when the version printed by the CLI predates it.
func (Codex) StatusArgs(version string) []string {
	if !versionAtLeast(strings.TrimPrefix(version, "codex-cli "), MinCodexStatusVersion) {
		return nil
	}
	return []string{"login", "status"}
}

// LoginFiles are where, relative to HOME, a login of the CLI is kept.
func (Codex) LoginFiles() []string { return []string{".codex/auth.json"} }

// StoredLogin: the runner keeps no Codex login of its own (`codex login` writes auth.json).
func (Codex) StoredLogin(string, time.Time) bool { return false }

// statusDialects are the CLIs reported, in this order.
func statusDialects() []Dialect { return []Dialect{Claude{}, Codex{}} }

// UserBinDirs are the usual per-user places of npm, nvm and the CLIs' own installers under the given homes, and
// Homebrew's: a service manager's PATH often lacks them.
func UserBinDirs(homes ...string) []string {
	out := []string{"/usr/local/bin", "/opt/homebrew/bin", "/home/linuxbrew/.linuxbrew/bin"}
	for i, h := range homes {
		if !filepath.IsAbs(h) || slices.Contains(homes[:i], h) {
			continue
		}
		for _, rel := range []string{".local/bin", "bin", ".npm-global/bin", ".npm-packages/bin", ".nvm/versions/node/*/bin",
			".local/share/fnm/node-versions/*/installation/bin", ".volta/bin", ".bun/bin", ".asdf/shims",
			".local/share/mise/shims", ".local/share/pnpm", ".claude/local"} {
			out = append(out, filepath.Join(h, rel))
		}
	}
	return out
}

// Binaries are the CLIs' binaries as they are now, by name. It only stats files: what it finds outside the PATH is
// reported, never run.
func (s *LoginStatus) Binaries() map[string]clistatus.Binary {
	out := map[string]clistatus.Binary{}
	for _, d := range statusDialects() {
		if bin, ok := findCLI(s.LookPath, d.Name()); ok {
			out[d.Name()] = clistatus.Binary{Path: bin, ID: fileID(bin)}
		} else {
			out[d.Name()] = clistatus.Binary{Outside: s.outside(d.Name())}
		}
	}
	return out
}

// outside finds an executable file called name in UserBins.
func (s *LoginStatus) outside(name string) string {
	for _, dir := range s.UserBins {
		found, _ := filepath.Glob(filepath.Join(dir, name))
		for _, f := range found {
			if fi, err := os.Stat(f); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
				return f
			}
		}
	}
	return ""
}

// Fingerprint changes when a CLI is installed, updated or removed and when a login file appears, changes or goes: the
// moment to Inspect again. It only stats files.
func (s *LoginStatus) Fingerprint() string {
	var b strings.Builder
	bins := s.Binaries()
	for _, d := range statusDialects() {
		fmt.Fprintf(&b, "%s=%+v;", d.Name(), bins[d.Name()])
		for _, rel := range d.LoginFiles() {
			fmt.Fprintf(&b, "%s;", fileID(filepath.Join(s.Home, rel)))
		}
	}
	return b.String()
}

// Inspect checks every CLI now.
func (s *LoginStatus) Inspect(ctx context.Context) protocol.CLIStatus {
	st := protocol.CLIStatus{Layout: s.Layout, CLIs: []protocol.CLIState{}, Installer: true}
	for _, d := range statusDialects() {
		st.CLIs = append(st.CLIs, s.inspect(ctx, d))
	}
	return st
}

func (s *LoginStatus) inspect(ctx context.Context, d Dialect) protocol.CLIState {
	c := protocol.CLIState{Name: d.Name(), Login: protocol.LoginUnknown}
	bin, ok := findCLI(s.LookPath, d.Name())
	if !ok {
		c.OutsidePath = s.outside(d.Name()) != ""
		return c
	}
	c.Installed, c.Managed = true, s.Managed != nil && s.Managed(bin)
	// The environment and HOME of an attempt but for the stored token, in an empty directory: no project's settings
	// take part.
	env := (&Adapter{Dialect: d, Config: Config{Binary: bin, Home: s.Home}}).baseEnv(nil)
	dir, err := os.MkdirTemp("", "kindev-status-")
	if err != nil {
		return c
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if c.Version = s.version(ctx, bin, env, dir); c.Version == "" {
		return c // it does not run
	}
	if d.StoredLogin(s.Home, time.Now()) {
		c.Login = protocol.LoginSignedIn
		return c
	}
	usable := regular(s.Home, d.LoginFiles()[0])
	args := d.StatusArgs(c.Version)
	if args == nil {
		c.Login = fileLogin(usable, s.GOOS)
		return c
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	switch code, ok := exitCode(ctx, bin, args, env, dir); {
	case !ok:
	case code == 1:
		c.Login = protocol.LoginSignedOut
	case code == 0 && (usable || s.GOOS != "linux"):
		c.Login = protocol.LoginSignedIn
	case code == 0:
		// Signed in by something a strict sandbox does not have (a keyring, a helper or provider in the CLI's
		// settings): whether a task can use it depends on its network profile.
	}
	return c
}

// fileLogin judges a CLI without a status command by its login file. Outside Linux the login may be in the system's
// keychain, so a missing file says nothing.
func fileLogin(usable bool, goos string) string {
	switch {
	case usable:
		return protocol.LoginSignedIn
	case goos == "linux":
		return protocol.LoginSignedOut
	}
	return protocol.LoginUnknown
}

func (s *LoginStatus) timeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return DefaultStatusTimeout
}

// version is the first line of `<bin> --version`, asked once per binary file; "" when it cannot be told.
func (s *LoginStatus) version(ctx context.Context, bin string, env []string, dir string) string {
	id := bin + "|" + fileID(bin)
	s.mu.Lock()
	v, ok := s.versions[id]
	s.mu.Unlock()
	if ok {
		return v
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout())
	defer cancel()
	out, err := runBounded(ctx, bin, []string{"--version"}, env, dir)
	if err != nil {
		return ""
	}
	if v = versionLine(string(out)); v == "" {
		return "" // asked again next time
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.versions == nil || len(s.versions) > 16 { // an updated CLI leaves its old entry behind
		s.versions = map[string]string{}
	}
	s.versions[id] = v
	return v
}

// versionLine is the printed version as the wire takes it: the first line, no control characters, bounded.
func versionLine(out string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(strings.ToValidUTF8(out, "")), "\n")
	line = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, line))
	for len(line) > protocol.MaxCLIVersionLen {
		_, size := utf8.DecodeLastRuneInString(line)
		line = line[:len(line)-size]
	}
	return line
}

// fileID identifies a file's current content by its metadata; "-" when there is no such file. The inode tells two
// releases of an npm package apart: npm gives every file the same time, and a small launcher may keep its size.
func fileID(name string) string {
	fi, err := os.Stat(name)
	if err != nil {
		return "-"
	}
	id := fmt.Sprintf("%d.%d", fi.ModTime().UnixNano(), fi.Size())
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		id += fmt.Sprintf(".%d", st.Ino)
	}
	return id
}

// exitCode runs a fixed command like runBounded, its whole output discarded, and returns its exit code; ok false when
// it did not run to its end.
func exitCode(ctx context.Context, bin string, args, env []string, dir string) (code int, ok bool) {
	cmd := groupCommand(ctx, bin, args, env, dir)
	err := cmd.Run()
	if err == nil {
		return 0, true
	}
	var ee *exec.ExitError
	if ctx.Err() != nil || !errors.As(err, &ee) || !ee.Exited() {
		return 0, false
	}
	return ee.ExitCode(), true
}

// groupCommand is a fixed command in its own process group (killed with ctx) with nothing on stdin and its output
// discarded.
func groupCommand(ctx context.Context, bin string, args, env []string, dir string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, bin, args...) //nolint:gosec // G204: the operator's CLI binary, fixed arguments
	cmd.Env, cmd.Dir = env, dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

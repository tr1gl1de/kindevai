//go:build unix

package cliagent

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// Command is the CLI's process: the launcher runs it through `agent-exec` (KIN-79), inside the strict egress
// sandbox when the attempt's profile is strict (KIN-31).
type Command struct {
	Path string
	Args []string
	Env  []string
	Dir  string
	// RuleFiles are the files the CLI loads as rules (KIN-437): names and hashes for the attempt's report.
	RuleFiles domain.RuleFiles
}

// Defaults of Config and of agent-exec.
const (
	DefaultPath = "/usr/local/bin:/usr/bin:/bin"
	// DefaultGrace is agent-exec's time between SIGTERM and SIGKILL when the run's timeout passes.
	DefaultGrace   = 5 * time.Second
	DefaultMaxLine = 4 << 20
	// stderrTail is how much of the end of stderr is kept to explain a failure.
	stderrTail = 4 << 10
)

// Config is the runner's configuration of one CLI. It comes from the runner's operator, never from a task.
type Config struct {
	// Binary is the CLI's absolute path. Empty: LookPath finds it on the runner's PATH at every use (KIN-285), so a CLI
	// installed, updated or removed while the runner runs counts at once.
	Binary   string
	LookPath func(name string) (string, error)
	// Home is the CLI's HOME: the runner user's home, where the CLI keeps its local login (~/.claude, ~/.codex).
	// It must not lie inside a workspace, so the agent never sees the login.
	Home string
	// Path is the CLI's PATH; DefaultPath plus the binary's directory when empty.
	Path string
	// Env is extra KEY=VALUE variables set by the operator (e.g. a proxy on the host, CODEX_HOME). Nothing else of
	// the runner's environment (where Control Plane secrets may live) is inherited.
	Env []string
	// ProxyEnv are the proxy variables of the runner's service (ProxyVars, KIN-289), for a CLI outside the sandbox.
	ProxyEnv []string
	// Extensions are the operator's opt-ins to their own hooks and MCP servers (--agent-hooks, --agent-mcp; KIN-437),
	// cut by the floor for each run (domain.AgentExtensions.For).
	Extensions domain.AgentExtensions
	// MaxLine bounds one output line kept for parsing (longer lines are passed through but not parsed);
	// DefaultMaxLine when zero.
	MaxLine int
}

// Adapter builds the command of one CLI.
type Adapter struct {
	Dialect Dialect
	Config  Config
	// Logger gets the adapter's warnings (repository rules a mode cannot apply); nil: not logged.
	Logger *slog.Logger
}

// Installed returns the adapter with the CLI's binary as it is now; ok false when there is none. Only an absolute path
// is ever used (a PATH entry relative to the working directory is not trusted).
func (a *Adapter) Installed() (*Adapter, bool) {
	if a.Config.Binary != "" {
		return a, true
	}
	if a.Config.LookPath == nil {
		return nil, false
	}
	bin, ok := findCLI(a.Config.LookPath, a.Dialect.Name())
	if !ok {
		return nil, false
	}
	found := *a
	found.Config.Binary = bin
	return &found, true
}

func findCLI(look func(string) (string, error), name string) (string, bool) {
	bin, err := look(name)
	if err != nil || !filepath.IsAbs(bin) {
		return "", false
	}
	return bin, true
}

// Command validates the request and returns the CLI's command in permission mode p (the caller decided p with
// domain.ChoosePermissions and runs the command with the prompt file on stdin).
func (a *Adapter) Command(req domain.AgentRequest, p domain.Permissions) (Command, error) {
	if err := a.check(req); err != nil {
		return Command{}, err
	}
	return a.command(req, p)
}

func (a *Adapter) command(req domain.AgentRequest, p domain.Permissions) (Command, error) {
	env, err := a.env(req.Confined)
	if err != nil {
		return Command{}, err
	}
	env = withPathDirs(env, req.PathDirs)
	// KIN-424, KIN-509: the repository's rules apply as they are. The machine's settings are read (with the very HOME and
	// CODEX_HOME of the CLI's environment, the last value of each winning as for the process) only for the extensions.
	home := envValue(env, "HOME")
	if !filepath.IsAbs(home) { // never a path relative to the runner's working directory
		home = a.Config.Home
	}
	machine := domain.ReadMachineSettings(ReadMachineFiles(home, env))
	req.Rules = domain.EffectiveRules(req.Repo)
	if err := req.Rules.Check(); err != nil {
		return Command{}, fmt.Errorf("%w: %w", domain.ErrInvalidAgentRequest, err)
	}
	if err := a.extensions(&req, p, home, machine); err != nil {
		return Command{}, err
	}
	if req.MemoryDir != "" {
		env = append(env, ClaudeMemoryEnv)
	}
	if req.Tools != nil { // KIN-648: the run's token, in the environment only
		env = append(env, panelTokenEnv+"="+req.Tools.Token.Reveal())
	}
	if a.Dialect.Name() == domain.AgentClaude && p != domain.PermissionsBypass { // KIN-476: git runs no configured program
		if req.GitDir != "" { // the pinned git isolates the agent's own git (KIN-494, gitreadonly.go)
			env = append(env, safeGitEnv()...)
		} else {
			env = append(env, isolatedGitEnv()...)
		}
	}
	operatorCodex := codexHomeOf(home, env)
	if req.CodexHome != "" && a.Dialect.Name() == domain.AgentCodex {
		if err := buildCodexHome(req.CodexHome, operatorCodex, req.Ext.Hooks); err != nil {
			return Command{}, err
		}
		env = append(env, "CODEX_HOME="+req.CodexHome) // the last one wins
	}
	if p == domain.PermissionsBypass && a.Dialect.Name() == domain.AgentCodex && !req.Rules.Codex.Empty() && a.Logger != nil {
		// The bypass turns Codex's own sandbox off, so there is nothing its sandbox_mode or network_access could narrow:
		// the strict egress sandbox confines the run instead (KIN-426).
		a.Logger.Warn("the repository's Codex sandbox settings do not apply in the permission bypass (the strict egress sandbox confines it)",
			"sandboxMode", req.Rules.Codex.SandboxMode, "networkOff", req.Rules.Codex.NetworkAccess != nil)
	}
	if req.Chat && a.Dialect.Name() == domain.AgentClaude { // KIN-655, chatsettings.go
		if req.UserSettings = readChatSettings(home, env); req.UserSettings != nil {
			env = append(req.UserSettings.Env, env...) // the runner's own variables win: exec takes the last
		}
	}
	if req.Chat && a.Dialect.Name() == domain.AgentCodex {
		if req.CodexFeatures, err = codexFeatures(a.Config.Binary, env, a.Config.Home); err != nil {
			return Command{}, err
		}
	}
	args := a.Dialect.Args(req, p)
	for _, x := range args { // never truncated: a deny line that does not fit fails the attempt
		if len(x) > domain.MaxCLIArg {
			return Command{}, fmt.Errorf("%w: the repository's agent settings do not fit on the command line (%d bytes)",
				domain.ErrInvalidAgentRequest, len(x))
		}
	}
	return Command{Path: a.Config.Binary, Args: args, Env: env, Dir: req.Workdir,
		RuleFiles: ruleFiles(a.Dialect.Name(), req, home, operatorCodex)}, nil
}

// envValue is the value of key in env, the last one when it is set more than once (as exec passes it).
func envValue(env []string, key string) string {
	v := ""
	for _, kv := range env {
		if x, ok := strings.CutPrefix(kv, key+"="); ok {
			v = x
		}
	}
	return v
}

// check validates the request against the adapter's configuration.
func (a *Adapter) check(req domain.AgentRequest) error {
	if err := req.Check(); err != nil {
		return err
	}
	if req.Agent != a.Dialect.Name() {
		return fmt.Errorf("%w: agent %q on the %s adapter", domain.ErrInvalidAgentRequest, req.Agent, a.Dialect.Name())
	}
	c := a.Config
	if !filepath.IsAbs(c.Binary) || !filepath.IsAbs(c.Home) {
		return errors.New("the CLI's binary and HOME must be absolute paths")
	}
	// Compare resolved paths: a symlink must not place HOME (the CLI's login) or the prompt inside the workspace.
	// (While agent and runner share a uid the agent can still reach HOME at run time; isolating it is the
	// sandbox's job, KIN-31.)
	wd, home, pf, err := resolve(req.Workdir, c.Home, req.PromptFile)
	if err != nil {
		return err
	}
	if domain.Within(home, wd) {
		return errors.New("the CLI's HOME lies inside the workspace: its login would be exposed to the agent")
	}
	if domain.Within(pf, wd) {
		return fmt.Errorf("%w: prompt file", domain.ErrInvalidAgentRequest)
	}
	return nil
}

func resolve(paths ...string) (string, string, string, error) {
	out := make([]string, len(paths))
	for i, p := range paths {
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			return "", "", "", fmt.Errorf("resolving %s: %w", filepath.Base(p), err)
		}
		out[i] = r
	}
	return out[0], out[1], out[2], nil
}

func openPrompt(name string) (*os.File, error) {
	f, err := os.Open(name) //nolint:gosec // G304: the attempt's own prompt file, checked to lie outside the workspace
	if err != nil {
		return nil, fmt.Errorf("opening the prompt: %w", err)
	}
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		_ = f.Close()
		return nil, errors.New("the prompt is not a regular file")
	}
	return f, nil
}

// env is the CLI's whole environment: operator variables, the dialect's, then the fixed base (which wins), and outside
// the sandbox (confined) the host's proxy.
func (a *Adapter) env(confined bool) ([]string, error) {
	login, _, err := a.Dialect.LoginEnv(a.Config.Home)
	if err != nil {
		return nil, err
	}
	env := a.baseEnv(login)
	if confined {
		return env, nil
	}
	p, _ := a.HostProxy() // unreadable CLI settings fail the address check (Exit), not a run without it
	return append(env, p.env()...), nil
}

// baseEnv is env with the given login variables.
func (a *Adapter) baseEnv(login []string) []string {
	path := a.Config.Path
	if path == "" {
		path = DefaultPath + ":" + filepath.Dir(a.Config.Binary)
	}
	env := append([]string{}, a.Config.Env...)
	env = append(env, login...)
	env = append(env, a.Dialect.Env()...)
	return append(env, "HOME="+a.Config.Home, "PATH="+path, "LANG=C.UTF-8", "TERM=dumb", "NO_COLOR=1")
}

// withPathDirs puts dirs after the PATH of env (domain.PathWith): the step tools the runner found beside its
// service's PATH and the SDKs of its data directory. They never go before the adapter's own directories, so nothing
// found in a place the runner's user can write stands in for a system tool.
func withPathDirs(env, dirs []string) []string {
	if len(dirs) == 0 {
		return env
	}
	path := domain.PathWith(envValue(env, "PATH"), dirs)
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "PATH=") {
			out = append(out, kv)
		}
	}
	return append(out, "PATH="+path)
}

// tailBuffer keeps the last stderrTail bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if over := len(t.buf) - stderrTail; over > 0 {
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

// Command ai-runner is the kindevai Runner daemon: it holds the machine's Ed25519 identity, enrolls with a
// Control Plane, keeps an outbound WSS connection to it and (later) runs AI CLIs in git worktrees.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	cliinstall "github.com/tr1gl1de/kindevai/internal/runner/cliinstall/app"
	clistatus "github.com/tr1gl1de/kindevai/internal/runner/clistatus/app"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/adapters/configfile"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/adapters/controlplane"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/adapters/keyfile"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/adapters/probe"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/adapters/spool"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/app"
	"github.com/tr1gl1de/kindevai/internal/runner/connection/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/egress/adapters/configstore"
	"github.com/tr1gl1de/kindevai/internal/runner/egress/adapters/nsbox"
	egress "github.com/tr1gl1de/kindevai/internal/runner/egress/app"
	"github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/adapters/procfs"
	hostmetrics "github.com/tr1gl1de/kindevai/internal/runner/hostmetrics/app"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/datadir"
	"github.com/tr1gl1de/kindevai/internal/runner/platform/secfile"
	sdkfind "github.com/tr1gl1de/kindevai/internal/runner/sdkfind/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/attachments"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/cliagent"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/journal"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/livethoughts"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/mockagent"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/outputs"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/process"
	"github.com/tr1gl1de/kindevai/internal/runner/session/adapters/spoolevents"
	sessionapp "github.com/tr1gl1de/kindevai/internal/runner/session/app"
	sessiondomain "github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	"github.com/tr1gl1de/kindevai/internal/runner/workspace/adapters/gitcli"
	workspaceapp "github.com/tr1gl1de/kindevai/internal/runner/workspace/app"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

const maxTokenInput = 4 << 10

// env is the process environment the commands use; tests substitute it.
type env struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	// readSecret prompts on the terminal without echo; nil when stdin is not a terminal.
	readSecret     func(prompt string) (string, error)
	defaultDataDir string
	hostname       func() (string, error)
	// lookPath finds a CLI (exec.LookPath when nil).
	lookPath func(string) (string, error)
	// cliSource is where cli-install gets its packages (tests; the npm registry when nil).
	cliSource func() (cliinstall.Source, error)
	// machine is where the step tools are looked for beside the PATH (tests: an empty one, so the host's own tools
	// are neither advertised nor run; this machine and the runner's user when nil).
	machine *sdkfind.Layout
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	home, _ := os.UserHomeDir()
	e := &env{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, hostname: os.Hostname,
		defaultDataDir: datadir.Default(os.Geteuid(), home, os.Getenv("XDG_DATA_HOME"))}
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) { //nolint:gosec // G115: fd fits int
		e.readSecret = func(prompt string) (string, error) {
			fmt.Fprint(os.Stderr, prompt)
			b, err := term.ReadPassword(fd)
			fmt.Fprintln(os.Stderr)
			return string(b), err
		}
	}
	err := run(ctx, os.Args[1:], e)
	stop()
	var ee exitError
	if errors.As(err, &ee) {
		os.Exit(int(ee))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ai-runner:", err)
		os.Exit(exitCode(err))
	}
}

// exitConfig (EX_CONFIG) marks failures a restart cannot fix (not enrolled, insecure or mismatched key, revoked
// runner, untrusted TLS certificate, unsupported protocol); the service units do not restart on it.
const exitConfig = 78

// exitError is a child mode's exit code (mock-agent).
type exitError int

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

func exitCode(err error) int {
	var ee exitError
	if errors.As(err, &ee) {
		return int(ee)
	}
	for _, target := range []error{domain.ErrNotEnrolled, domain.ErrFingerprintMismatch, domain.ErrInvalidKey,
		domain.ErrServerURL, domain.ErrPlainHTTP, app.ErrNoKey, secfile.ErrInsecure, domain.ErrRunnerRevoked,
		domain.ErrUnsupportedProtocol, domain.ErrTLSVerification, domain.ErrAudienceMismatch} {
		if errors.Is(err, target) {
			return exitConfig
		}
	}
	return 1
}

const usage = `usage: ai-runner <command> [flags]

commands:
  enroll       register this machine with a Control Plane using a one-time token:
               ai-runner enroll --server https://kindevai.example.com
               the token is read from the prompt, stdin or --token-file, never from arguments
  fingerprint  print the key fingerprint to compare with the runner's card in Dashboard -> Runners
  run          run the daemon (systemd/launchd services start this)
  test-network check the proxy, egress IP and required endpoints with the network profile from the Control Plane
  cli-login    log an AI CLI in for this runner, in its CLI home (--cli-home):
               ai-runner cli-login claude   store the long-lived token from ` + "`claude setup-token`" + ` (prompt or stdin)
               ai-runner cli-login codex [-- <codex login flags>]   run ` + "`codex login`" + ` with HOME=<cli home>
               ai-runner cli-login status   show what each CLI is logged in with
  cli-install  install Claude Code or Codex for this runner, or update the copy installed this way:
               ai-runner cli-install claude|codex   the vendor's official npm package (signature and SHA-512
               checked, no Node.js, no root) into <cli home>/.local/share/kindevai-clis; a CLI you installed
               yourself is never changed
  version      print the version
  self-update  (run by kindevai-runner-update.service) apply the update the daemon was asked for from the
               Dashboard (ai-runner run --self-update): GitHub release only, SHA-256 verified, rolled back if the
               new agent does not connect

common flags:
  --data-dir   runner data directory (default /var/lib/kindevai-runner as root,
               ~/.local/share/kindevai-runner otherwise)
  --cli-home   (run, cli-login, cli-install) the AI CLIs' HOME, where their logins live (default $KINDEV_RUNNER_CLI_HOME,
               else the runner user's HOME); outside the data directory
`

func run(ctx context.Context, args []string, e *env) error {
	if len(args) == 0 {
		fmt.Fprint(e.stderr, usage)
		return errors.New("missing command")
	}
	switch args[0] {
	case "enroll":
		return enroll(ctx, args[1:], e)
	case "fingerprint":
		return fingerprint(ctx, args[1:], e)
	case "run":
		return daemon(ctx, args[1:], e)
	case "mock-agent": // the MockAgentAdapter's child process (KIN-23); started by the daemon, not by users
		if code := mockagent.Main(args[1:], e.stdout, e.stderr); code != 0 {
			return exitError(code)
		}
		return nil
	case "agent-exec": // the AI CLI wrapper of an attempt (KIN-79); started by the daemon, not by users
		if code := cliagent.ExecMain(args[1:], e.stderr); code != 0 {
			return exitError(code)
		}
		return nil
	case "sandbox-exec": // the strict egress sandbox's helper (KIN-31); started by the daemon, not by users
		if code := nsbox.Main(args[1:], e.stderr); code != 0 {
			return exitError(code)
		}
		return nil
	case gitcli.HelperCommand: // git's credential helper (KIN-29); started by git during a fetch, not by users
		if code := gitcli.HelperMain(args[1:], e.stdin, e.stdout); code != 0 {
			return exitError(code)
		}
		return nil
	case "self-update": // run by kindevai-runner-update.service (KIN-232), not by users
		return selfUpdateCmd(ctx, args[1:], e)
	case "test-network":
		return testNetwork(ctx, args[1:], e)
	case "cli-login":
		return cliLogin(ctx, args[1:], e)
	case "cli-install":
		return cliInstall(ctx, args[1:], e)
	case "version":
		fmt.Fprintf(e.stdout, "ai-runner %s %s/%s\n", version, runtime.GOOS, runtime.GOARCH)
		return nil
	case "help", "-h", "--help":
		fmt.Fprint(e.stdout, usage)
		return nil
	}
	fmt.Fprint(e.stderr, usage)
	return fmt.Errorf("unknown command %q", args[0])
}

func flags(name string, e *env) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet("ai-runner "+name, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	return fs, fs.String("data-dir", e.defaultDataDir, "runner data directory")
}

func service(d *datadir.Dir, e *env) (*app.Service, error) {
	host, err := e.hostname()
	if err != nil {
		return nil, fmt.Errorf("reading hostname: %w", err)
	}
	return &app.Service{
		Keys:         &keyfile.Store{Path: d.KeyPath()},
		Enrollments:  &configfile.Store{Path: d.ConfigPath()},
		ControlPlane: controlplane.New(),
		Host:         domain.Host{Hostname: host, OS: runtime.GOOS, Arch: runtime.GOARCH, Version: version},
	}, nil
}

var errTokenArg = errors.New("the enrollment token is never accepted as an argument (it would be visible in shell history " +
	"and the process list); enter it at the prompt, pipe it on stdin or use --token-file")

func enroll(ctx context.Context, args []string, e *env) error {
	fs, dataDir := flags("enroll", e)
	server := fs.String("server", "", "Control Plane URL (https://, or http:// on this host only)")
	tokenFile := fs.String("token-file", "", "read the one-time token from this file (mode 0600)")
	fs.Func("token", "not supported: see --token-file", func(string) error { return errTokenArg })
	fs.SetOutput(io.Discard) // flag errors would echo the offending value, which may be the token
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stderr)
			fs.PrintDefaults()
			return nil
		}
		if strings.Contains(err.Error(), errTokenArg.Error()) {
			return errTokenArg
		}
		return errors.New("invalid flags; see `ai-runner help`")
	}
	if fs.NArg() > 0 {
		return errTokenArg
	}
	if *server == "" {
		return errors.New("--server is required, e.g. --server https://kindevai.example.com")
	}
	if _, err := domain.ParseServerURL(*server); err != nil { // fail before asking for the token
		return err
	}
	tok, err := readToken(*tokenFile, e)
	if err != nil {
		return err
	}
	d, err := datadir.Open(*dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	svc, err := service(d, e)
	if err != nil {
		return err
	}
	res, err := svc.Enroll(ctx, *server, tok)
	if res.KeyCreated {
		fmt.Fprintf(e.stderr, "Generated a new Ed25519 key: %s\n", d.KeyPath())
	}
	if errors.Is(err, domain.ErrKeyEnrolled) {
		return fmt.Errorf("%w. To enroll this machine as a new runner, revoke the old one in the Dashboard and move %s "+
			"away yourself; ai-runner never replaces a key", err, d.KeyPath())
	}
	if err != nil {
		return err
	}
	en := res.Enrollment
	fmt.Fprintf(e.stdout, "Enrolled runner %s with %s (status: %s).\nFingerprint: %s\n", en.RunnerID, en.Server, en.Status,
		en.Fingerprint)
	fmt.Fprintln(e.stdout, "Compare this fingerprint with the runner's card in Dashboard -> Runners before approving it.")
	return nil
}

// readToken takes the token from --token-file (owner-only), the no-echo prompt on a terminal, or stdin.
func readToken(path string, e *env) (domain.Token, error) {
	raw, err := readSecretInput(path, "Enrollment token (input hidden): ", e)
	if err != nil {
		return domain.Token{}, err
	}
	return domain.ParseToken(raw)
}

// readSecretInput reads a secret from path (owner-only), the no-echo prompt on a terminal, or one line of stdin.
func readSecretInput(path, prompt string, e *env) (string, error) {
	switch {
	case path != "":
		b, err := secfile.ReadPrivate(path, maxTokenInput)
		if err != nil {
			return "", fmt.Errorf("token file: %w", err)
		}
		return string(b), nil
	case e.readSecret != nil:
		s, err := e.readSecret(prompt)
		if err != nil {
			return "", fmt.Errorf("reading the token: %w", err)
		}
		return s, nil
	}
	line, err := bufio.NewReader(io.LimitReader(e.stdin, maxTokenInput)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("reading the token from stdin: %w", err)
	}
	return line, nil
}

func fingerprint(ctx context.Context, args []string, e *env) error {
	fs, dataDir := flags("fingerprint", e)
	if err := fs.Parse(args); err != nil {
		return err
	}
	d, err := datadir.Inspect(*dataDir) // read-only: works while the daemon holds the lock
	if err != nil {
		return err
	}
	svc, err := service(d, e)
	if err != nil {
		return err
	}
	fp, err := svc.Fingerprint(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintln(e.stdout, fp)
	return nil
}

// daemon validates the data directory, key and registration, then keeps the outbound WebSocket connection to the
// Control Plane (challenge-response, reconnect with backoff) until shutdown or a fatal error such as revocation.
func daemon(ctx context.Context, args []string, e *env) error {
	fs, dataDir := flags("run", e)
	projects := fs.String("projects", os.Getenv("KINDEV_RUNNER_PROJECTS"),
		"comma-separated project ids this runner accepts work for (checked by the runner itself); empty: every "+
			"project the Owner granted it")
	gitBaseURL := fs.String("git-base-url", envOr("KINDEV_RUNNER_GIT_BASE_URL", gitcli.DefaultBaseURL),
		"where repositories are fetched from (owner/name -> <url>/owner/name.git); tokens are sent only to this host")
	minFree := fs.Uint64("workspace-min-free-mib", workspaceapp.DefaultMinFree>>20,
		"free space (MiB) the data dir's filesystem needs before a workspace is prepared")
	cliHomeFlag := cliHomeFlag(fs)
	measureSpace := fs.Bool("measure-space", false,
		"allow measuring what takes space in the data dir and docker (I/O-limited, every 6 h; KIN-55)")
	usageProbe := fs.Bool("usage-probe", false,
		"refresh Claude Code's usage limits with its zero-token `claude -p /usage` (KIN-141); off: passive only")
	maxParallel := fs.Int("max-parallel-steps", 0,
		"most steps the Control Plane assigns this runner at once (KIN-76); 0: no limit")
	// KIN-208/210/213: the opt-in to CI workloads in Docker (owner decision 3). SSH provisioning installs the runner
	// with it. AI attempts on such a runner run only in the strict sandbox, which hides Docker from them.
	ciFlag := fs.Bool("ci-workloads", false,
		"run CI workloads (GitHub Actions runners) in Docker for the Control Plane (needs Docker access, which is "+
			"root-equivalent; AI attempts then run only in the strict egress sandbox)")
	// KIN-225: the node owner's own opt-ins, which the Control Plane cannot change.
	allowHostSocket := fs.Bool("allow-host-socket", false,
		"(with --ci-workloads) allow host-socket GitHub runners on this host: their jobs reach the host's Docker "+
			"socket, which is root on this host, and their containers are not limited; off by default")
	dindRepos := fs.String("dind-image-repos", "",
		"(with --ci-workloads) comma-separated repositories the privileged dind sidecar image may come from "+
			"(docker:<version>-dind@sha256 tags only); default docker.io/library/docker")
	// KIN-438: who the attempts' commits are by.
	commitIdentitySetting := fs.String("commit-identity", os.Getenv(commitIdentityEnv),
		"\"Name <email>\": the author and committer of every commit of a task on this runner, the agent's own too; "+
			"default: your global git identity (user.name, user.email in the CLI home), else the GitHub App's bot, else "+
			"a neutral one (default $"+commitIdentityEnv+")")
	// KIN-437: the operator's own hooks and MCP servers for the AI CLIs, off by default (the repository's never run).
	var ext sessiondomain.AgentExtensions
	fs.BoolVar(&ext.Hooks, "agent-hooks", envBool("KINDEV_RUNNER_AGENT_HOOKS"),
		"let the AI CLIs run this machine's own hooks (~/.claude/settings.json, Codex hooks) in tasks that may edit; never in "+
			"read-only runs (reviews, chat); the repository's hooks never run (default $KINDEV_RUNNER_AGENT_HOOKS)")
	fs.BoolVar(&ext.MCP, "agent-mcp", envBool("KINDEV_RUNNER_AGENT_MCP"),
		"let the AI CLIs start this machine's own MCP servers (Claude's user-scope servers in ~/.claude.json, Codex's "+
			"config.toml) in tasks that may edit; never in read-only runs; the repository's .mcp.json never starts "+
			"(default $KINDEV_RUNNER_AGENT_MCP)")
	// KIN-495: the operator's git credentials for the tools of Claude's safe mode, scoped to the project's repositories.
	gitCredsMode := fs.String("agent-git-credentials", os.Getenv("KINDEV_RUNNER_AGENT_GIT_CREDENTIALS"),
		"scoped (default): programs the AI CLI runs in safe mode (npm ci, go mod download) get a git configuration of "+
			"the runner's that passes on your credential helpers and ssh only for the project's repositories and "+
			"--agent-git-allow; operator: your ~/.gitconfig and ssh for every URL, one the agent wrote into a manifest "+
			"included (default $KINDEV_RUNNER_AGENT_GIT_CREDENTIALS)")
	gitAllow := fs.String("agent-git-allow", os.Getenv("KINDEV_RUNNER_AGENT_GIT_ALLOW"),
		"comma-separated URL prefixes (https://git.corp.example/, git@github.com:acme/) whose git dependencies may use "+
			"your credentials besides the project's repositories (default $KINDEV_RUNNER_AGENT_GIT_ALLOW)")
	var seedVals seedFlags
	fs.Var(&seedVals, "repo-seed", "owner/name=/abs/path: fill this repository's first mirror from a local checkout "+
		"(read-only; repeatable; default $"+repoSeedsEnv+", comma-separated; KIN-167)")
	var term terminalOptions
	fs.BoolVar(&term.allow, "allow-terminal", false,
		"allow the Owner to open a shell on this host from the Dashboard (KIN-138): it runs as this runner's OS user "+
			"OUTSIDE any task sandbox; off by default and only this flag enables it")
	fs.StringVar(&term.shell, "terminal-shell", "", "the terminal's shell (default: $SHELL, else /bin/sh)")
	fs.IntVar(&term.sessions, "terminal-sessions", 1, "concurrent terminal sessions (1 to 3)")
	// KIN-232: the opt-in to updates from the panel; install.sh sets it with the update unit it installs.
	selfUpdateMode := fs.String("self-update", os.Getenv(selfUpdateEnv),
		"system or user: let the Owner update this agent from the Dashboard through kindevai-runner-update.service "+
			"(systemd only; the release comes only from the project's GitHub releases, SHA-256 verified, rolled back if "+
			"the new agent does not connect); empty: off")
	updateStateDir := fs.String("update-state-dir", os.Getenv(updateStateDirEnv),
		"(with --self-update) the update unit's state directory, where it leaves the result (default "+
			systemUpdateState+" or ~/.local/state/kindevai-runner-update)")
	// KIN-290: on by default: nothing is installed unless the Owner asks for it, and then only a listed, verified CLI.
	cliInstallMode := fs.String("cli-install", envOr(cliInstallEnv, "on"),
		"on or off: let the Owner install Claude Code or Codex on this machine from the Dashboard (the vendor's official "+
			"npm package, signature-checked, without root, into <cli home>/.local/share/kindevai-clis); a CLI you installed "+
			"yourself is never changed (default $"+cliInstallEnv+", else on)")
	// On by default: only Go and Node, only for a step that needs them, only from their official hosts, verified.
	sdkInstallMode := fs.String("sdk-install", envOr(sdkInstallEnv, "on"),
		"on or off: install Go or Node (with npm) by itself when a step needs it and this machine has none (the official "+
			"release from go.dev or nodejs.org, checksum- and signature-checked, without root, into <data dir>/sdks; "+
			"never as root); off: only what is installed on the machine is used (default $"+sdkInstallEnv+", else on)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	installCLIs, err := cliInstallEnabled(*cliInstallMode)
	if err != nil {
		return err
	}
	installSDKs, err := sdkInstallEnabled(*sdkInstallMode)
	if err != nil {
		return err
	}
	if err := checkSelfUpdateMode(*selfUpdateMode, runtime.GOOS); err != nil { // before anything else starts
		return err
	}
	seeds, err := repoSeeds(seedVals, os.Getenv(repoSeedsEnv))
	if err != nil {
		return err
	}
	ciOpts, err := ciOptionsFrom(*allowHostSocket, *dindRepos)
	if err != nil {
		return err
	}
	if *maxParallel < 0 || *maxParallel > protocol.MaxParallelSteps {
		return fmt.Errorf("--max-parallel-steps %d: must be 0 (no limit) to %d", *maxParallel, protocol.MaxParallelSteps)
	}
	d, err := datadir.Open(*dataDir)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	svc, err := service(d, e)
	if err != nil {
		return err
	}
	en, id, err := svc.Ready(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(e.stderr, "ai-runner %s: runner %s enrolled with %s (fingerprint %s); data dir %s\n", version, en.RunnerID,
		en.Server, en.Fingerprint, d.Path())
	logger := slog.New(slog.NewTextHandler(e.stderr, nil))
	terminal, err := terminalHandler(term, en.RunnerID, os.LookupEnv, logger)
	if err != nil {
		return err
	}
	defer terminal.CloseAll(protocol.TerminalLinkLost) // no shell outlives the daemon
	if terminal.Enabled {
		logger.Warn("terminal enabled (--allow-terminal): the Owner can open a shell on this host as this user, outside "+
			"any task sandbox", "shell", terminal.Shell.Path, "sessions", terminal.Limits.MaxSessions)
	}
	updates, err := selfUpdateAgent(*selfUpdateMode, *updateStateDir, d.Path(), runtime.GOOS, logger)
	if err != nil {
		return err
	}
	if updates != nil {
		updates.Resume(ctx) // KIN-259: finish an update whose updater was killed while it waited for this agent
	}
	ch, closeSpool, err := commandChannel(d, logger)
	if err != nil {
		return err
	}
	defer closeSpool()
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locating the ai-runner binary for the mock agent: %w", err)
	}
	ws, err := newWorkspaces(d.Path(), exe, *gitBaseURL, *minFree, seeds, logger)
	if err != nil {
		return err
	}
	ws.CheckSeeds(ctx)
	ws.m.SweepReads() // KIN-329: copies of other repositories a crash left behind
	trim := time.NewTicker(workspaceapp.TrimReadsEvery)
	defer trim.Stop()
	go ws.m.TrimReads(ctx, trim.C) // KIN-345
	x := newExecutor(ch, d.Path(), exe, splitList(*projects), logger)
	x.Workspaces, x.ChangesEvery = ws, changesEvery // KIN-51: interim changed-file reports while an attempt runs
	defer x.Close()                                 // running attempts keep running; the next start adopts them
	home, err := cliHome(*cliHomeFlag, d.Path())
	if err != nil {
		return err
	}
	look := e.lookPath
	if look == nil {
		look = exec.LookPath
	}
	ownCLIs, onPATH := cliDir(home), look
	look = ownCLIs.LookPath(onPATH) // KIN-290: the service's PATH first, then what the runner installed itself
	agents := cliAgents(home, look) // KIN-79 CLI agents
	gitWarning := ""
	if agents.GitCredentials, gitWarning, err = agentGitCredentials(*gitCredsMode, *gitAllow, *gitBaseURL); err != nil {
		return err
	}
	if gitWarning != "" {
		logger.Warn(gitWarning)
	}
	logger.Info("git credentials of the AI CLIs' tools", "operator", agents.GitCredentials.Operator,
		"allow", agents.GitCredentials.Allow)
	for _, a := range agents.Adapters {
		a.Logger = logger         // KIN-424: repository rules a mode cannot apply
		a.Config.Extensions = ext // KIN-437: the operator's hooks and MCP servers
	}
	logger.Info("AI CLI extensions of this machine", "hooks", ext.Hooks, "mcp", ext.MCP)
	// KIN-423: the operator's own ~/.claude and ~/.codex, trusted
	logMachineSettings(logger, home, os.Environ(), ext)
	if x.Identity, err = commitIdentity(ctx, *commitIdentitySetting, home); err != nil {
		return err
	}
	logger.Info("commit identity", "identity", x.Identity(sessiondomain.GitIdentity{}).Name+" <"+
		x.Identity(sessiondomain.GitIdentity{}).Email+">")
	clis := cliStatus(exe, home, look)
	clis.Managed = ownCLIs.Owns
	watcher, clisChanged := cliWatcher(agents, clis.Binaries, logger)
	watcher.Look()
	go watcher.Run(ctx)                                                                   // KIN-285: CLIs installed, updated or removed from now on
	exits := exitCheck(agents, configstore.File{Path: networkConfigPath(d)}.Load, logger) // KIN-289: the public address the CLIs leave from
	claudeMayRun := func(ctx context.Context) error { return exits.Verify(ctx, "", sessiondomain.AgentClaude) }
	usage := usageTracker(agents, *usageProbe, claudeMayRun, logger) // KIN-141 CLI usage limits (before Recover: adopted attempts too)
	defer usage.Close()
	strict := strictEgress(d, exe, logger)           // KIN-31: strict profiles run only in a verified sandbox
	wireAgents(x, d, agents, strict, exits, *ciFlag) // before Recover: adopted attempts get their CLI and adapter back (KIN-81)
	// The step tools: found beside the service's PATH, Go and Node installed when a step needs them (sdk.go).
	tools := wireStepTools(x, strict, look, sdkInstaller(d.Path(), installSDKs, networkConfigPath(d), logger))
	if e.machine != nil {
		tools.finder.Layout = *e.machine
	}
	if why := tools.installer.Off; why != "" {
		logger.Info("SDKs are not installed by this runner: only what is on the machine is used", "why", why)
	}
	x.Thoughts = &sessionapp.Thoughts{}               // KIN-371: the CLIs' thinking, live only
	wireAttachments(x, controlplane.New(), en.Server) // KIN-124 chat attachments into the attempt's state directory
	wireOutputs(x, controlplane.New(), en.Server)     // KIN-132 agent artifacts back to the Control Plane
	if err := x.Recover(ctx); err != nil {
		return fmt.Errorf("recovering running attempts: %w", err)
	}
	agent := networkAgent(d, logger) // KIN-30 network profiles and Test Network
	agent.Context, agent.Recheck = ctx, exits.Recheck
	// KIN-77, KIN-86: proxy passwords and the CLIs' stored tokens are masked in attempt output.
	x.KnownSecrets = func() []string { return append(agent.Secrets(), agents.Secrets()...) }
	pruner := mirrorPruner(ctx, ws, d.Path(), logger) // KIN-168 the Owner's "prune unused mirrors"
	if !*ciFlag && (*allowHostSocket || *dindRepos != "") {
		logger.Warn("--allow-host-socket and --dind-image-repos take effect only with --ci-workloads")
	}
	var ci *ciWorkloads // KIN-213 the CI workload manager, only with --ci-workloads
	if *ciFlag {
		if ci, err = newCIWorkloads(ctx, d, en.RunnerID, ciOpts, func(ctx context.Context) bool { ok, _ := strict.Supported(ctx); return ok },
			logger); err != nil {
			return fmt.Errorf("CI workloads: %w", err)
		}
		defer ci.closeDocker()
	}
	var installs *cliinstall.Agent // KIN-290 "Install Claude Code" / "Install Codex" in the panel
	cliReports := &clistatus.Reporter{Source: clis}
	if installCLIs && os.Geteuid() == 0 {
		logger.Warn("installing AI CLIs from the Dashboard is off: this runner runs as root")
		installCLIs = false
	}
	if installCLIs {
		netConfig := networkConfigPath(d)
		installs = cliInstallAgent(cliInstaller(ownCLIs, onPATH, func() (cliinstall.Source, error) { return cliSource(netConfig) }, logger),
			d.Path(), logger)
		installCtx, stopInstall := context.WithCancel(ctx)
		defer func() { stopInstall(); installs.Wait() }()
		ch.Commands = withCLIInstall(installCtx, installs, ch.Commands)
		cliReports.Install, cliReports.Changed = installs.State, installs.Changed()
	}
	ch.Commands = withSelfUpdate(updates, withWorkloads(ci, withMirrors(pruner, withUsage(usage, withNetwork(agent, ch.Commands)))))
	pr := probe.New(d.Path())
	pr.LookPath = look // what is advertised is what an attempt will find
	pr.Find, pr.Installable = tools.Find, tools.Installable
	pr.StrictEgress = func(ctx context.Context) bool { ok, _ := strict.Supported(ctx); return ok }
	pr.MaxParallelSteps = *maxParallel
	pr.SeededRepos = ws.SeededRepos                                                                        // KIN-167: names only
	pr.Terminal = terminal.Enabled                                                                         // KIN-138: advertised read-only; the Control Plane cannot change it
	pr.AgentVersion, pr.Commands = version, advertisedCommands(ci != nil, updates != nil, installs != nil) // KIN-231
	rep := &app.Reporter{Probe: pr, Usage: usage.Report}                                                   // KIN-20 heartbeat, capabilities, storage; KIN-141 usage
	recheck := []<-chan struct{}{clisChanged, tools.changed}                                               // an SDK installed for a step is advertised at once
	if *measureSpace {                                                                                     // KIN-55: only with the operator's explicit permission
		rep.Meter = probe.NewSpaceMeter(d.Path()).Measure
	}
	// KIN-209 node metrics: sampled locally whether or not the Control Plane is reachable; sent when granted.
	metrics := &hostmetrics.Collector{Source: procfs.New()}
	go func() { _ = metrics.Run(ctx) }()
	handlers := []app.LinkHandler{ch, rep, networkLink{agent}, exits, mirrorsLink{pruner}, terminal,
		&hostmetrics.Reporter{Source: metrics}, cliReports,
		&livethoughts.Link{Source: x.Thoughts, Busy: livethoughts.BusySpool(ch.Spool)}}
	if updates != nil { // KIN-232: the outcome of the last update rides on the capabilities; every connect is recorded
		pr.Update = updates.LastResult
		recheck = append(recheck, updates.Changed()) // KIN-257: an outcome that needs no restart is reported at once
		go updates.Watch(ctx)
		handlers = append(handlers, selfUpdateLink{updates})
	}
	advertise(ctx, rep, recheck...)
	ciDone := make(chan struct{})
	ciCtx, stopCI := context.WithCancel(ctx) // the manager also ends when the connector stops on a fatal error
	defer stopCI()
	if ci != nil {
		pr.Workloads = ci.capability
		handlers = append(handlers, ci.link)
		go func() { defer close(ciDone); ci.Run(ciCtx) }()
		gov := newGovernor(d, en.RunnerID, ci, metrics, logger) // KIN-215 Resource Governor
		govDone := make(chan struct{})
		go func() { defer close(govDone); runGovernor(ciCtx, gov) }()
		defer func() { stopCI(); <-govDone }() // runs before closeDocker: no decision during the teardown
	} else {
		close(ciDone)
	}
	conn := &app.Connector{Dialer: controlplane.New(), Logger: logger, Handlers: handlers,
		Halt: x.StopAll} // KIN-63: disabled or revoked, the runner stops its attempts itself (fail-closed)
	err = conn.Run(ctx, en, id)
	stopCI()
	<-ciDone // on a host shutdown the manager stops the runners before the agent exits
	return err
}

// wireAgents gives the executor its AI CLIs (KIN-79) and the strict egress sandboxes (KIN-31): the one path an
// execution.assign takes to a CLI. A strict attempt runs only as the command of a verified sandbox (Confine fails
// closed, the CLI never starts on the host), and the permission bypass is the Owner's switch, confined or not (KIN-513)
// (Executor.prepareAgent). A sandboxed CLI attempt gets its task's session store, so the next attempt can resume
// (KIN-86), and is stopped if it fills the store over its quota (KIN-115). With requireStrict (--ci-workloads) an
// attempt that is not confined is refused (KIN-213). Outside the sandbox exits checks the public address before a CLI
// starts and while it runs (KIN-289).
func wireAgents(x *sessionapp.Executor, d *datadir.Dir, agents *cliagent.Agents, strict *egress.Sandboxes,
	exits *egress.ExitCheck, requireStrict bool) {
	x.Agents = agents
	store := &cliagent.SessionStore{Root: filepath.Join(resolved(d.Path()), "cli-sessions")}
	x.Sessions = store // KIN-239: a finished task's sessions go when the Control Plane says so
	resume := &cliagent.Resume{Store: store, Agents: agents, Index: filepath.Join(resolved(d.Path()), "cli-session-index")}
	x.Resumable = resume     // KIN-418: a chat turn resumes its task's session
	agents.Sessions = resume // KIN-455: a Codex run gets only the session it resumes, one of its task's
	x.Egress = confiner{s: strict, sessions: sessionBinds(store), quota: store.OverQuota, requireStrict: requireStrict, exits: exits}
	x.Address = exits
}

// wireAttachments lets the executor download a chat turn's attachments from the Control Plane it is enrolled with
// (the same verified TLS, no proxy) and unpack archives safely in the attempt's state directory.
func wireAttachments(x *sessionapp.Executor, cp *controlplane.Client, server domain.ServerURL) {
	x.Attachments = &attachments.Deliverer{Fetch: func(ctx context.Context, id, token string, w io.Writer, max int64) error {
		return cp.DownloadAttachment(ctx, server, id, token, w, max)
	}}
}

// wireOutputs gives writing CLI attempts an outbox and returns what agent-exec collected from it to the Control
// Plane the runner is enrolled with (the same verified TLS, no proxy), with the attempt's upload token.
func wireOutputs(x *sessionapp.Executor, cp *controlplane.Client, server domain.ServerURL) {
	x.Outputs = &outputs.Returner{Limits: sessiondomain.DefaultOutputLimits(),
		Upload: func(ctx context.Context, token, name, sum string, size int64, body io.Reader) (protocol.OutputStored, error) {
			stored, err := cp.UploadOutput(ctx, server, token, name, sum, size, body)
			if ref, ok := errors.AsType[*controlplane.OutputRefusedError](err); ok {
				return stored, &outputs.Refusal{Status: ref.Status, Code: ref.Code}
			}
			return stored, err
		}}
}

// newExecutor wires the session context (KIN-23) onto the channel: commands start and cancel attempts (the mock
// agent re-executes this binary as `ai-runner mock-agent` in its own process group, with an empty environment),
// the journal under attempts/ survives restarts, and reconciliation reports the running processes.
func newExecutor(ch *app.Channel, dataDir, exe string, projects []string, logger *slog.Logger) *sessionapp.Executor {
	x := &sessionapp.Executor{
		Launcher: &process.Launcher{Program: exe, Args: []string{"mock-agent"}, Env: []string{}},
		Journal:  journal.Dir{Path: attemptsDir(dataDir)},
		Events:   spoolevents.Events{Channel: ch},
		Policy:   sessiondomain.Policy{Projects: projects},
		Logger:   logger,
	}
	ch.Commands, ch.Processes = x.Command, x
	return x
}

// attemptsDir is the attempts journal of the data dir: it survives restarts (KIN-23).
func attemptsDir(dataDir string) string { return filepath.Join(dataDir, "attempts") }

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// envBool is an on/off environment variable: 1, true, yes or on (any case) is on, anything else off.
func envBool(name string) bool { return boolWord(os.Getenv(name)) }

func boolWord(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func splitList(s string) []string {
	var out []string
	for f := range strings.SplitSeq(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// commandChannel opens the event spool (events/, 256 MiB) and the command cursor for the KIN-22 channel; the
// executor (newExecutor) handles its commands.
func commandChannel(d *datadir.Dir, logger *slog.Logger) (*app.Channel, func(), error) {
	dir := filepath.Join(d.Path(), "events")
	sp, err := spool.Open(spool.Config{Dir: dir})
	if err != nil {
		return nil, nil, err
	}
	ch := &app.Channel{Spool: sp, Cursor: spool.CursorFile{Path: filepath.Join(dir, "commands.json")}, Logger: logger}
	return ch, func() { _ = sp.Close() }, nil
}

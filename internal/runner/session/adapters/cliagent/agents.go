//go:build unix

package cliagent

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/tr1gl1de/kindevai/internal/runner/session/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
	limits "github.com/tr1gl1de/kindevai/internal/runner/usage/domain"
)

// Agents is the session executor's AI CLIs (app.Agents, KIN-79): the configured adapters by agent name (installed
// or not: each finds its binary when an attempt starts, KIN-285; a running attempt is never touched). The CLI
// runs as `ai-runner agent-exec` (ExecMain) started by the attempt launcher, so it is adopted after a restart like
// any attempt process; Follow reads the output files it writes.
type Agents struct {
	Adapters map[string]*Adapter
	// Poll is how often a follower looks for new output (DefaultPoll when zero) and Save how often it reports the
	// offsets reached (DefaultSave when zero).
	Poll, Save time.Duration
	// Usage receives the CLI limit windows seen in an attempt's output (KIN-141), apart from its events: observing
	// them never changes the attempt. Nil: not observed.
	Usage func(limits.Snapshot)
	// Sessions copies the Codex session a run resumes into the attempt's own CODEX_HOME (KIN-455, *Resume); nil: a
	// Codex run resumes nothing.
	Sessions CodexSeeder
	// GitCredentials scopes the operator's git credentials for the programs of a Claude run outside the bypass
	// (KIN-495, gitcreds.go).
	GitCredentials GitCredentials
}

// CodexSeeder copies a session of the task's attempts into an attempt's CODEX_HOME.
type CodexSeeder interface {
	// SeedCodex copies the rollout of session into home's sessions directory when an attempt of project/task ran it
	// on this runner (in the same kind of run: confined or not); false when there is none to copy.
	SeedCodex(project, task, session string, confined bool, home string) bool
}

var _ app.Agents = (*Agents)(nil)

// Defaults of Agents.
const (
	DefaultPoll = 100 * time.Millisecond
	DefaultSave = time.Second
)

// Prepare writes the prompt to PromptFile in dir (outside the worktree), creates dir/work as the working directory
// when the request has none, validates the request and builds the CLI's command.
func (g *Agents) Prepare(dir string, req domain.AgentRequest, prompt string, p domain.Permissions) (app.AgentCommand, error) {
	a := g.Adapters[req.Agent]
	if a == nil {
		return app.AgentCommand{}, fmt.Errorf("%w: %s", app.ErrNoAgent, req.Agent)
	}
	a, ok := a.Installed()
	if !ok {
		return app.AgentCommand{}, fmt.Errorf("%w: %s", app.ErrNoAgent, req.Agent)
	}
	if req.Workdir == "" {
		req.Workdir = filepath.Join(dir, "work")
		if err := os.MkdirAll(req.Workdir, 0o700); err != nil {
			return app.AgentCommand{}, fmt.Errorf("creating the working directory: %w", err)
		}
	}
	if req.Confined && !a.Dialect.LoggedIn(a.Config.Home, a.Config.Env, time.Now()) {
		return app.AgentCommand{}, fmt.Errorf("%w: %s has no login (or its token expired) for the sandbox; run "+
			"`ai-runner cli-login %s` on the runner", app.ErrAgentLoggedOut, req.Agent, req.Agent)
	}
	req.PromptFile = filepath.Join(dir, PromptFile)
	if err := writePrompt(req.PromptFile, prompt); err != nil {
		return app.AgentCommand{}, err
	}
	if req.Agent == domain.AgentClaude { // the repository's rules and skills, copied outside the worktree (KIN-437)
		if err := copyRepoRules(dir, &req, p); err != nil {
			return app.AgentCommand{}, err
		}
	}
	if req.Agent == domain.AgentCodex { // its own CODEX_HOME, which trusts no project (KIN-426)
		req.CodexHome = filepath.Join(dir, CodexHomeDir)
	}
	c, err := a.Command(req, p)
	if err != nil {
		return app.AgentCommand{}, err
	}
	missed := false
	if req.CodexHome != "" && req.Resume != "" &&
		(g.Sessions == nil || !g.Sessions.SeedCodex(req.Project, req.Task, req.Resume, req.Confined, req.CodexHome)) {
		// KIN-455: the home gets only the session it resumes, one of the task's kept ones. None (another runner's, one
		// kept before this runner had a store for it): Codex would end at once, so a fresh session runs from the
		// context the prompt holds.
		req.Resume, missed = "", true
		if err := writePrompt(req.PromptFile, prompt+app.ChatFreshNote); err != nil {
			return app.AgentCommand{}, err
		}
		if c, err = a.Command(req, p); err != nil {
			return app.AgentCommand{}, err
		}
	}
	if err := makeThoughtsPipe(dir); err != nil {
		return app.AgentCommand{}, err
	}
	cmd := app.AgentCommand{Path: c.Path, Args: c.Args, Env: c.Env, Dir: c.Dir, PromptFile: req.PromptFile,
		Timeout: req.Timeout, Unpack: req.Unpack, Collect: req.Outputs, RuleFiles: c.RuleFiles, Settings: c.Settings, ResumeMissed: missed}
	if req.Agent == domain.AgentClaude && p != domain.PermissionsBypass && req.GitDir != "" { // KIN-488, gitpin.go
		pinned := false
		if cmd.Env, pinned, err = pinGit(dir, req.Workdir, req.GitDir, cmd.Env); err != nil {
			return app.AgentCommand{}, err
		}
		if !pinned { // no git on the PATH to pin: the whole environment is isolated, as without a git directory (KIN-494)
			cmd.Env = append(append([]string{}, cmd.Env...), isolatedGitEnv()...)
		} else if !g.GitCredentials.Operator { // a tool's git: the operator's credentials only in scope (KIN-495)
			if cmd.Env, err = scopeGitCredentials(dir, g.GitCredentials, req.GitRepositories, cmd.Env); err != nil {
				return app.AgentCommand{}, err
			}
		}
	}
	if env := req.Identity.Env(); env != nil { // KIN-438: the agent's commits are by the attempt's commit identity
		cmd.Env = append(append([]string{}, cmd.Env...), env...)
	}
	if req.Outputs != "" { // the outbox (KIN-132): named to the CLI, collected by agent-exec after it
		if err := os.Mkdir(req.Outputs, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return app.AgentCommand{}, fmt.Errorf("creating the outbox: %w", err)
		}
		cmd.Env = append(append([]string{}, cmd.Env...), domain.OutputsEnv+"="+req.Outputs,
			domain.TrackerActionsEnv+"="+filepath.Join(req.Outputs, domain.TrackerActionsFile),   // KIN-478
			domain.DecisionRequestEnv+"="+filepath.Join(req.Outputs, domain.DecisionRequestFile)) // KIN-480
	}
	if req.TestCommand != "" {
		// The test command goes to a file in the attempt's state directory, outside the worktree (KIN-35).
		cmd.TestsFile, cmd.TestsTimeout = filepath.Join(dir, TestsCommandFile), req.TestsTimeout
		if err := writePrompt(cmd.TestsFile, req.TestCommand); err != nil {
			return app.AgentCommand{}, fmt.Errorf("writing the test command: %w", err)
		}
	}
	return cmd, nil
}

// copyRepoRules copies the repository's memory and rules (unless another added directory has a CLAUDE.md of its own,
// which ClaudeMemoryEnv would load too), its skills and — except in read-only, where the Task tool is denied and no
// subagent runs — its agents into the attempt's state directory dir.
func copyRepoRules(dir string, req *domain.AgentRequest, p domain.Permissions) error {
	req.MemoryDir, req.SkillsPlugin, req.Copied = "", "", nil
	if !otherMemory(*req) {
		mem := filepath.Join(dir, MemoryDirName)
		ok, files, err := BuildMemoryDir(req.Workdir, mem)
		if err != nil {
			return err
		}
		req.Copied = append(req.Copied, files...)
		if ok {
			req.MemoryDir = mem
		}
	}
	plugin := filepath.Join(dir, SkillsPluginDir)
	ok, files, err := BuildSkillsPlugin(req.Workdir, plugin,
		PluginOptions{Agents: p != domain.PermissionsReadOnly})
	if err != nil {
		return err
	}
	req.Copied = append(req.Copied, files...)
	if ok {
		req.SkillsPlugin = plugin
	}
	return nil
}

// Secrets are the CLI login values the runner passes to its CLIs (the stored tokens): masked in attempt output, also
// while a CLI is not installed (an attempt started before may still run).
func (g *Agents) Secrets() []string {
	var out []string
	for _, a := range g.Adapters {
		if _, s, err := a.Dialect.LoginEnv(a.Config.Home); err == nil {
			out = append(out, s...)
		}
		if p, err := a.HostProxy(); err == nil {
			out = append(out, p.secrets()...)
		}
	}
	return out
}

func writePrompt(name, prompt string) error {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW, 0o600) //nolint:gosec // the attempt's own file
	if err != nil {
		return fmt.Errorf("writing the prompt: %w", err)
	}
	if _, err := io.WriteString(f, prompt); err != nil {
		_ = f.Close()
		return fmt.Errorf("writing the prompt: %w", err)
	}
	return f.Close()
}

// Follow starts reading the output files of the attempt's CLI in dir from their start: every line is parsed into
// the run's transcript; events, raw output and offsets beyond h.From go to h.
func (g *Agents) Follow(agent, dir string, h app.AgentFollow) (app.AgentFollower, error) {
	d, err := DialectFor(agent)
	if err != nil {
		return nil, err
	}
	poll, save := g.Poll, g.Save
	if poll <= 0 {
		poll = DefaultPoll
	}
	if save <= 0 {
		save = DefaultSave
	}
	maxLine := DefaultMaxLine
	if a := g.Adapters[agent]; a != nil && a.Config.MaxLine > 0 {
		maxLine = a.Config.MaxLine
	}
	f := &follower{dir: dir, h: h, parser: d.Parser(), maxLine: maxLine, poll: poll, save: save,
		stop: make(chan struct{}), done: make(chan struct{})}
	if h.Stdout != nil { // an attempt an older agent-exec started still has the thinking in its file
		f.raw = &splitter{next: h.Stdout, max: DefaultMaxLine}
	}
	if g.Usage != nil {
		f.usage, f.observe = UsageExtractor(agent), g.Usage
	}
	f.thoughts.dir, f.thoughts.fd = dir, -1
	f.out.from, f.errs.from = h.From.Stdout, h.From.Stderr
	go f.run()
	return f, nil
}

// tracked is one output file being read.
type tracked struct {
	file *os.File
	pos  int64 // bytes read
	from int64 // bytes reported before (a restart): not sent again
}

type follower struct {
	dir     string
	h       app.AgentFollow
	parser  Parser
	usage   UsageExtract          // the CLI's limit windows (KIN-141); nil: not observed
	observe func(limits.Snapshot) // where they go
	maxLine int
	poll    time.Duration
	save    time.Duration

	thoughts  thoughtsIn
	raw       *splitter // the raw output on its way to h.Stdout, without thinking
	out, errs tracked
	line      []byte
	skipping  bool
	tr        domain.Transcript
	tail      tailBuffer
	saved     domain.OutputOffsets
	lastSave  time.Time

	stopOnce sync.Once
	stop     chan struct{}
	done     chan struct{}
}

func (f *follower) run() {
	defer close(f.done)
	defer f.closeFiles()
	t := time.NewTicker(f.poll)
	defer t.Stop()
	for {
		f.readAll()
		f.progress(false)
		select {
		case <-f.stop:
			f.readAll() // the process ended: what it wrote is complete
			f.flushLine()
			if f.raw != nil {
				_ = f.raw.flush()
			}
			f.progress(true)
			return
		case <-t.C:
		}
	}
}

func (f *follower) closeFiles() {
	for _, t := range []*tracked{&f.out, &f.errs} {
		if t.file != nil {
			_ = t.file.Close()
		}
	}
	f.thoughts.close()
}

func (f *follower) readAll() {
	if f.h.OnThought != nil {
		f.thoughts.read(f.h.OnThought)
	}
	var raw io.Writer
	if f.raw != nil {
		raw = f.raw
	}
	f.read(&f.out, StdoutFile, raw, f.lines)
	f.read(&f.errs, StderrFile, f.h.Stderr, func(b []byte, _ int64) { _, _ = f.tail.Write(b) })
}

// read passes what was appended to the file since the last read to consume (all of it, for the transcript) and the
// part beyond t.from to raw.
func (f *follower) read(t *tracked, name string, raw io.Writer, consume func([]byte, int64)) {
	if t.file == nil {
		fh, err := os.OpenFile(filepath.Join(f.dir, name), os.O_RDONLY|syscall.O_NOFOLLOW, 0) //nolint:gosec // the attempt's own file
		if err != nil {
			return // not written yet
		}
		t.file = fh
	}
	buf := make([]byte, 32<<10)
	for {
		n, err := t.file.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			start := t.pos
			t.pos += int64(n)
			consume(chunk, start)
			if raw != nil && t.pos > t.from {
				skip := max(t.from-start, 0)
				_, _ = raw.Write(chunk[skip:])
			}
		}
		if err != nil || n == 0 { // EOF: the rest comes with the next poll
			return
		}
	}
}

// lines splits stdout into lines (start is the chunk's offset) and parses each complete one; events of a line that
// ends beyond the reported offset are sent.
func (f *follower) lines(chunk []byte, start int64) {
	for len(chunk) > 0 {
		i := indexNL(chunk)
		part := chunk
		if i >= 0 {
			part = chunk[:i+1]
		}
		chunk = chunk[len(part):]
		start += int64(len(part))
		if !f.skipping {
			if len(f.line)+len(part) > f.maxLine {
				f.skipping, f.line = true, f.line[:0]
			} else {
				f.line = append(f.line, part...)
			}
		}
		if i >= 0 {
			if !f.skipping && len(f.line) > 0 {
				f.parse(f.line, start > f.out.from)
			}
			f.line, f.skipping = f.line[:0], false
		}
	}
}

func indexNL(b []byte) int {
	for i, c := range b {
		if c == '\n' {
			return i
		}
	}
	return -1
}

// flushLine parses a last line without a newline.
func (f *follower) flushLine() {
	if !f.skipping && len(f.line) > 0 {
		f.parse(f.line, f.out.pos > f.out.from)
	}
	f.line, f.skipping = f.line[:0], false
}

func (f *follower) parse(line []byte, send bool) {
	for _, e := range f.parser.Parse(line) {
		f.tr.Apply(e)
		if f.h.Observe != nil { // every event, a re-read one too (KIN-418: the token budget counts them all)
			f.h.Observe(e)
		}
		if send && f.h.OnEvent != nil {
			f.h.OnEvent(e)
		}
	}
	if send && f.usage != nil { // a line re-read after a restart was observed before
		if s, ok := f.usage(line, time.Now(), limits.SourceStream); ok {
			f.observe(s)
		}
	}
}

// progress reports the offsets reached (now and then, and at the end).
func (f *follower) progress(final bool) {
	o := domain.OutputOffsets{Stdout: max(f.out.pos, f.out.from), Stderr: max(f.errs.pos, f.errs.from)}
	if f.h.Progress == nil || o == f.saved || (!final && time.Since(f.lastSave) < f.save) {
		return
	}
	f.saved, f.lastSave = o, time.Now()
	f.h.Progress(o)
}

// Finish reads the rest of the output and returns the run's result: how the CLI ended comes from agent-exec's
// record when it left one (exit is then only the attempt process's), the cancel reason from the executor.
func (f *follower) Finish(exit domain.Exit, cancelled string) domain.AgentResult {
	f.stopOnce.Do(func() { close(f.stop) })
	<-f.done
	end := domain.End{Exit: exit, StderrTail: f.tail.String(), Cancelled: cancelled}
	if e, ok := ReadEnd(f.dir); ok {
		end.Exit, end.TimedOut = domain.Exit{Code: e.Code, Signaled: e.Signaled}, e.TimedOut
	}
	res := f.tr.Result(end)
	if res.Failure == nil {
		res.Tests = readTestsRun(f.dir)
	}
	return res
}

// readTestsRun is the attempt's test run: nil without a test command; a run that left no result (agent-exec was
// killed) is a failed one.
func readTestsRun(dir string) *domain.TestsRun {
	cmd, err := os.ReadFile(filepath.Join(dir, TestsCommandFile)) //nolint:gosec // the attempt's own file
	if err != nil {
		return nil
	}
	t := &domain.TestsRun{Command: string(cmd), Code: -1, Output: "the test run did not finish"}
	if end, out, ok := ReadTests(dir, MaxTestsTail); ok {
		t.Code, t.TimedOut, t.DurationMS, t.Output = end.Code, end.TimedOut, end.DurationMS, out
	}
	return t
}

// MaxTestsTail is how much of the test output's end is reported (protocol.MaxTestOutput).
const MaxTestsTail = 4 << 10

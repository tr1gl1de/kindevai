package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	terminalapp "github.com/tr1gl1de/kindevai/internal/runners/terminal/app"
)

// The demo terminal (KIN-183): in demo mode the runner terminal of the first seeded online runner (build-01) is
// answered by a simulated shell inside the Control Plane, so a presenter can show the KIN-139 terminal without a
// runner. It is a line editor with a few canned commands: it starts no process, reads no file and touches nothing on
// this or any machine. Outside demo mode it is never attached (startDemoTerminal with no marker is a no-op), and it
// goes through the broker like a real runner link, so the Owner-only, step-up and audit rules stay in force.

// demoTerminalConnection is the demo link's connection ID (a real one is a runner.authorized session ID).
const demoTerminalConnection = "demo-terminal"

// startDemoTerminal attaches the simulated shell for the demo's first online runner until ctx ends; the returned stop
// waits. A no-op outside demo mode.
func startDemoTerminal(ctx context.Context, demo *demoInfo, b *terminalapp.Broker) (stop func()) {
	if demo == nil || b == nil || len(demo.OnlineRunners) == 0 {
		return func() {}
	}
	host := "runner"
	if hosts := demoOnlineHosts(); len(hosts) > 0 {
		host = hosts[0].Host
	}
	sh := &demoShell{b: b, host: host, sessions: map[string]*demoShellSession{}}
	sh.link = terminalapp.Link{RunnerID: demo.OnlineRunners[0], Connection: demoTerminalConnection, Send: sh.send}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { b.Attach(ctx, sh.link) })
	b.SetTerminal(sh.link.RunnerID, demoTerminalConnection, true)
	return func() { cancel(); wg.Wait() }
}

// demoShell answers the broker's terminal messages for the demo link.
type demoShell struct {
	b        *terminalapp.Broker
	link     terminalapp.Link
	host     string
	mu       sync.Mutex
	sessions map[string]*demoShellSession
}

type demoShellSession struct {
	mu     sync.Mutex
	id     string
	offset int64
	line   []byte
	esc    int // 0 none, 1 after ESC, 2 inside a CSI sequence
	done   bool
}

// maxDemoLine bounds the line being typed.
const maxDemoLine = 256

func (sh *demoShell) send(_ context.Context, typ string, payload any) error {
	switch typ {
	case protocol.TypeTerminalOpen:
		o, ok := payload.(protocol.TerminalOpen)
		if !ok {
			return fmt.Errorf("demo terminal: %s payload %T", typ, payload)
		}
		s := &demoShellSession{id: o.Session}
		sh.mu.Lock()
		sh.sessions[o.Session] = s
		sh.mu.Unlock()
		s.mu.Lock()
		defer s.mu.Unlock()
		sh.write(s, "Kindevai demo terminal on "+sh.host+": a simulated shell.\r\n"+
			"Nothing runs on this or any machine. Type help for the commands it knows.\r\n\r\n"+sh.prompt())
	case protocol.TypeTerminalInput:
		in, ok := payload.(protocol.TerminalInput)
		if !ok {
			return fmt.Errorf("demo terminal: %s payload %T", typ, payload)
		}
		if s := sh.session(in.Session); s != nil {
			sh.input(s, in.Data)
		}
	case protocol.TypeTerminalClose:
		if c, ok := payload.(protocol.TerminalClose); ok {
			sh.mu.Lock()
			delete(sh.sessions, c.Session)
			sh.mu.Unlock()
		}
	}
	return nil // resize and ack need nothing
}

func (sh *demoShell) session(id string) *demoShellSession {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	return sh.sessions[id]
}

func (sh *demoShell) prompt() string { return "kindevai@" + sh.host + ":~$ " }

// write sends output in chunks; s.mu is held.
func (sh *demoShell) write(s *demoShellSession, text string) {
	data := []byte(text)
	for len(data) > 0 && !s.done {
		n := min(len(data), protocol.TerminalChunk)
		sh.b.HandleOutput(sh.link, protocol.TerminalOutput{Session: s.id, Offset: s.offset, Data: data[:n]})
		s.offset += int64(n)
		data = data[n:]
	}
}

// input edits the line: Enter runs it, Backspace deletes, Ctrl-C drops it, Ctrl-D on an empty line exits; escape
// sequences (arrow keys) are ignored.
func (sh *demoShell) input(s *demoShellSession, data []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out strings.Builder
	for _, c := range data {
		if s.done {
			return
		}
		switch {
		case s.esc == 1:
			s.esc = 0
			if c == '[' {
				s.esc = 2
			}
		case s.esc == 2:
			if c >= 0x40 && c <= 0x7e {
				s.esc = 0
			}
		case c == 0x1b:
			s.esc = 1
		case c == '\r' || c == '\n':
			cmd := strings.TrimSpace(string(s.line))
			s.line = s.line[:0]
			out.WriteString("\r\n")
			if cmd == "exit" || cmd == "logout" {
				sh.write(s, out.String()+"logout\r\n")
				sh.exit(s)
				return
			}
			out.WriteString(sh.run(cmd))
			out.WriteString(sh.prompt())
		case c == 0x7f || c == 0x08:
			if len(s.line) > 0 {
				s.line = s.line[:len(s.line)-1]
				out.WriteString("\b \b")
			}
		case c == 0x03:
			s.line = s.line[:0]
			out.WriteString("^C\r\n" + sh.prompt())
		case c == 0x04 && len(s.line) == 0:
			sh.write(s, out.String()+"logout\r\n")
			sh.exit(s)
			return
		case c >= 0x20 && c < 0x7f && len(s.line) < maxDemoLine:
			s.line = append(s.line, c)
			out.WriteByte(c)
		}
	}
	sh.write(s, out.String())
}

// exit ends the session as a shell that exited 0; s.mu is held.
func (sh *demoShell) exit(s *demoShellSession) {
	s.done = true
	sh.mu.Lock()
	delete(sh.sessions, s.id)
	sh.mu.Unlock()
	sh.b.HandleExit(sh.link, protocol.TerminalExit{Session: s.id, Reason: protocol.TerminalExited, Code: 0})
}

// run answers one command line with canned output (CRLF line ends).
func (sh *demoShell) run(cmd string) string {
	lines := func(ls ...string) string { return strings.Join(ls, "\r\n") + "\r\n" }
	switch cmd {
	case "":
		return ""
	case "help":
		return lines("Commands in the demo terminal: help, ls, pwd, whoami, hostname, date, uptime, df -h,",
			"git status, git log, ai-runner status, colors, clear, exit.")
	case "ls":
		return lines("events  repos  sessions  workspaces")
	case "ls repos":
		var names []string
		for _, p := range demoProjects {
			for _, r := range p.Repos {
				names = append(names, r.Owner+"__"+r.Name+".git")
			}
		}
		return lines(strings.Join(names, "  "))
	case "pwd":
		return lines("/var/lib/kindevai-runner")
	case "whoami":
		return lines("kindevai")
	case "hostname":
		return lines(sh.host)
	case "date":
		return lines(time.Now().UTC().Format("Mon Jan  2 15:04:05 UTC 2006"))
	case "uptime":
		return lines(time.Now().UTC().Format("15:04:05") + " up 12 days,  3:41,  1 user,  load average: 0.42, 0.37, 0.31")
	case "df -h", "df":
		return lines("Filesystem      Size  Used Avail Use% Mounted on", "/dev/nvme0n1p2  512G  171G  341G  33% /")
	case "git status":
		return lines("On branch dev", "Your branch is up to date with 'origin/dev'.", "", "nothing to commit, working tree clean")
	case "git log", "git log --oneline":
		return lines("4f2c1ab (HEAD -> dev, origin/dev) Merge pull request: Add Apple Pay merchant validation",
			"9d03e7c Settle payouts in the merchant's currency", "71be5a0 Save cards for returning customers")
	case "ai-runner status":
		return lines("runner "+sh.host+": connected to the control plane", "terminal: allowed (--allow-terminal)",
			"steps: 1 running, max parallel 2")
	case "colors":
		// 24-bit (truecolor) SGR, as modern CLIs and prompts print it; the visual suite checks it renders (KIN-205).
		return lines("24-bit colour: \x1b[38;2;255;121;0mforeground #ff7900\x1b[0m  " +
			"\x1b[48;2;46;91;255m\x1b[38;2;255;255;255m background #2e5bff \x1b[0m")
	case "clear":
		return "\x1b[2J\x1b[H"
	}
	name, _, _ := strings.Cut(cmd, " ")
	return lines(name + ": not available in the demo terminal (a simulated shell: nothing runs here)")
}

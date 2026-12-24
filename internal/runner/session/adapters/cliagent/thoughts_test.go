//go:build unix

package cliagent

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/thoughts"
	"github.com/tr1gl1de/kindevai/internal/runner/session/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

const thoughtMarker = "MARK-5e1c"

// heard collects an attempt's thinking.
type heard struct {
	mu     sync.Mutex
	text   strings.Builder
	hidden bool
}

func (h *heard) add(p thoughts.Piece) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.text.WriteString(p.Text)
	h.hidden = h.hidden || p.Hidden
}

func (h *heard) String() string { h.mu.Lock(); defer h.mu.Unlock(); return h.text.String() }

// noFileHolds fails when a regular file under dir holds s.
func noFileHolds(t *testing.T, dir, s string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		b, err := os.ReadFile(p)
		if bytes.Contains(b, []byte(s)) {
			t.Errorf("%s holds the CLI's thinking", p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// AC 2: the thinking reaches the runner, and no file of the attempt, the raw output or an event.
func TestThinkingReachesTheRunnerAndNoFile(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ agent, file string }{
		{domain.AgentClaude, "claude/thinking.jsonl"}, {domain.AgentCodex, "codex/thinking.jsonl"},
	} {
		t.Run(c.agent, func(t *testing.T) {
			t.Parallel()
			f, state := newFixture(t), t.TempDir()
			if err := makeThoughtsPipe(state); err != nil {
				t.Fatal(err)
			}
			got, raw, events := &heard{}, &lockedBuf{}, &lockedBuf{}
			g := &Agents{Poll: 2 * time.Millisecond}
			fl, err := g.Follow(c.agent, state, app.AgentFollow{Stdout: raw, Stderr: raw, OnThought: got.add,
				OnEvent: func(e domain.AgentEvent) { _, _ = fmt.Fprintf(events, "%+v", e) }})
			if err != nil {
				t.Fatal(err)
			}
			// Both ends of the pipe open when they can: wait for the runner's, then start the CLI.
			waitPipeReader(t, state)
			cmd := runExec(t, f, state, time.Minute, stream(c.file))
			_ = cmd.Wait()
			res := fl.Finish(domain.Exit{}, "")
			if res.Failure != nil || res.Text != "Done." {
				t.Fatalf("result %+v", res)
			}
			if !strings.Contains(got.String(), thoughtMarker) {
				t.Fatalf("the runner heard %q", got.String())
			}
			if strings.Contains(raw.String(), thoughtMarker) || strings.Contains(events.String(), thoughtMarker) {
				t.Fatal("the thinking is in the attempt's output")
			}
			noFileHolds(t, state, thoughtMarker)
		})
	}
}

func waitPipeReader(t *testing.T, state string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if fd := openPipe(state, syscall.O_WRONLY); fd >= 0 {
			_ = syscall.Close(fd)
			return
		}
	}
	t.Fatal("the runner did not open the pipe")
}

// A CLI that thinks very fast while nobody reads is neither held up nor kept: its output file stays small and its
// result arrives.
func TestFastThinkingNobodyReadsIsDropped(t *testing.T) {
	t.Parallel()
	f, state := newFixture(t), t.TempDir()
	if err := makeThoughtsPipe(state); err != nil {
		t.Fatal(err)
	}
	fd := openPipe(state, syscall.O_RDONLY) // a reader that never reads: the pipe fills up
	if fd < 0 {
		t.Fatal("no pipe")
	}
	t.Cleanup(func() { _ = syscall.Close(fd) })
	src := filepath.Join(t.TempDir(), "fast.jsonl")
	delta := `{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"` +
		strings.Repeat(thoughtMarker+" ", 20) + `"}},"parent_tool_use_id":null}` + "\n"
	end := `{"type":"result","subtype":"success","is_error":false,"result":"Done.","session_id":"s"}` + "\n"
	if err := os.WriteFile(src, []byte(strings.Repeat(delta, 40_000)+end), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := runExecWith(t, f, state, time.Minute, []string{"--grace", "30s"}, "FAKE_STREAM="+src) // a loaded machine reads the rest slowly
	if err := cmd.Wait(); err == nil {                                                           // agent-exec ends its own group
		t.Fatal("agent-exec ended unexpectedly")
	}
	out, err := os.ReadFile(filepath.Join(state, StdoutFile))
	if err != nil || string(out) != end {
		t.Fatalf("output file: %d bytes, %v", len(out), err)
	}
	if e, ok := ReadEnd(state); !ok || e.Code != 0 || e.TimedOut {
		t.Fatalf("end %+v %v", e, ok)
	}
}

func TestPipeFramesSurviveAFullPipe(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := makeThoughtsPipe(dir); err != nil {
		t.Fatal(err)
	}
	in := &thoughtsIn{dir: dir, fd: -1}
	in.read(func(thoughts.Piece) { t.Error("an empty pipe gave a piece") })
	out := newThoughtsOut(dir)
	t.Cleanup(func() { in.close(); out.close() })
	long := strings.Repeat("я", 5000)
	out.send([]thoughts.Piece{{Text: long, Start: true}, {Hidden: true}})
	got := &heard{}
	in.read(got.add)
	if got.String() != long || !got.hidden {
		t.Fatalf("heard %d bytes of %d, hidden %v", len(got.String()), len(long), got.hidden)
	}
	for range 200 {
		out.send([]thoughts.Piece{{Text: strings.Repeat("a", maxPiece)}})
	}
	n := 0
	check := func(p thoughts.Piece) {
		n++
		if p.Text != strings.Repeat("a", maxPiece) && p.Text != "end" {
			t.Fatalf("a broken frame of %d bytes", len(p.Text))
		}
	}
	in.read(check)
	out.send([]thoughts.Piece{{Text: "end"}})
	in.read(check)
	if n < 10 || n > 100 {
		t.Fatalf("%d frames of 200 in a pipe of 64 KiB", n)
	}
}

func TestLongLineIsLeftOut(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	s := &splitter{next: &out, max: 100}
	for _, p := range []string{"short\n", strings.Repeat("x", 70), strings.Repeat("y", 70) + "\nnext", " line"} {
		if _, err := s.Write([]byte(p)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.flush(); err != nil {
		t.Fatal(err)
	}
	if want := "short\n[agent-exec: a line longer than 100 bytes was left out]\nnext line"; out.String() != want {
		t.Fatalf("got %q", out.String())
	}
}

// AC 1: asking for the thinking adds the summary and nothing about the model, its effort or its budget; Codex needs no
// argument, its own setting decides.
func TestShowThinkingArgs(t *testing.T) {
	t.Parallel()
	for _, p := range []domain.Permissions{domain.PermissionsSafe, domain.PermissionsReadOnly, domain.PermissionsBypass} {
		r := domain.AgentRequest{Agent: domain.AgentClaude, Model: "opus"}
		plain := Claude{}.Args(r, p)
		r.ShowThinking = true
		shown := Claude{}.Args(r, p)
		i := slices.Index(shown, "--settings")
		if i < 0 || !strings.Contains(shown[i+1], `"showThinkingSummaries":true`) || !slices.Contains(shown, "--include-partial-messages") {
			t.Fatalf("args %q", shown)
		}
		if strings.Contains(strings.Join(plain, " "), "hinking") || slices.Contains(plain, "--include-partial-messages") {
			t.Fatalf("args without it %q", plain)
		}
		if joined := strings.Join(shown, " "); strings.Contains(joined, "effort") || strings.Contains(joined, "--thinking") {
			t.Fatalf("args %q", shown)
		}
		if got, want := (Codex{}).Args(r, p), (Codex{}).Args(domain.AgentRequest{Model: "opus"}, p); !slices.Equal(got, want) {
			t.Fatalf("codex args %q, want %q", got, want)
		}
	}
}

// failOnce fails its first write.
type failOnce struct {
	bytes.Buffer
	failed bool
}

func (w *failOnce) Write(p []byte) (int, error) {
	if !w.failed {
		w.failed = true
		return 0, errors.New("spool error")
	}
	return w.Buffer.Write(p)
}

// KIN-635: a write that fails downstream loses only itself (the spool counts it): the chunk's other lines still go on.
func TestSplitterPassesTheRestOfAChunkAfterAFailedWrite(t *testing.T) {
	t.Parallel()
	out := &failOnce{}
	s := &splitter{next: out, max: 100}
	if _, err := s.Write([]byte("one\ntwo\nthree\n")); err == nil {
		t.Fatal("the error is not returned")
	}
	if got := out.String(); got != "two\nthree\n" {
		t.Fatalf("passed on %q", got)
	}
}

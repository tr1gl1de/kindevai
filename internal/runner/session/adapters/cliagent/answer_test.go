//go:build unix

package cliagent

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/thoughts"
	"github.com/tr1gl1de/kindevai/internal/runner/session/app"
	"github.com/tr1gl1de/kindevai/internal/runner/session/domain"
)

// streamed collects what the runner hears of a run: the answer while it is written, apart from the thinking.
type streamed struct {
	mu               sync.Mutex
	answer, thinking strings.Builder
}

func (s *streamed) add(p thoughts.Piece) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.Answer {
		s.answer.WriteString(p.Text)
		return
	}
	s.thinking.WriteString(p.Text)
}

// KIN-420 AC (e2e with a fake CLI): a chat turn's answer reaches the runner while Claude writes it, apart from the
// thinking; the pieces never reach a file, the raw output or an event — only the complete answer does — and the
// thinking's marker is nowhere stored.
func TestAnswerReachesTheRunnerWhileItIsWritten(t *testing.T) {
	t.Parallel()
	f, state := newFixture(t), t.TempDir()
	if err := makeThoughtsPipe(state); err != nil {
		t.Fatal(err)
	}
	got, raw, events := &streamed{}, &lockedBuf{}, &lockedBuf{}
	g := &Agents{Poll: 2 * time.Millisecond}
	fl, err := g.Follow(domain.AgentClaude, state, app.AgentFollow{Stdout: raw, Stderr: raw, OnThought: got.add,
		OnEvent: func(e domain.AgentEvent) { _, _ = fmt.Fprintf(events, "%+v", e) }})
	if err != nil {
		t.Fatal(err)
	}
	waitPipeReader(t, state)
	cmd := runExec(t, f, state, time.Minute, stream("claude/answer.jsonl"))
	_ = cmd.Wait()
	res := fl.Finish(domain.Exit{}, "")
	if res.Failure != nil || res.Text != "The table keeps history." {
		t.Fatalf("result %+v", res)
	}
	got.mu.Lock()
	answer, thinking := got.answer.String(), got.thinking.String()
	got.mu.Unlock()
	if answer != "The table keeps history." || !strings.Contains(thinking, thoughtMarker) || strings.Contains(thinking, "table") {
		t.Fatalf("the runner heard answer %q, thinking %q", answer, thinking)
	}
	if strings.Contains(raw.String(), "text_delta") || !strings.Contains(raw.String(), "keeps history") {
		t.Fatalf("raw output %s", raw.String())
	}
	if strings.Contains(raw.String(), thoughtMarker) || strings.Contains(events.String(), thoughtMarker) {
		t.Fatal("the thinking is in the attempt's output")
	}
	noFileHolds(t, state, thoughtMarker)
	noFileHolds(t, state, "text_delta")
}

// KIN-420: streaming a chat answer asks Claude for partial messages but not for the thinking's summary.
func TestStreamAnswerArgs(t *testing.T) {
	t.Parallel()
	r := domain.AgentRequest{Agent: domain.AgentClaude, StreamAnswer: true}
	args := Claude{}.Args(r, domain.PermissionsReadOnly)
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, "--include-partial-messages") || strings.Contains(joined, "showThinkingSummaries") {
		t.Fatalf("args %q", args)
	}
}

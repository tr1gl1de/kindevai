package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/protocol"
	"github.com/tr1gl1de/kindevai/internal/runners/app"
)

type keeper struct {
	got []protocol.Thinking
	err error
}

func (k *keeper) Add(_ context.Context, _ string, m protocol.Thinking) error {
	k.got = append(k.got, m)
	return k.err
}

// AC 3, 4: thinking needs its grant; what is malformed or refused is dropped without closing the link and without its
// content in the log.
func TestThoughtsMessages(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	k := &keeper{}
	ms := ThoughtsMessages(k, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if !slices.Contains(grants(ms), protocol.GrantThinking) || slices.Contains(grants(nil), protocol.GrantThinking) {
		t.Fatalf("grants %v", grants(ms))
	}
	send := func(body string) {
		t.Helper()
		if err := ms[protocol.TypeThinking](t.Context(), app.Session{RunnerID: "r1"},
			protocol.Envelope{Type: protocol.TypeThinking, Payload: json.RawMessage(body)}); err != nil {
			t.Fatalf("the link would close: %v", err)
		}
	}
	send(`{"step":"s","fence":1,"text":"SECRET-THOUGHT","newField":1}`)
	if len(k.got) != 1 || k.got[0].Text != "SECRET-THOUGHT" {
		t.Fatalf("got %+v", k.got)
	}
	k.err = errors.New("SECRET-THOUGHT")
	send(`{"step":"s","fence":1,"text":"SECRET-THOUGHT"}`)
	send(`{"step":"s","fence":0,"text":"SECRET-THOUGHT"}`)
	send(`{"step":"s","fence":1,"text":"SECRET-THOUGHT` + strings.Repeat("x", protocol.MaxThinkingText) + `"}`)
	send(`{"step":"s","fence":"SECRET-THOUGHT"}`)
	if len(k.got) != 2 || strings.Contains(logs.String(), "SECRET-THOUGHT") {
		t.Fatalf("got %d, logs %s", len(k.got), logs.String())
	}
}

type answers struct {
	got []protocol.Answer
	err error
}

func (a *answers) AddAnswer(_ context.Context, _ string, m protocol.Answer) error {
	a.got = append(a.got, m)
	return a.err
}

// KIN-420: answers have their own grant, granted only when they are handled; what is malformed or refused is dropped
// without closing the link and without its content in the log.
func TestAnswerMessages(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	k := &answers{}
	ms := AnswerMessages(k, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if g := grants(ms); !slices.Contains(g, protocol.GrantAnswer) || slices.Contains(g, protocol.GrantThinking) {
		t.Fatalf("grants %v", g)
	}
	if slices.Contains(grants(ThoughtsMessages(&keeper{}, nil)), protocol.GrantAnswer) {
		t.Fatal("thinking alone grants answers")
	}
	send := func(body string) {
		t.Helper()
		if err := ms[protocol.TypeAnswer](t.Context(), app.Session{RunnerID: "r1"},
			protocol.Envelope{Type: protocol.TypeAnswer, Payload: json.RawMessage(body)}); err != nil {
			t.Fatalf("the link would close: %v", err)
		}
	}
	send(`{"step":"chat-1","fence":1,"text":"SECRET-ANSWER"}`)
	if len(k.got) != 1 || k.got[0].Text != "SECRET-ANSWER" {
		t.Fatalf("got %+v", k.got)
	}
	k.err = errors.New("SECRET-ANSWER")
	send(`{"step":"chat-1","fence":1,"text":"SECRET-ANSWER"}`)
	send(`{"step":"chat-1","fence":0,"text":"SECRET-ANSWER"}`)
	send(`{"step":"chat-1","fence":1,"text":"SECRET-ANSWER` + strings.Repeat("x", protocol.MaxAnswerText) + `"}`)
	if len(k.got) != 2 || strings.Contains(logs.String(), "SECRET-ANSWER") {
		t.Fatalf("got %d, logs %s", len(k.got), logs.String())
	}
}

type replies struct{ got []string }

func (r *replies) AddAnswer(connection, runnerID, step string, fence int64, text string) error {
	r.got = append(r.got, fmt.Sprint(connection, " ", runnerID, " ", step, " ", fence, " ", text))
	if fence != 1 {
		return errors.New("stale")
	}
	return nil
}

// KIN-700: the answers of the orchestrator's runs go to their own keeper with the connection they came over, everything
// else to the next handler; a refused or malformed one is dropped without its text in the log.
func TestReplyMessagesTakesOnlyItsSteps(t *testing.T) {
	t.Parallel()
	var logs bytes.Buffer
	k, passed := &replies{}, 0
	h := ReplyMessages(func(step string) bool { return strings.HasPrefix(step, "orch-") }, k,
		func(context.Context, app.Session, protocol.Envelope) error { passed++; return nil },
		slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	for _, p := range []string{`{"step":"orch-1","fence":1,"text":"SECRET-ANSWER"}`, `{"step":"orch-1","fence":2,"text":"SECRET-ANSWER"}`,
		`{"step":"chat-1","fence":1,"text":"x"}`, `{"step":"orch-1","fence":0}`, `[`} {
		if err := h(t.Context(), app.Session{ID: "c1", RunnerID: "r1"}, protocol.Envelope{Payload: json.RawMessage(p)}); err != nil {
			t.Fatal(err)
		}
	}
	if fmt.Sprint(k.got) != "[c1 r1 orch-1 1 SECRET-ANSWER c1 r1 orch-1 2 SECRET-ANSWER]" || passed != 3 {
		t.Fatalf("kept %v, passed on %d", k.got, passed)
	}
	if strings.Contains(logs.String(), "SECRET-ANSWER") {
		t.Fatalf("logs %s", logs.String())
	}
}

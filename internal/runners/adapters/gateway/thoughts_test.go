package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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

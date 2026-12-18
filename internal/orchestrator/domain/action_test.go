package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/orchestrator/domain"
)

func TestParseActionAllowlist(t *testing.T) {
	t.Parallel()
	ok := map[string]string{
		"create":    `{"type":"create_task","title":"Add login"}`,
		"cancel":    `{"type":"cancel_task","taskId":"t1"}`,
		"interrupt": `{"type":"interrupt_task","taskId":"t1"}`,
		"revise":    `{"type":"revise_plan","taskId":"t1","steps":[{"key":"a"}]}`,
		"note":      `{"type":"note_task","taskId":"t1","text":"use sqlite"}`,
		"reorder":   `{"type":"reorder","taskIds":["a","b"]}`,
		"pause":     `{"type":"pause_task","taskId":"t1"}`,
		"resume":    `{"type":"resume_task","taskId":"t1"}`,
		"answer":    `{"type":"answer","taskId":"t1","text":"yes"}`,
	}
	for name, p := range ok {
		if _, err := domain.ParseAction([]byte(p)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	bad := map[string]string{
		"unknown type":      `{"type":"delete_project","taskId":"t1"}`,
		"empty type":        `{"taskId":"t1"}`,
		"not json":          `rm -rf /`,
		"array":             `[{"type":"cancel_task","taskId":"t1"}]`,
		"unknown field":     `{"type":"cancel_task","taskId":"t1","projectId":"other"}`,
		"permission field":  `{"type":"cancel_task","taskId":"t1","role":"owner"}`,
		"trailing":          `{"type":"cancel_task","taskId":"t1"}{"type":"cancel_task","taskId":"t2"}`,
		"cancel w/o id":     `{"type":"cancel_task"}`,
		"create w/o title":  `{"type":"create_task"}`,
		"revise w/o steps":  `{"type":"revise_plan","taskId":"t1"}`,
		"revise w/ text":    `{"type":"revise_plan","taskId":"t1","text":"x"}`,
		"revise empty":      `{"type":"revise_plan","taskId":"t1","steps":[]}`,
		"revise not array":  `{"type":"revise_plan","taskId":"t1","steps":{"a":1}}`,
		"revise too many":   `{"type":"revise_plan","taskId":"t1","steps":[` + strings.Repeat("{},", domain.MaxSteps) + `{}]}`,
		"note w/o text":     `{"type":"note_task","taskId":"t1"}`,
		"note w/ steps":     `{"type":"note_task","taskId":"t1","text":"x","steps":[{}]}`,
		"reorder dup":       `{"type":"reorder","taskIds":["a","a"]}`,
		"reorder empty":     `{"type":"reorder","taskIds":[]}`,
		"overlong title":    `{"type":"create_task","title":"` + strings.Repeat("x", domain.MaxTitleLen+1) + `"}`,
		"unused field":      `{"type":"cancel_task","taskId":"t1","text":"x"}`,
		"unused title":      `{"type":"answer","taskId":"t1","text":"x","title":"y"}`,
		"reorder w/ taskId": `{"type":"reorder","taskIds":["a"],"taskId":"a"}`,
		"create w/ taskId":  `{"type":"create_task","title":"x","taskId":"t1"}`,
		"case-folded key":   `{"type":"cancel_task","TaskID":"t1"}`,
		"duplicate key":     `{"type":"cancel_task","taskId":"t1","taskId":"t2"}`,
		"wrong field type":  `{"type":"cancel_task","taskId":5}`,
		"upper-case type":   `{"type":"CANCEL_TASK","taskId":"t1"}`,
		"oversized payload": `{"type":"answer","taskId":"t","text":"` + strings.Repeat("x", domain.MaxPayload) + `"}`,
	}
	for name, p := range bad {
		if _, err := domain.ParseAction([]byte(p)); !errors.Is(err, domain.ErrInvalidAction) {
			t.Errorf("%s: want ErrInvalidAction, got %v", name, err)
		}
	}
}

func TestPayloadHashIsStable(t *testing.T) {
	t.Parallel()
	if h := domain.PayloadHash([]byte("x")); len(h) != 64 || h != domain.PayloadHash([]byte("x")) || h == domain.PayloadHash([]byte("y")) {
		t.Fatalf("hash %q", h)
	}
}

func TestWhitespaceOnlyMessageIsRejected(t *testing.T) {
	t.Parallel()
	if _, err := domain.NewUserMessage("m", domain.Session{ID: "s", ProjectID: "p"}, "u", " \n\t ", time.Now()); !errors.Is(err, domain.ErrInvalidMessage) {
		t.Fatalf("got %v", err)
	}
}

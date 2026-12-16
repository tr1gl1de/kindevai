package domain

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata/")

// A setting's range as the web shows it: the bounds Validate accepts, its step and the default.
type limitRange struct {
	Min     int `json:"min"`
	Max     int `json:"max"`
	Step    int `json:"step"`
	Default int `json:"default"`
}

// bounds finds the lowest and highest value Validate accepts for one field (set by with), probing from lo to hi.
func bounds(t *testing.T, with func(DiscussionLimits, int) DiscussionLimits, lo, hi int) (int, int) {
	t.Helper()
	ok := func(n int) bool { return with(DefaultDiscussionLimits(), n).Validate() == nil }
	first, last, found := 0, 0, false
	for n := lo; n <= hi; n++ {
		if ok(n) {
			if !found {
				first, found = n, true
			}
			last = n
		}
	}
	if !found {
		t.Fatal("no value accepted")
	}
	return first, last
}

// KIN-408: the plan discussion limits' ranges are pinned by testdata/discussion_limits.golden.json, read by
// web/src/features/planDiscussion/limits.contract.test.ts: the sliders must offer exactly what Validate accepts. Change
// Validate or the defaults, the golden (go test -update) and web/src/features/planDiscussion/limits.ts together.
func TestDiscussionLimitsContract(t *testing.T) {
	t.Parallel()
	d := DefaultDiscussionLimits()
	r := map[string]limitRange{}
	put := func(key string, with func(DiscussionLimits, int) DiscussionLimits, def, hi int) {
		lo, top := bounds(t, with, 0, hi)
		r[key] = limitRange{Min: lo, Max: top, Step: 1, Default: def}
	}
	put("maxMessageChars", func(l DiscussionLimits, n int) DiscussionLimits { l.MaxMessageChars = n; return l }, d.MaxMessageChars, 20000)
	put("maxMessagesPerPlan", func(l DiscussionLimits, n int) DiscussionLimits { l.MaxMessagesPerPlan = n; return l }, d.MaxMessagesPerPlan, 5000)
	put("maxMessagesPerHour", func(l DiscussionLimits, n int) DiscussionLimits { l.MaxMessagesPerHour = n; return l }, d.MaxMessagesPerHour, 5000)
	// The web sets the timeout in whole minutes.
	put("answerTimeoutMin", func(l DiscussionLimits, n int) DiscussionLimits {
		l.AnswerTimeout = time.Duration(n) * time.Minute
		return l
	},
		int(d.AnswerTimeout/time.Minute), 600)
	// KIN-421: the task chat's per-answer cap (minutes, thousands of tokens) and queue timeout (minutes).
	put("chatAnswerTimeoutMin", func(l DiscussionLimits, n int) DiscussionLimits {
		l.ChatAnswerTimeout = time.Duration(n) * time.Minute
		return l
	}, int(d.ChatAnswerTimeout/time.Minute), 600)
	put("chatAnswerKTokens", func(l DiscussionLimits, n int) DiscussionLimits { l.ChatAnswerTokens = n * 1000; return l },
		d.ChatAnswerTokens/1000, 20000)
	put("chatQueueTimeoutMin", func(l DiscussionLimits, n int) DiscussionLimits {
		l.ChatQueueTimeout = time.Duration(n) * time.Minute
		return l
	}, int(d.ChatQueueTimeout/time.Minute), 20000)
	checkGolden(t, "discussion_limits.golden.json", r)
}

func checkGolden(t *testing.T, name string, v any) {
	t.Helper()
	got, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	path := filepath.Join("testdata", name)
	if *updateGolden {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s changed (go test -update), and the web ranges with it:\n%s", name, got)
	}
}

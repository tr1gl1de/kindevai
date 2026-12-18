package github_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// KIN-364: every 405 of a merge says why in a typed reason; each row is an answer of testdata/github-answers.json.
func TestMergeRefusalReasons(t *testing.T) {
	t.Parallel()
	n := 0
	for _, a := range contractAnswers(t) {
		if a.Reason == "" {
			continue
		}
		n++
		t.Run(a.Name, func(t *testing.T) {
			t.Parallel()
			_, c := contractClient(t, a)
			_, err := c.MergePullRequest(t.Context(), refToken(t), "acme", "api", 5, contractSHA, "dev")
			ref, ok := domain.MergeRefusalOf(err)
			if !ok || string(ref.Reason) != a.Reason {
				t.Fatalf("reason of %v = %+v, want %s", err, ref, a.Reason)
			}
			if ref.Message == "" {
				t.Errorf("the refusal lost GitHub's message")
			}
		})
	}
	if n < 6 {
		t.Fatalf("only %d refusal rows", n)
	}
}

func TestMergeRefusalMessageIsBounded(t *testing.T) {
	t.Parallel()
	got := domain.BoundMergeMessage("a\nb\x00" + repeat("x", 500))
	if len([]rune(got)) != 200 || got[:3] != "a b" {
		t.Fatalf("%q", got)
	}
}

func repeat(s string, n int) string {
	out := ""
	for range n {
		out += s
	}
	return out
}

// flaky answers 405 "Base branch was modified" for the first `refuse` merges, then merges.
func flaky(t *testing.T, refuse int32) (*github.Client, *atomic.Int32, *[]time.Duration) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) <= refuse {
			w.WriteHeader(http.StatusMethodNotAllowed)
			_, _ = w.Write([]byte(`{"message":"Base branch was modified. Review and try the merge again."}`))
			return
		}
		_, _ = w.Write([]byte(`{"sha":"m1","merged":true}`))
	}))
	t.Cleanup(srv.Close)
	var waits []time.Duration
	c := &github.Client{BaseURL: srv.URL, HTTP: srv.Client(), Sleep: func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	}}
	return c, &calls, &waits
}

func TestMergeRetriesOnBaseModified(t *testing.T) {
	t.Parallel()
	c, calls, waits := flaky(t, 2)
	sha, err := c.MergePullRequest(t.Context(), refToken(t), "acme", "api", 5, contractSHA, "dev")
	if err != nil || sha != "m1" || calls.Load() != 3 || len(*waits) != 2 {
		t.Fatalf("sha %q err %v calls %d waits %v", sha, err, calls.Load(), *waits)
	}
}

func TestMergeBaseModifiedGivesUpAfterN(t *testing.T) {
	t.Parallel()
	c, calls, _ := flaky(t, 100)
	_, err := c.MergePullRequest(t.Context(), refToken(t), "acme", "api", 5, contractSHA, "dev")
	ref, ok := domain.MergeRefusalOf(err)
	if !ok || ref.Reason != domain.MergeRefusedBaseModified || calls.Load() != 3 {
		t.Fatalf("err %v calls %d", err, calls.Load())
	}
}

func TestMergeOtherRefusalsAreNotRetried(t *testing.T) {
	t.Parallel()
	_, c := contractClient(t, contractAnswer{Method: "PUT", Path: "/repos/acme/api/pulls/5/merge", Status: 405,
		Body: []byte(`{"message":"Merge commits are not allowed on this repository."}`)})
	var waits int
	c.Sleep = func(context.Context, time.Duration) error { waits++; return nil }
	if _, err := c.MergePullRequest(t.Context(), refToken(t), "acme", "api", 5, contractSHA, "dev"); err == nil || waits != 0 {
		t.Fatalf("err %v waits %d", err, waits)
	}
}

func TestMergeRefusalMessageDropsFormatCharsAndMasksTokens(t *testing.T) {
	t.Parallel()
	got := domain.BoundMergeMessage("a\u202eb\u200bc\u0085d ghs_AbC123 Bearer xyz github_pat_11AA_zz")
	if got != "abcd [redacted] [redacted] [redacted]" {
		t.Fatalf("%q", got)
	}
}

func TestMergeCancelledWhileWaitingIsNotARefusal(t *testing.T) {
	t.Parallel()
	c, _, _ := flaky(t, 100)
	c.Sleep = func(ctx context.Context, _ time.Duration) error { return context.Canceled }
	_, err := c.MergePullRequest(t.Context(), refToken(t), "acme", "api", 5, contractSHA, "dev")
	if _, ok := domain.MergeRefusalOf(err); ok || err == nil {
		t.Fatalf("a cancelled wait looks like a refusal: %v", err)
	}
}

func TestMerge422IsAnUnknownRefusal(t *testing.T) {
	t.Parallel()
	_, c := contractClient(t, contractAnswer{Method: "PUT", Path: "/repos/acme/api/pulls/5/merge", Status: 422,
		Body: []byte(`{"message":"Validation Failed"}`)})
	_, err := c.MergePullRequest(t.Context(), refToken(t), "acme", "api", 5, contractSHA, "dev")
	ref, ok := domain.MergeRefusalOf(err)
	if !ok || ref.Reason != domain.MergeRefusedUnknown || ref.Message != "Validation Failed" || !errors.Is(err, domain.ErrNotMergeable) {
		t.Fatalf("%v %+v", err, ref)
	}
}

package github_test

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
	"github.com/tr1gl1de/kindevai/internal/platform/messaging"
)

// maxBody is the longest text GitHub takes for a pull request.
const maxBody = 65536

// KIN-347: every read works with answers of the size GitHub really sends.
func TestReadsAnswersOfRealSize(t *testing.T) {
	t.Parallel()
	const sha = "0123456789abcdef0123456789abcdef01234567"
	many := func(n int, item func(i int) any) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = item(i)
		}
		return out
	}
	commit := func(int) any {
		return map[string]any{"sha": sha, "author": realUser("dev"), "committer": realUser("dev"),
			"commit": map[string]any{"message": strings.Repeat("why it changed ", 200), "verification": map[string]any{"signature": strings.Repeat("s", 900)}}}
	}
	labels := many(60, func(i int) any {
		return map[string]any{"id": i, "name": fmt.Sprintf("label-of-a-runner-%02d", i), "type": "custom"}
	})
	runner := func(i int) any {
		return map[string]any{"id": i + 1, "name": fmt.Sprintf("runner-%02d", i), "os": "linux", "status": "online", "busy": false, "labels": labels}
	}
	permissions := map[string]string{}
	for i := range 60 {
		permissions[fmt.Sprintf("organization_permission_%02d", i)] = "write"
	}
	for name, c := range map[string]struct {
		answer  any
		atLeast int
		read    func(c *github.Client) error
	}{
		"installations": {
			answer: many(99, func(i int) any {
				return map[string]any{"id": i + 1, "account": realUser("acme"), "html_url": "https://github.com/x", "suspended_at": nil,
					"permissions": permissions, "events": []string{"push", "pull_request"}}
			}), atLeast: 300 << 10,
			read: func(c *github.Client) error {
				got, err := c.Installations(t.Context(), creds(t))
				return want(err, len(got) == 99 && got[98].ID == 99 && got[0].Permissions["organization_permission_07"] == "write")
			},
		},
		"runners": {
			answer: map[string]any{"total_count": 99, "runners": many(99, runner)}, atLeast: 300 << 10,
			read: func(c *github.Client) error {
				got, err := c.Runners(t.Context(), runnerTok, "acme", "api")
				return want(err, len(got) == 99 && len(got[98].Labels) == 60)
			},
		},
		"pull request": {
			answer: realPull(7, "acme", "api", "feature/x", "dev", sha, maxBody), atLeast: 130 << 10,
			read: func(c *github.Client) error {
				got, err := c.PullRequest(t.Context(), runnerTok, "acme", "api", 7)
				return want(err, got.Number == 7 && got.HeadSHA == sha && got.Base == "dev")
			},
		},
		"open pull requests": {
			answer: many(5, func(i int) any { return realPull(i+7, "acme", "api", "feature/x", "dev", sha, maxBody) }), atLeast: 600 << 10,
			read: func(c *github.Client) error {
				got, err := c.OpenPullRequest(t.Context(), runnerTok, "acme", "api", domain.PullRequestInput{Head: "feature/x", Base: "dev"})
				return want(err, got.Number == 7 && got.Reused)
			},
		},
		"check runs": {
			answer: map[string]any{"total_count": 100, "check_runs": many(100, func(i int) any {
				return map[string]any{"name": fmt.Sprintf("job %d", i), "status": "completed", "conclusion": "success", "app": realUser("ci"),
					"output": map[string]any{"title": "ok", "summary": strings.Repeat("s", 20<<10), "text": strings.Repeat("t", 60<<10)}}
			})}, atLeast: 7 << 20,
			read: func(c *github.Client) error {
				got, total, err := c.CheckRuns(t.Context(), runnerTok, "acme", "api", sha)
				return want(err, total == 100 && len(got) == 100 && len(got[99].Summary) == 20<<10)
			},
		},
		"repository": {
			answer: func() any {
				r := realRepo(5, "acme", "api", false)
				r["parent"], r["source"], r["template_repository"] = realRepo(6, "up", "api", false), realRepo(7, "up", "api", false), realRepo(8, "up", "t", false)
				return r
			}(), atLeast: 20 << 10,
			read: func(c *github.Client) error {
				got, err := c.RepositoryByID(t.Context(), runnerTok, 5)
				return want(err, got.FullName == "acme/api" && got.DefaultBranch == "dev")
			},
		},
		// "files" come with their patches, before or after the commits.
		"compare": {
			answer: map[string]any{"ahead_by": 99, "commits": many(99, commit), "files": many(300, func(int) any {
				return map[string]any{"filename": "src/a.ts", "patch": strings.Repeat("+ line\n", 2000)}
			})}, atLeast: 4 << 20,
			read: func(c *github.Client) error {
				got, err := c.Unreleased(t.Context(), runnerTok, "acme", "api", "dev")
				return want(err, got.Ahead == 99 && len(got.Commits) == 99 && got.Commits[98] == sha)
			},
		},
		"runner token": {
			answer: map[string]any{"token": "ART", "expires_at": "2026-11-24T13:00:00Z", "permissions": permissions,
				"repositories": []any{realRepo(1, "acme", "api", false)}}, atLeast: 5 << 10,
			read: func(c *github.Client) error {
				got, err := c.RegistrationToken(t.Context(), runnerTok, "acme", "api")
				return want(err, got.Token.Reveal() == "ART")
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			answer := mustJSON(c.answer)
			if len(answer) < c.atLeast {
				t.Fatalf("the fake answer is only %d bytes, want %d", len(answer), c.atLeast)
			}
			api, _, _ := runnerClient(t, func(w http.ResponseWriter, r *http.Request, _ string) {
				if r.Method == http.MethodPost {
					w.WriteHeader(http.StatusCreated)
				}
				if name == "compare" && !strings.Contains(r.URL.Path, "/compare/") {
					_, _ = io.WriteString(w, `{"default_branch":"main"}`)
					return
				}
				_, _ = io.WriteString(w, answer)
			})
			if err := c.read(api); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// KIN-347: an answer cut by our own limit says so; it is no outage of GitHub and no malformed answer, and the outbox does
// not ask again.
func TestAnswerOverOurLimitIsNamed(t *testing.T) {
	t.Parallel()
	c, s, _ := runnerClient(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
		_, _ = io.WriteString(w, `{"id":1,"name":"`+strings.Repeat("x", 5<<20)+`"}`)
	})
	_, err := c.RepositoryByID(t.Context(), runnerTok, 1)
	if !errors.Is(err, domain.ErrGitHubAnswerTooLarge) || errors.Is(err, domain.ErrGitHubUnavailable) || !messaging.IsPermanent(err) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "too_large: over 4096 KiB") || strings.Contains(err.Error(), "bad_response") || s.count() != 1 {
		t.Fatalf("err = %v after %d requests", err, s.count())
	}
}

// A broken connection in the middle of an answer is a network failure, worth a retry; a malformed answer stays one.
func TestBrokenAndMalformedAnswers(t *testing.T) {
	t.Parallel()
	c, _, _ := runnerClient(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
		w.Header().Set("Content-Length", "1000")
		_, _ = io.WriteString(w, `{"total_count":5,"runners":[{"id":1`)
	})
	if _, err := c.Runners(t.Context(), runnerTok, "acme", "api"); !errors.Is(err, domain.ErrGitHubUnavailable) || messaging.IsPermanent(err) {
		t.Fatalf("broken connection: %v", err)
	}
	for _, body := range []string{`{"total_count":5,"runners":[{"id":1`, `[]`, `{"runners":{}}`, `<html>`, ``} {
		c, _, _ := runnerClient(t, func(w http.ResponseWriter, _ *http.Request, _ string) { _, _ = io.WriteString(w, body) })
		if _, err := c.Runners(t.Context(), runnerTok, "acme", "api"); err == nil || !strings.Contains(err.Error(), "bad_response") ||
			errors.Is(err, domain.ErrGitHubAnswerTooLarge) {
			t.Fatalf("%q: %v", body, err)
		}
	}
}

// GitHub's explanation of a refusal is read whole even when a long list of errors comes before it.
func TestLongErrorAnswerIsStillClassified(t *testing.T) {
	t.Parallel()
	c, _, _ := runnerClient(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"errors":["`+strings.Repeat("e", 8<<10)+`"],"message":"Resource not accessible by integration"}`)
	})
	if _, err := c.RepositoryByID(t.Context(), runnerTok, 1); !errors.Is(err, domain.ErrGitHubPermissionMissing) {
		t.Fatalf("err = %v", err)
	}
}

// want is err, or a failure when the answer was read wrong.
func want(err error, ok bool) error {
	if err == nil && !ok {
		return errors.New("the answer was read wrong")
	}
	return err
}

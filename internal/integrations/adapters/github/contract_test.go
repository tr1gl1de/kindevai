package github_test

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// What GitHub really answers where a kind fake would say 200 (KIN-362). testdata/github-answers.json is the one table of
// these answers: this test plays each to the client, and web/e2e/support/firstRun.ts gives the same ones to the real
// binaries. "source" says how each is known. A new endpoint or a new surprise of GitHub's starts with a row there.

//go:embed testdata/github-answers.json
var contractJSON []byte

type contractAnswer struct {
	Name, Call, Method, Path, Location, Outcome, Source, Reason string
	Status                                                      int
	Headers                                                     map[string]string
	Body                                                        json.RawMessage
}

func contractAnswers(t *testing.T) []contractAnswer {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(contractJSON))
	dec.DisallowUnknownFields()
	var out []contractAnswer
	if err := dec.Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

const contractSHA = "41d25ebb57ceaafb8e250b1bc722e3b9b8b41d25"

// contractGitHub is a repository acme/api (id 4711, new name acme/shop-api when asked by its id) where everything works
// except the given answers.
type contractGitHub struct {
	answers []contractAnswer
	mu      sync.Mutex
	seen    []string // method, path and body of every request
	url     string
}

func (g *contractGitHub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	route := r.Method + " " + r.URL.Path
	g.mu.Lock()
	g.seen = append(g.seen, strings.TrimSpace(route+" "+string(b)))
	g.mu.Unlock()
	for _, a := range g.answers {
		if a.Method+" "+a.Path != route {
			continue
		}
		if a.Location != "" {
			w.Header().Set("Location", g.url+a.Location)
		}
		for k, v := range a.Headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(a.Status)
		_, _ = w.Write(a.Body)
		return
	}
	status, body := http.StatusOK, ""
	const repo = "/repos/acme/api"
	switch route {
	case "GET " + repo + "/installation", "GET /repositories/4711/installation":
		body = `{"id":77}`
	case "POST /app/installations/77/access_tokens":
		status, body = http.StatusCreated, `{"token":"ghs_contract","expires_at":"2100-01-01T00:00:00Z"}`
	case "GET " + repo:
		body = mustJSON(realRepo(4711, "acme", "api", false))
		body = strings.Replace(body, `"default_branch":"dev"`, `"default_branch":"main"`, 1)
	case "GET /repositories/4711":
		body = mustJSON(realRepo(4711, "acme", "shop-api", false))
	case "GET " + repo + "/branches/main", "GET " + repo + "/branches/dev":
		body = `{"protected":false}`
	case "GET " + repo + "/rules/branches/main", "GET " + repo + "/rules/branches/master", "GET " + repo + "/pulls":
		body = `[]`
	case "GET " + repo + "/git/ref/heads/main":
		body = `{"object":{"type":"commit","sha":"` + contractSHA + `"}}`
	case "POST " + repo + "/git/refs":
		status, body = http.StatusCreated, `{}`
	case "POST " + repo + "/pulls":
		status, body = http.StatusCreated, mustJSON(realPull(5, "acme", "api", "feature/x", "dev", contractSHA, 10))
	case "GET " + repo + "/pulls/5", "PATCH " + repo + "/pulls/5":
		body = mustJSON(realPull(5, "acme", "api", "feature/x", "dev", contractSHA, 10))
	case "PUT " + repo + "/pulls/5/merge":
		body = `{"sha":"` + contractSHA + `","merged":true}`
	case "GET " + repo + "/commits/dev/check-runs":
		body = `{"total_count":1,"check_runs":[{"name":"test","status":"completed","conclusion":"success"}]}`
	case "GET " + repo + "/contents/.github/workflows":
		body = `[]`
	case "GET " + repo + "/compare/main...dev":
		body = `{"ahead_by":0,"commits":[]}`
	case "GET " + repo + "/actions/runners":
		body = `{"total_count":0,"runners":[]}`
	case "POST " + repo + "/actions/runners/registration-token":
		status, body = http.StatusCreated, `{"token":"AAA","expires_at":"2100-01-01T00:00:00Z"}`
	case "DELETE " + repo + "/actions/runners/9":
		status = http.StatusNoContent
	case "PUT " + repo + "/actions/runners/9/labels":
		body = `{"labels":[]}`
	default:
		status, body = http.StatusNotFound, `{"message":"Not Found"}`
	}
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

func contractClient(t *testing.T, answers ...contractAnswer) (*contractGitHub, *github.Client) {
	t.Helper()
	g := &contractGitHub{answers: answers}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	g.url = srv.URL
	return g, &github.Client{BaseURL: srv.URL, HTTP: srv.Client(), Now: func() time.Time { return t0 },
		Sleep: func(context.Context, time.Duration) error { return nil }}
}

// outcomeOf names what an error means to the platform.
func outcomeOf(t *testing.T, err error) string {
	t.Helper()
	for name, is := range map[string]error{"renamed": domain.ErrGitHubRepositoryRenamed, "rate_limited": domain.ErrGitHubRateLimited,
		"permission_missing": domain.ErrGitHubPermissionMissing, "forbidden": domain.ErrGitHubForbidden, "head_moved": domain.ErrHeadMoved,
		"not_mergeable": domain.ErrNotMergeable, "unprocessable": domain.ErrGitHubUnprocessable} {
		if errors.Is(err, is) {
			return name
		}
	}
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, domain.ErrGitHubNotFound), errors.Is(err, domain.ErrNotFound):
		return "not_found"
	}
	return err.Error()
}

// contractCalls are the client's calls, as the platform makes them for acme/api.
func contractCall(t *testing.T, c *github.Client, call string) string {
	ctx, tok := t.Context(), refToken(t)
	var err error
	switch call {
	case "read":
		res := c.ReadRepository(ctx, creds(t), "acme", "api", "dev")
		if !res.OK {
			return res.Code
		}
		st, open := res.State.Protection()
		out := strings.TrimSpace("ok " + string(st) + " " + strings.Join(open, " "))
		if res.State.BranchMissing {
			out += ", dev missing"
		}
		return out
	case "createBranch":
		made := c.CreateBranch(ctx, tok, "acme", "api", "dev")
		if made.OK {
			return "ok"
		}
		return made.Code
	case "openPull":
		_, err = c.OpenPullRequest(ctx, tok, "acme", "api", domain.PullRequestInput{Base: "dev", Head: "feature/x", Title: "x"})
	case "section":
		err = c.SetPullRequestSection(ctx, tok, "acme", "api", 5, "text")
	case "pull":
		_, err = c.PullRequest(ctx, tok, "acme", "api", 5)
	case "merge":
		_, err = c.MergePullRequest(ctx, tok, "acme", "api", 5, contractSHA, "dev")
	case "checks":
		_, _, err = c.CheckRuns(ctx, tok, "acme", "api", "dev")
	case "workflows":
		_, err = c.HasWorkflows(ctx, tok, "acme", "api", "dev")
	case "unreleased":
		_, err = c.Unreleased(ctx, tok, "acme", "api", "dev")
	case "runners":
		_, err = c.Runners(ctx, tok, "acme", "api")
	case "registration":
		_, err = c.RegistrationToken(ctx, tok, "acme", "api")
	case "deleteRunner":
		err = c.DeleteRunner(ctx, tok, "acme", "api", 9)
	case "labels":
		_, err = c.SetRunnerLabels(ctx, tok, "acme", "api", 9, []string{"linux"})
	default:
		t.Fatalf("unknown call %q", call)
	}
	return outcomeOf(t, err)
}

func TestGitHubsRealAnswers(t *testing.T) {
	t.Parallel()
	names := map[string]bool{}
	for _, a := range contractAnswers(t) {
		if names[a.Name] || a.Source == "" {
			t.Errorf("%s: names are unique and every answer says how it is known", a.Name)
		}
		names[a.Name] = true
		t.Run(a.Name, func(t *testing.T) {
			t.Parallel()
			g, c := contractClient(t, a)
			if got := contractCall(t, c, a.Call); got != a.Outcome {
				t.Errorf("%s %s answers %d: %q, want %q", a.Method, a.Path, a.Status, got, a.Outcome)
			}
			g.mu.Lock()
			defer g.mu.Unlock()
			asked := func(prefix string) bool {
				return slices.ContainsFunc(g.seen, func(s string) bool { return strings.HasPrefix(s, prefix) })
			}
			if !asked(a.Method + " " + a.Path) {
				t.Errorf("the call never asked %s %s: %v", a.Method, a.Path, g.seen)
			}
			// main is asked for on its own account, and reading a moved repository looks its new name up by the id.
			own := []string{"/repos/acme/api/branches/main", "/repositories/4711/installation"}
			if a.Location != "" && asked(a.Method+" "+a.Location) && !slices.Contains(own, a.Location) {
				t.Errorf("followed the redirect to %s: %v", a.Location, g.seen)
			}
		})
	}
}

// Without any of these answers every call works: an outcome above is the answer's doing.
func TestGitHubsRealAnswersAgainstAHealthyRepository(t *testing.T) {
	t.Parallel()
	calls := map[string]bool{}
	for _, a := range contractAnswers(t) {
		calls[a.Call] = true
	}
	for call := range calls {
		_, c := contractClient(t)
		want := "ok"
		if call == "read" {
			want = "ok unprotected main"
		}
		if got := contractCall(t, c, call); got != want {
			t.Errorf("%s: %q, want %q", call, got, want)
		}
	}
}

// KIN-362: the protection of main is never told as master's, nor the other way round.
func TestARenamedBranchLendsNoProtection(t *testing.T) {
	t.Parallel()
	rules := func(branch, body string) contractAnswer {
		return contractAnswer{Method: "GET", Path: "/repos/acme/api/rules/branches/" + branch, Status: 200, Body: json.RawMessage(body)}
	}
	renamed := contractAnswer{Method: "GET", Path: "/repos/acme/api/branches/master", Status: 301, Location: "/repos/acme/api/branches/main"}
	_, c := contractClient(t, renamed, rules("main", `[]`), rules("master", `[{"type":"deletion"}]`))
	res := c.ReadRepository(t.Context(), creds(t), "acme", "api", "dev")
	want := []domain.BranchProtection{{Branch: "main", Exists: true}, {Branch: "master", Protected: true}}
	if !res.OK || res.State.RepositoryID != 4711 || !slices.Equal(res.State.Branches, want) {
		t.Fatalf("%+v, want %+v", res, want)
	}
	if st, open := res.State.Protection(); st != domain.ProtectionUnprotected || !slices.Equal(open, []string{"main"}) {
		t.Fatalf("%s %v", st, open)
	}
}

// KIN-362: the new name is read by the repository's id, with a token that may only read this repository's metadata; the
// state of the repository under the new name is not taken over.
func TestReadRepositoryTellsTheNewName(t *testing.T) {
	t.Parallel()
	moved := contractAnswer{Method: "GET", Path: "/repos/acme/api/installation", Status: 301, Location: "/repositories/4711/installation"}
	g, c := contractClient(t, moved)
	res := c.ReadRepository(t.Context(), creds(t), "acme", "api", "dev")
	if res.OK || res.Code != "renamed" || res.Detail != "acme/shop-api" || res.State.InstallationID != 0 {
		t.Fatalf("%+v", res)
	}
	want := []string{"GET /repos/acme/api/installation", "GET /repositories/4711/installation",
		`POST /app/installations/77/access_tokens {"permissions":{"metadata":"read"},"repository_ids":[4711]}`, "GET /repositories/4711"}
	if !slices.Equal(g.seen, want) {
		t.Fatalf("asked %v", g.seen)
	}

	gone := contractAnswer{Method: "GET", Path: "/repositories/4711/installation", Status: 404}
	_, c = contractClient(t, moved, gone)
	if res := c.ReadRepository(t.Context(), creds(t), "acme", "api", "dev"); res.Code != "renamed" || res.Detail != "" {
		t.Fatalf("moved where the App is not installed: %+v", res)
	}

	again := contractAnswer{Method: "GET", Path: "/repositories/4711/installation", Status: 301, Location: "/repositories/99/installation"}
	g, c = contractClient(t, moved, again)
	if res := c.ReadRepository(t.Context(), creds(t), "acme", "api", "dev"); res.OK || res.Code == "renamed" || len(g.seen) != 2 {
		t.Fatalf("a second hop: %+v %v", res, g.seen)
	}

	other := contractAnswer{Method: "GET", Path: "/repositories/4711", Status: 200, Body: json.RawMessage(mustJSON(realRepo(99, "acme", "other", false)))}
	_, c = contractClient(t, moved, other)
	if res := c.ReadRepository(t.Context(), creds(t), "acme", "api", "dev"); res.Code != "bad_response" || strings.Contains(res.Detail, "other") {
		t.Fatalf("a repository with another id: %+v", res)
	}
}

// KIN-362: only the two redirects GitHub is known for get a meaning; any other one stays an error, and nothing is sent to
// where it points.
func TestUnknownRedirects(t *testing.T) {
	t.Parallel()
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { t.Errorf("followed to another host: %s", r.URL) }))
	t.Cleanup(elsewhere.Close)
	for i, location := range []string{elsewhere.URL + "/repos/acme/api/branches/main", elsewhere.URL + "/repositories/4711/branches/master", "",
		"/repos/acme/other/branches/main", "/repos/acme/api/branches/master", "/repos/acme/api", "/repositories/0/branches/master",
		"/repositories/99999999999999999999", "/repositories/4711x", "https://user@api.github.com/repositories/4711"} {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/repos/acme/api/branches/master" {
					w.Header().Set("Location", location)
					w.WriteHeader(http.StatusMovedPermanently)
					return
				}
				(&contractGitHub{}).ServeHTTP(w, r)
			}))
			t.Cleanup(srv.Close)
			c := &github.Client{BaseURL: srv.URL, HTTP: srv.Client(), Now: func() time.Time { return t0 }}
			if res := c.ReadRepository(t.Context(), creds(t), "acme", "api", "dev"); res.OK || res.Code != "redirected" {
				t.Fatalf("location %q: %+v", location, res)
			}
		})
	}
}

// The API of a GitHub Enterprise Server lives below a path.
func TestRedirectsBelowABasePath(t *testing.T) {
	t.Parallel()
	g := &contractGitHub{answers: []contractAnswer{{Method: "GET", Path: "/repos/acme/api/branches/master", Status: 301, Location: "/repos/acme/api/branches/main"}}}
	srv := httptest.NewServer(http.StripPrefix("/api/v3", g))
	t.Cleanup(srv.Close)
	g.url = srv.URL + "/api/v3"
	c := &github.Client{BaseURL: g.url, HTTP: srv.Client(), Now: func() time.Time { return t0 }}
	if res := c.ReadRepository(t.Context(), creds(t), "acme", "api", "dev"); !res.OK {
		t.Fatalf("%+v", res)
	}
}

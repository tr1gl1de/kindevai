package github_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/adapters/github"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// ghServer is a scripted GitHub double: handle answers each request; it records what reached it.
type ghServer struct {
	mu     sync.Mutex
	hits   []string
	bodies []string
	handle func(w http.ResponseWriter, r *http.Request, body string)
}

func (s *ghServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	s.hits = append(s.hits, r.Method+" "+r.URL.RequestURI())
	s.bodies = append(s.bodies, string(b))
	h := s.handle
	s.mu.Unlock()
	h(w, r, string(b))
}

func (s *ghServer) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.hits)
}

func (s *ghServer) log() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.hits...)
}

// clock is a test clock that Sleep advances, so waits are observable and instant.
type clock struct {
	mu     sync.Mutex
	now    time.Time
	slept  []time.Duration
	refuse bool // Sleep fails, as with a cancelled context
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Sleep(_ context.Context, d time.Duration) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.refuse {
		return context.Canceled
	}
	c.slept = append(c.slept, d)
	c.now = c.now.Add(d)
	return nil
}

func (c *clock) sleeps() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.slept...)
}

func runnerClient(t *testing.T, handle func(w http.ResponseWriter, r *http.Request, body string)) (*github.Client, *ghServer, *clock) {
	t.Helper()
	s := &ghServer{handle: handle}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	clk := &clock{now: t0}
	return &github.Client{BaseURL: srv.URL, HTTP: srv.Client(), Now: clk.Now, Sleep: clk.Sleep}, s, clk
}

var runnerTok = func() domain.Secret { s, _ := domain.NewSecret("ghs_runner-token"); return s }()

// AC "TokenPermissions для существующих вызовов не меняются": the shared set stays as it was; runner calls get
// their own minimal set, restricted to the one repository by its stable id.
func TestTokenPermissionsUnchangedRunnerSetSeparate(t *testing.T) {
	t.Parallel()
	want := map[string]string{"contents": "write", "pull_requests": "write", "checks": "read", "metadata": "read"}
	if !reflect.DeepEqual(github.TokenPermissions, want) {
		t.Fatalf("TokenPermissions = %v, want unchanged %v", github.TokenPermissions, want)
	}
	if want := map[string]string{"administration": "write", "metadata": "read"}; !reflect.DeepEqual(github.RunnerTokenPermissions, want) {
		t.Fatalf("RunnerTokenPermissions = %v", github.RunnerTokenPermissions)
	}
	c, s, _ := runnerClient(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"token":"ghs_runner-token","expires_at":"2026-11-24T13:00:00Z"}`)
	})
	for range 2 {
		tok, err := c.RunnerToken(t.Context(), creds(t), 77, 1234)
		if err != nil || tok.Reveal() != "ghs_runner-token" {
			t.Fatalf("runner token: %v", err)
		}
	}
	// The shared token of the same installation is a different token with the unchanged permissions.
	if _, err := c.InstallationToken(t.Context(), creds(t), 77, "api"); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.bodies) != 2 ||
		s.bodies[0] != `{"permissions":{"administration":"write","metadata":"read"},"repository_ids":[1234]}` ||
		s.bodies[1] != `{"permissions":{"checks":"read","contents":"write","metadata":"read","pull_requests":"write"},"repositories":["api"]}` {
		t.Fatalf("mints: %v", s.bodies)
	}
}

func TestRunnerTokenWithoutAdministrationIsActionable(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusUnprocessableEntity, http.StatusForbidden} {
		c, _, _ := runnerClient(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"message":"The permissions requested are not granted to this installation."}`)
		})
		_, err := c.RunnerToken(t.Context(), creds(t), 77, 1234)
		if !errors.Is(err, domain.ErrGitHubPermissionMissing) || !strings.Contains(err.Error(), "Administration: Read and write") {
			t.Fatalf("HTTP %d: err = %v", status, err)
		}
	}
}

// AC "httptest: пагинация, поиск": all pages are read, the list is cached 10 minutes, search filters it locally.
func TestInstallationRepositoriesPaginatesSearchesAndCaches(t *testing.T) {
	t.Parallel()
	const total = 230
	c, s, clk := runnerClient(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/app/installations/77/access_tokens":
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"token":"ghs_list","expires_at":"2026-11-24T13:00:00Z"}`)
		case r.URL.Path == "/installation/repositories" && r.Header.Get("Authorization") == "Bearer ghs_list":
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			if r.URL.Query().Get("per_page") != "100" {
				t.Errorf("per_page = %q", r.URL.Query().Get("per_page"))
			}
			var items []string
			for i := (page - 1) * 100; i < min(page*100, total); i++ {
				name := fmt.Sprintf("svc-%03d", i)
				if i == 7 {
					name = "Payments-API"
				}
				items = append(items, mustJSON(realRepo(1000+i, "acme", name, i == 8)))
			}
			body := fmt.Sprintf(`{"total_count":%d,"repository_selection":"all","repositories":[%s]}`, total, strings.Join(items, ","))
			if len(items) == 100 && len(body) < 500<<10 {
				t.Errorf("a page of real repositories is over 500 KiB, the fake sends %d bytes", len(body))
			}
			_, _ = io.WriteString(w, body)
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	})
	ctx := t.Context()
	all, err := c.InstallationRepositories(ctx, creds(t), 77, "")
	if err != nil || len(all) != total {
		t.Fatalf("all: %d %v", len(all), err)
	}
	if r := all[8]; r.ID != 1008 || r.Owner != "acme" || r.FullName != "acme/svc-008" || !r.Private || !r.Archived || r.DefaultBranch != "dev" {
		t.Fatalf("repo: %+v", r)
	}
	if n := s.count(); n != 4 { // one mint + three pages
		t.Fatalf("requests = %d: %v", n, s.log())
	}
	found, err := c.InstallationRepositories(ctx, creds(t), 77, "  payments ")
	if err != nil || len(found) != 1 || found[0].ID != 1007 {
		t.Fatalf("search: %+v %v", found, err)
	}
	if n := s.count(); n != 4 {
		t.Fatalf("search must use the cached list, requests = %d", n)
	}
	clk.mu.Lock()
	clk.now = t0.Add(11 * time.Minute)
	clk.mu.Unlock()
	if _, err := c.InstallationRepositories(ctx, creds(t), 77, "svc"); err != nil || s.count() != 7 {
		t.Fatalf("after 10 minutes the list is read again: %d %v", s.count(), err)
	}
}

func TestInstallationsAndRepositoryByID(t *testing.T) {
	t.Parallel()
	c, _, _ := runnerClient(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		switch r.URL.Path {
		case "/app/installations":
			_, _ = io.WriteString(w, `[{"id":77,"account":{"login":"acme"},"html_url":"https://github.com/settings/installations/77",
				"suspended_at":"2026-11-01T00:00:00Z","permissions":{"contents":"write"}}]`)
		case "/repositories/1234": // renamed: the stable id still finds it under its new name
			_, _ = io.WriteString(w, `{"id":1234,"name":"api-v2","full_name":"acme/api-v2","owner":{"login":"acme"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	inst, err := c.Installations(t.Context(), creds(t))
	if err != nil || len(inst) != 1 || !reflect.DeepEqual(inst[0], domain.Installation{ID: 77, Account: "acme",
		URL: "https://github.com/settings/installations/77", Suspended: true, Permissions: map[string]string{"contents": "write"}}) {
		t.Fatalf("installations: %+v %v", inst, err)
	}
	repo, err := c.RepositoryByID(t.Context(), runnerTok, 1234)
	if err != nil || repo.FullName != "acme/api-v2" || repo.Name != "api-v2" || repo.Owner != "acme" {
		t.Fatalf("by id: %+v %v", repo, err)
	}
	if _, err := c.RepositoryByID(t.Context(), runnerTok, 99); !errors.Is(err, domain.ErrGitHubNotFound) {
		t.Fatalf("deleted repository: %v", err)
	}
}

func TestRunnersListGetDeleteAndLabels(t *testing.T) {
	t.Parallel()
	runner := func(id int) string {
		return fmt.Sprintf(`{"id":%d,"name":"kd-%d","os":"Linux","status":"online","busy":%t,"labels":[{"name":"self-hosted","type":"read-only"},{"name":"kindev-pool","type":"custom"}]}`, id, id, id == 2)
	}
	c, s, _ := runnerClient(t, func(w http.ResponseWriter, r *http.Request, body string) {
		if r.Header.Get("Authorization") != "Bearer ghs_runner-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /repos/acme/api/actions/runners":
			if r.URL.Query().Get("page") == "1" {
				var list []string
				for i := 1; i <= 100; i++ {
					list = append(list, runner(i))
				}
				_, _ = fmt.Fprintf(w, `{"total_count":101,"runners":[%s]}`, strings.Join(list, ","))
				return
			}
			_, _ = fmt.Fprintf(w, `{"total_count":101,"runners":[%s]}`, runner(101))
		case "GET /repos/acme/api/actions/runners/2":
			_, _ = io.WriteString(w, runner(2))
		case "DELETE /repos/acme/api/actions/runners/2":
			w.WriteHeader(http.StatusNoContent)
		case "PUT /repos/acme/api/actions/runners/2/labels":
			if body != `{"labels":["kindev-pool","gpu"]}` {
				w.WriteHeader(http.StatusUnprocessableEntity)
				return
			}
			_, _ = io.WriteString(w, `{"total_count":3,"labels":[{"name":"self-hosted","type":"read-only"},{"name":"kindev-pool","type":"custom"},{"name":"gpu","type":"custom"}]}`)
		case "DELETE /repos/acme/api/actions/runners/2/labels", "DELETE /repos/acme/api/actions/runners/2/labels/gpu":
			_, _ = io.WriteString(w, `{"total_count":1,"labels":[{"name":"self-hosted","type":"read-only"}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx := t.Context()
	list, err := c.Runners(ctx, runnerTok, "acme", "api")
	if err != nil || len(list) != 101 || list[100].ID != 101 {
		t.Fatalf("runners: %d %v", len(list), err)
	}
	r, err := c.Runner(ctx, runnerTok, "acme", "api", 2)
	if err != nil || !r.Busy || r.Status != "online" || !reflect.DeepEqual(r.CustomLabels(), []string{"kindev-pool"}) {
		t.Fatalf("runner: %+v %v", r, err)
	}
	if _, err := c.Runner(ctx, runnerTok, "acme", "api", 3); !errors.Is(err, domain.ErrGitHubNotFound) {
		t.Fatalf("missing runner: %v", err)
	}
	labels, err := c.SetRunnerLabels(ctx, runnerTok, "acme", "api", 2, []string{"kindev-pool", "gpu"})
	if err != nil || len(labels) != 3 || labels[2] != (domain.RunnerLabel{Name: "gpu"}) {
		t.Fatalf("set labels: %+v %v", labels, err)
	}
	if _, err := c.SetRunnerLabels(ctx, runnerTok, "acme", "api", 2, []string{"a/b"}); !errors.As(err, new(*domain.ValidationError)) {
		t.Fatalf("bad label: %v", err)
	}
	if labels, err := c.RemoveRunnerLabel(ctx, runnerTok, "acme", "api", 2, "gpu"); err != nil || len(labels) != 1 {
		t.Fatalf("remove label: %+v %v", labels, err)
	}
	if labels, err := c.RemoveRunnerLabels(ctx, runnerTok, "acme", "api", 2); err != nil || len(labels) != 1 {
		t.Fatalf("remove labels: %+v %v", labels, err)
	}
	if err := c.DeleteRunner(ctx, runnerTok, "acme", "api", 2); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := c.DeleteRunner(ctx, runnerTok, "acme", "api", 9); err != nil {
		t.Fatalf("deleting a runner that is already gone is done: %v", err)
	}
	if n := s.count(); n != 9 {
		t.Fatalf("requests: %v", s.log())
	}
}

// Registration and remove tokens are requested just in time: every call goes to GitHub, nothing is cached.
func TestRegistrationAndRemoveTokensAreNeverCached(t *testing.T) {
	t.Parallel()
	c, s, _ := runnerClient(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w, `{"token":"AREG%d","expires_at":"2026-11-24T13:00:00Z"}`, len(r.URL.Path))
	})
	ctx := t.Context()
	for range 2 {
		reg, err := c.RegistrationToken(ctx, runnerTok, "acme", "api")
		if err != nil || !strings.HasPrefix(reg.Token.Reveal(), "AREG") || !reg.ExpiresAt.Equal(t0.Add(time.Hour)) {
			t.Fatalf("registration: %+v %v", reg, err)
		}
		if fmt.Sprint(reg) == "" || strings.Contains(fmt.Sprintf("%v %+v", reg, reg), "AREG") {
			t.Fatal("token printed")
		}
		if _, err := c.RemoveToken(ctx, runnerTok, "acme", "api"); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		"POST /repos/acme/api/actions/runners/registration-token", "POST /repos/acme/api/actions/runners/remove-token",
		"POST /repos/acme/api/actions/runners/registration-token", "POST /repos/acme/api/actions/runners/remove-token",
	}
	if got := s.log(); !reflect.DeepEqual(got, want) {
		t.Fatalf("requests: %v", got)
	}
}

// AC "401/403/404/422/429/5xx → типизированные ошибки".
func TestErrorsAreTyped(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		status  int
		headers map[string]string
		body    string
		want    error
	}{
		"401":              {status: 401, want: domain.ErrGitHubUnauthorized},
		"403":              {status: 403, body: `{"message":"Must have admin rights to Repository."}`, want: domain.ErrGitHubForbidden},
		"403 permission":   {status: 403, body: `{"message":"Resource not accessible by integration"}`, want: domain.ErrGitHubPermissionMissing},
		"404":              {status: 404, want: domain.ErrGitHubNotFound},
		"422":              {status: 422, want: domain.ErrGitHubUnprocessable},
		"429":              {status: 429, headers: map[string]string{"Retry-After": "3600"}, want: domain.ErrGitHubRateLimited},
		"403 primary rate": {status: 403, headers: map[string]string{"X-RateLimit-Remaining": "0", "X-RateLimit-Reset": strconv.FormatInt(t0.Add(time.Hour).Unix(), 10)}, want: domain.ErrGitHubRateLimited},
		"500":              {status: 500, want: domain.ErrGitHubUnavailable},
		"503":              {status: 503, want: domain.ErrGitHubUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, _, _ := runnerClient(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
				for k, v := range tc.headers {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body+`ghs_secret-echo`)
			})
			_, err := c.Runners(t.Context(), runnerTok, "acme", "api")
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if strings.Contains(err.Error(), "ghs_") {
				t.Fatalf("response body in error: %v", err)
			}
			if errors.Is(tc.want, domain.ErrGitHubPermissionMissing) && !strings.Contains(err.Error(), "Administration: Read and write") {
				t.Fatalf("not actionable: %v", err)
			}
		})
	}
	// 422 on a label write is typed too.
	c, _, _ := runnerClient(t, func(w http.ResponseWriter, _ *http.Request, _ string) { w.WriteHeader(422) })
	if _, err := c.SetRunnerLabels(t.Context(), runnerTok, "acme", "api", 2, []string{"x"}); !errors.Is(err, domain.ErrGitHubUnprocessable) {
		t.Fatalf("labels 422: %v", err)
	}
}

// AC "Rate-limit: ожидание Retry-After, без шторма".
func TestRateLimitWaitsRetryAfterWithoutStorm(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	limited := 1
	c, s, clk := runnerClient(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
		mu.Lock()
		defer mu.Unlock()
		if limited > 0 {
			limited--
			w.Header().Set("Retry-After", "2")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		_, _ = io.WriteString(w, `{"total_count":0,"runners":[]}`)
	})
	ctx := t.Context()
	if _, err := c.Runners(ctx, runnerTok, "acme", "api"); err != nil {
		t.Fatalf("short Retry-After is waited out: %v", err)
	}
	sl := clk.sleeps()
	if s.count() != 2 || len(sl) != 1 || sl[0] < 2*time.Second || sl[0] > 3*time.Second {
		t.Fatalf("hits %d, sleeps %v: want one wait of Retry-After plus jitter", s.count(), sl)
	}

	// A long wait is not slept through: the call fails typed with the wait, and until it passes every other call
	// fails fast without reaching GitHub.
	mu.Lock()
	limited = 1000
	mu.Unlock()
	s.mu.Lock()
	s.handle = func(w http.ResponseWriter, _ *http.Request, _ string) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(clk.Now().Add(30*time.Minute).Unix(), 10))
		w.WriteHeader(http.StatusForbidden)
	}
	s.mu.Unlock()
	before := s.count()
	if _, err := c.Runners(ctx, runnerTok, "acme", "api"); !errors.Is(err, domain.ErrGitHubRateLimited) || !strings.Contains(err.Error(), "retry in") {
		t.Fatalf("long limit: %v", err)
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if _, err := c.Runner(ctx, runnerTok, "acme", "api", 1); !errors.Is(err, domain.ErrGitHubRateLimited) {
				t.Errorf("blocked call: %v", err)
			}
		})
	}
	wg.Wait()
	if n := s.count() - before; n != 1 {
		t.Fatalf("requests while limited = %d, want 1 (no storm)", n)
	}
	// After the reset the client talks to GitHub again.
	s.mu.Lock()
	s.handle = func(w http.ResponseWriter, _ *http.Request, _ string) {
		_, _ = io.WriteString(w, `{"id":1,"name":"kd-1"}`)
	}
	s.mu.Unlock()
	clk.mu.Lock()
	clk.now = clk.now.Add(31 * time.Minute)
	clk.mu.Unlock()
	if _, err := c.Runner(ctx, runnerTok, "acme", "api", 1); err != nil {
		t.Fatalf("after reset: %v", err)
	}
}

// 5xx on an idempotent request is retried with growing, jittered backoff; a POST is never repeated.
func TestServerErrorsRetryIdempotentWithBackoff(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	fails := 2
	c, s, clk := runnerClient(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodPost || fails > 0 {
			fails--
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = io.WriteString(w, `{"id":1,"name":"kd-1"}`)
	})
	if _, err := c.Runner(t.Context(), runnerTok, "acme", "api", 1); err != nil {
		t.Fatalf("retried GET: %v", err)
	}
	sl := clk.sleeps()
	if s.count() != 3 || len(sl) != 2 || sl[1] <= sl[0] {
		t.Fatalf("hits %d, sleeps %v", s.count(), sl)
	}
	before := s.count()
	if _, err := c.RegistrationToken(t.Context(), runnerTok, "acme", "api"); !errors.Is(err, domain.ErrGitHubUnavailable) || s.count()-before != 1 {
		t.Fatalf("POST: %v, hits %d", err, s.count()-before)
	}
	// A cancelled wait ends the call with the last failure.
	clk.mu.Lock()
	clk.refuse = true
	clk.mu.Unlock()
	mu.Lock()
	fails = 5
	mu.Unlock()
	if _, err := c.Runner(t.Context(), runnerTok, "acme", "api", 1); !errors.Is(err, domain.ErrGitHubUnavailable) {
		t.Fatalf("cancelled: %v", err)
	}
}

// AC "Guard пропускает только новые точные пути".
func TestGuardAllowsOnlyTheExactRunnerWrites(t *testing.T) {
	t.Parallel()
	for name, prefix := range map[string]string{"github.com": "", "enterprise server": "/api/v3"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &ghServer{handle: func(w http.ResponseWriter, _ *http.Request, _ string) { w.WriteHeader(http.StatusNoContent) }}
			srv := httptest.NewServer(s)
			t.Cleanup(srv.Close)
			hc := &http.Client{Transport: github.Guard{Next: srv.Client().Transport, Prefix: prefix}}
			do := func(method, path string) error {
				req, _ := http.NewRequestWithContext(t.Context(), method, srv.URL+prefix+path, strings.NewReader(`{}`))
				resp, err := hc.Do(req)
				if err == nil {
					_ = resp.Body.Close()
				}
				return err
			}
			allowed := [][2]string{
				{"POST", "/repos/acme/api/actions/runners/registration-token"},
				{"POST", "/repos/acme/api/actions/runners/remove-token"},
				{"DELETE", "/repos/acme/api/actions/runners/12"},
				{"PUT", "/repos/acme/api/actions/runners/12/labels"},
				{"POST", "/repos/acme/api/actions/runners/12/labels"},
				{"DELETE", "/repos/acme/api/actions/runners/12/labels"},
				{"DELETE", "/repos/acme/api/actions/runners/12/labels/gpu"},
			}
			for _, tc := range allowed {
				if err := do(tc[0], tc[1]); err != nil {
					t.Errorf("%s %s: %v", tc[0], tc[1], err)
				}
			}
			for _, tc := range [][2]string{
				{"POST", "/repos/acme/api/actions/runners/generate-jitconfig"},
				{"POST", "/orgs/acme/actions/runners/registration-token"},
				{"DELETE", "/orgs/acme/actions/runners/12"},
				{"PUT", "/repos/acme/api/actions/runners/registration-token"},
				{"DELETE", "/repos/acme/api/actions/runners/registration-token"},
				{"POST", "/repos/acme/api/actions/runners/12"},
				{"PATCH", "/repos/acme/api/actions/runners/12"},
				{"DELETE", "/repos/acme/api/actions/runners/abc"},
				{"PUT", "/repos/acme/api/actions/runners/12/anything"},
				{"PUT", "/repos/acme/api/actions/runners/12/labels/gpu"},
				{"DELETE", "/repos/acme/api/actions/runners/12/labels/gpu/x"},
				{"DELETE", "/repos/acme/api/actions/runners/12/labels/a%2Fb"},
				{"DELETE", "/repos/acme/api/actions/runners/12/../../../hooks/1"},
				{"PUT", "/repos/acme/api/actions/permissions"},
				{"POST", "/repos/acme/api/actions/runner-groups"},
				{"PATCH", "/repos/acme/api/actions/runners/registration-token/x"},
			} {
				if err := do(tc[0], tc[1]); !errors.Is(err, domain.ErrProtectedBranch) {
					t.Errorf("%s %s: err = %v, want refused", tc[0], tc[1], err)
				}
			}
			if n := s.count(); n != len(allowed) {
				t.Errorf("reached GitHub: %v", s.log())
			}
		})
	}
}

// Review fixes: a primary limit blocks only the credential that used it up; one call waits at most a minute in
// total; a 5xx Retry-After is honoured; a retried DELETE that finds nothing succeeded; long listings are refused.
func TestRateLimitScopeBudgetAndRetries(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	other, _ := domain.NewSecret("ghs_other")

	c, s, _ := runnerClient(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		if r.Header.Get("Authorization") == "Bearer ghs_runner-token" {
			w.Header().Set("X-RateLimit-Remaining", "0")
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(t0.Add(time.Hour).Unix(), 10))
			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = io.WriteString(w, `{"id":1}`)
	})
	if _, err := c.Runner(ctx, runnerTok, "acme", "api", 1); !errors.Is(err, domain.ErrGitHubRateLimited) {
		t.Fatalf("limited: %v", err)
	}
	if _, err := c.Runner(ctx, other, "acme", "api", 1); err != nil || s.count() != 2 {
		t.Fatalf("another credential must not be blocked: %v (hits %d)", err, s.count())
	}

	// Two 40s Retry-After waits exceed the one-minute budget: the call gives up after the first.
	budget, bs, bclk := runnerClient(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
		w.Header().Set("Retry-After", "40")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	if _, err := budget.Runner(ctx, runnerTok, "acme", "api", 1); !errors.Is(err, domain.ErrGitHubRateLimited) || bs.count() != 2 || len(bclk.sleeps()) != 1 {
		t.Fatalf("budget: %v, hits %d, sleeps %v", err, bs.count(), bclk.sleeps())
	}

	var mu sync.Mutex
	n := 0
	retry, _, rclk := runnerClient(t, func(w http.ResponseWriter, r *http.Request, _ string) {
		mu.Lock()
		defer mu.Unlock()
		n++
		if n == 1 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Method == http.MethodDelete { // the first DELETE took effect; its answer was the 503
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = io.WriteString(w, `{"id":1}`)
	})
	if _, err := retry.RemoveRunnerLabel(ctx, runnerTok, "acme", "api", 1, "gpu"); err != nil {
		t.Fatalf("retried delete: %v", err)
	}
	if sl := rclk.sleeps(); len(sl) != 1 || sl[0] < 7*time.Second || sl[0] > 9*time.Second {
		t.Fatalf("5xx Retry-After not honoured: %v", sl)
	}

	endless, es, _ := runnerClient(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
		items := strings.TrimSuffix(strings.Repeat(`{"id":1},`, 100), ",")
		_, _ = fmt.Fprintf(w, `{"total_count":1000000,"runners":[%s]}`, items)
	})
	if _, err := endless.Runners(ctx, runnerTok, "acme", "api"); err == nil || !strings.Contains(err.Error(), "too_many") || es.count() != 100 {
		t.Fatalf("endless listing: %v after %d pages", err, es.count())
	}

	plain, _, _ := runnerClient(t, func(w http.ResponseWriter, _ *http.Request, _ string) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"message":"There is at least one repository that does not exist or is not accessible to the parent installation."}`)
	})
	if _, err := plain.RunnerToken(ctx, creds(t), 77, 1234); !errors.Is(err, domain.ErrGitHubUnprocessable) || errors.Is(err, domain.ErrGitHubPermissionMissing) {
		t.Fatalf("a 422 that is not about permissions: %v", err)
	}
}

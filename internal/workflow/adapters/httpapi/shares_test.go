package httpapi

import (
	"context"
	"crypto/sha256"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tr1gl1de/kindevai/internal/platform/auth"
	"github.com/tr1gl1de/kindevai/internal/platform/ratelimit"
	"github.com/tr1gl1de/kindevai/internal/workflow/adapters/sqlite"
	"github.com/tr1gl1de/kindevai/internal/workflow/app"
	"github.com/tr1gl1de/kindevai/internal/workflow/domain"
)

// accounts resolves link creators; a missing id is a deleted or disabled account.
type accounts struct {
	mu   sync.Mutex
	gone map[string]bool
}

func (a *accounts) SharePrincipal(_ context.Context, id string) (auth.Principal, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.gone[id] {
		return auth.Principal{}, domain.ErrNotFound
	}
	return auth.Principal{UserID: id, Login: id, Owner: id == "owner"}, nil
}

type shareEnv struct {
	*artifactEnv
	art   domain.Artifact
	base  string
	log   *kindLog
	clock func(time.Duration)
	accts *accounts
}

// shareServer is the task API with an artifact "report.md" stored and share links on.
func shareServer(t *testing.T) *shareEnv {
	t.Helper()
	e := artifactServer(t, domain.DefaultArtifactLimits())
	a, err := e.store(e.attempt(), "report.md", []byte("# Secret report"))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	now := time.Now().UTC()
	e.svc.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	s := &shareEnv{artifactEnv: e, art: a, base: "/api/tasks/" + e.task + "/artifacts/" + a.ID + "/shares",
		log: &kindLog{}, accts: &accounts{gone: map[string]bool{}},
		clock: func(d time.Duration) { mu.Lock(); defer mu.Unlock(); now = now.Add(d) }}
	e.svc.Audit = s.log
	e.svc.Shares = e.svc.Repo.(*sqlite.Repository)
	e.svc.ShareLinkBase = "https://cp.example.com"
	e.svc.ShareAccounts = s.accts
	return s
}

func (s *shareEnv) create(user, body string) (int, CreatedShareView) {
	var out CreatedShareView
	c := s.do(user, "POST", s.base, body, &out)
	return c, out
}

// path is the link's path on this test server.
func (s *shareEnv) path(url string) string { return strings.TrimPrefix(url, "https://cp.example.com") }

// fetch requests a link without any session.
func (s *shareEnv) fetch(method, path string) (*http.Response, string) {
	s.t.Helper()
	req, _ := http.NewRequestWithContext(s.t.Context(), method, s.url+path, nil)
	req.Header.Set("Accept-Language", "ru-RU,ru;q=0.9,en;q=0.8")
	resp, err := s.client.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp, string(b)
}

// AC: the Owner and a project admin or member create a link (one-time, 24 h by default; at most 7 days); a
// read-only role cannot, another project gets 404; the URL is on the public origin; the landing page shows the file
// but neither project nor task and does not consume the link; the download is an attachment with nosniff, a sandbox
// CSP, no referrer and no caching; a one-time link then answers 410; create and use are audited.
func TestShareLinkLifecycle(t *testing.T) {
	t.Parallel()
	s := shareServer(t)
	for _, u := range []string{"owner", "admin", "member"} {
		if c, out := s.create(u, `{}`); c != http.StatusCreated || !out.Share.OneTime || !out.Share.CanRevoke ||
			out.Share.ExpiresAt.Sub(out.Share.CreatedAt) != 24*time.Hour ||
			!strings.HasPrefix(out.URL, "https://cp.example.com/s/") || len(s.path(out.URL)) != 3+domain.ShareTokenLen {
			t.Fatalf("%s create %d %+v", u, c, out)
		}
	}
	if c, _ := s.create("viewer", `{}`); c != http.StatusForbidden {
		t.Fatalf("viewer create %d", c)
	}
	if c, _ := s.create("outsider", `{}`); c != http.StatusNotFound {
		t.Fatalf("outsider create %d", c)
	}
	if c, _ := s.create("owner", `{"ttl":604801}`); c != http.StatusUnprocessableEntity {
		t.Fatalf("ttl over 7 days %d", c)
	}
	c, week := s.create("member", `{"ttl":604800,"oneTime":false}`)
	if c != http.StatusCreated || week.Share.OneTime || week.Share.ExpiresAt.Sub(week.Share.CreatedAt) != 7*24*time.Hour {
		t.Fatalf("week link %d %+v", c, week)
	}
	c, out := s.create("member", "")
	if c != http.StatusCreated {
		t.Fatalf("empty body %d", c)
	}
	// Only the hash is stored.
	tok := strings.TrimPrefix(s.path(out.URL), "/s/")
	sum := sha256.Sum256([]byte(tok))
	if st, err := s.svc.Shares.ShareByHash(t.Context(), sum[:]); err != nil || st.ID != out.Share.ID {
		t.Fatalf("stored by hash %+v %v", st, err)
	}
	resp, page := s.fetch("GET", s.path(out.URL))
	if resp.StatusCode != http.StatusOK || !strings.Contains(page, "report.md") || !strings.Contains(page, "Скачать") ||
		!strings.Contains(page, `method="post"`) || strings.Contains(page, "Alpha") || strings.Contains(page, "Discuss") ||
		resp.Header.Get("Referrer-Policy") != "no-referrer" || resp.Header.Get("Cache-Control") != "no-store" ||
		!strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'none'") ||
		resp.Header.Get("Set-Cookie") != "" {
		t.Fatalf("landing %d %v %s", resp.StatusCode, resp.Header, page)
	}
	resp, body := s.fetch("POST", s.path(out.URL))
	h := resp.Header
	if resp.StatusCode != http.StatusOK || body != "# Secret report" ||
		h.Get("Content-Disposition") != `attachment; filename=report.md` || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Content-Type") != "application/octet-stream" || h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" ||
		h.Get("Referrer-Policy") != "no-referrer" || h.Get("Cache-Control") != "no-store" || h.Get("Set-Cookie") != "" {
		t.Fatalf("download %d %v %q", resp.StatusCode, h, body)
	}
	for _, m := range []string{"POST", "GET"} {
		if resp, page := s.fetch(m, s.path(out.URL)); resp.StatusCode != http.StatusGone ||
			!strings.Contains(page, "Ссылка больше недоступна") || strings.Contains(page, "report.md") {
			t.Fatalf("used one-time %s %d %s", m, resp.StatusCode, page)
		}
	}
	// A multi-use link serves until it expires.
	for range 2 {
		if resp, _ := s.fetch("POST", s.path(week.URL)); resp.StatusCode != http.StatusOK {
			t.Fatalf("multi-use %d", resp.StatusCode)
		}
	}
	var list ShareListView
	if c := s.do("member", "GET", s.base, "", &list); c != http.StatusOK || !list.CanShare || len(list.Shares) != 4 ||
		list.Shares[0].ID != week.Share.ID || list.Shares[0].Uses != 2 || list.Shares[0].UsedAt == nil {
		t.Fatalf("list %d %+v", c, list)
	}
	if c := s.do("viewer", "GET", s.base, "", nil); c != http.StatusForbidden {
		t.Fatalf("viewer list %d", c)
	}
	// The multi-use link's second use within a minute is counted, not audited again (no log flooding).
	if s.log.count(app.KindArtifactShareCreated) != 5 || s.log.count(app.KindArtifactShareUsed) != 2 {
		t.Fatalf("audit %v", s.log.kinds)
	}
	s.clock(time.Minute)
	if resp, _ := s.fetch("POST", s.path(week.URL)); resp.StatusCode != http.StatusOK || s.log.count(app.KindArtifactShareUsed) != 3 {
		t.Fatalf("use a minute later %d %v", resp.StatusCode, s.log.kinds)
	}
	// An outsider learns nothing from a bad TTL.
	if c, _ := s.create("outsider", `{"ttl":1}`); c != http.StatusNotFound {
		t.Fatalf("outsider bad ttl %d", c)
	}
}

// AC: concurrent downloads of a one-time link: exactly one gets the file, the others 410.
func TestShareLinkOneTimeRace(t *testing.T) {
	t.Parallel()
	s := shareServer(t)
	_, out := s.create("owner", `{}`)
	const n = 8
	codes := make(chan int, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			req, _ := http.NewRequestWithContext(t.Context(), "POST", s.url+s.path(out.URL), nil)
			resp, err := s.client.Do(req)
			if err != nil {
				codes <- 0
				return
			}
			_, _ = io.Copy(io.Discard, resp.Body)
			_ = resp.Body.Close()
			codes <- resp.StatusCode
		})
	}
	wg.Wait()
	close(codes)
	got := map[int]int{}
	for c := range codes {
		got[c]++
	}
	if got[http.StatusOK] != 1 || got[http.StatusGone] != n-1 {
		t.Fatalf("codes %v", got)
	}
}

// AC: expired, revoked, deleted-artifact, malformed and unknown links all get the same neutral 410; the creator or
// the Owner revokes, nobody else; a creator who leaves the project (or whose account goes) takes their links along.
func TestShareLinkDead(t *testing.T) {
	t.Parallel()
	s := shareServer(t)
	_, expiring := s.create("owner", `{"ttl":300}`)
	_, revoked := s.create("member", `{}`)
	_, byAdmin := s.create("admin", `{}`)
	_, gone := s.create("owner", `{}`)
	resp, page := s.fetch("GET", "/s/"+strings.Repeat("A", domain.ShareTokenLen))
	if h := resp.Header; h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Referrer-Policy") != "no-referrer" ||
		h.Get("Cache-Control") != "no-store" || !strings.HasPrefix(h.Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatalf("410 headers %v", h)
	}
	for _, path := range []string{"/s/nope", "/s/" + strings.Repeat("A", domain.ShareTokenLen)} {
		if resp, p := s.fetch("POST", path); resp.StatusCode != http.StatusGone || p != page {
			t.Fatalf("unknown %s %d", path, resp.StatusCode)
		}
	}
	// Revoke: another member and the admin may not revoke the member's link; its creator may; the Owner revokes any.
	del := func(user string, v CreatedShareView) int { return s.do(user, "DELETE", s.base+"/"+v.Share.ID, "", nil) }
	if c := del("admin", revoked); c != http.StatusForbidden {
		t.Fatalf("admin revokes member's link %d", c)
	}
	if c := del("viewer", revoked); c != http.StatusForbidden {
		t.Fatalf("viewer revokes %d", c)
	}
	if c := del("outsider", revoked); c != http.StatusNotFound {
		t.Fatalf("outsider revokes %d", c)
	}
	if c := del("member", revoked); c != http.StatusNoContent {
		t.Fatalf("creator revokes %d", c)
	}
	if c := del("member", revoked); c != http.StatusNotFound {
		t.Fatalf("revoked twice %d", c)
	}
	if s.log.count(app.KindArtifactShareRevoked) != 1 {
		t.Fatalf("revoke audit %v", s.log.kinds)
	}
	var list ShareListView
	if s.do("admin", "GET", s.base, "", &list); len(list.Shares) != 3 || list.Shares[0].CanRevoke != false ||
		list.Shares[1].CanRevoke != true {
		t.Fatalf("admin list %+v", list)
	}
	// The admin leaves the project: their link dies and leaves the list.
	s.svc.Access = access{"owner": {"p1": app.RoleOwner}, "member": {"p1": "member"}}
	if s.do("owner", "GET", s.base, "", &list); len(list.Shares) != 2 {
		t.Fatalf("list after the admin left %+v", list)
	}
	s.clock(5 * time.Minute)
	for _, v := range []CreatedShareView{expiring, revoked, byAdmin} {
		if resp, p := s.fetch("POST", s.path(v.URL)); resp.StatusCode != http.StatusGone || p != page {
			t.Fatalf("dead link %+v %d", v.Share, resp.StatusCode)
		}
	}
	// A disabled account's links die too.
	s.accts.mu.Lock()
	s.accts.gone["owner"] = true
	s.accts.mu.Unlock()
	if resp, _ := s.fetch("GET", s.path(gone.URL)); resp.StatusCode != http.StatusGone {
		t.Fatalf("disabled creator %d", resp.StatusCode)
	}
	s.accts.mu.Lock()
	s.accts.gone["owner"] = false
	s.accts.mu.Unlock()
	if resp, _ := s.fetch("GET", s.path(gone.URL)); resp.StatusCode != http.StatusOK {
		t.Fatalf("live again %d", resp.StatusCode)
	}
	// The artifact is deleted: its links go with it.
	if c := s.do("owner", "DELETE", "/api/tasks/"+s.task+"/artifacts/"+s.art.ID, "", nil); c != http.StatusNoContent {
		t.Fatalf("delete artifact %d", c)
	}
	if resp, p := s.fetch("POST", s.path(gone.URL)); resp.StatusCode != http.StatusGone || p != page {
		t.Fatalf("deleted artifact %d", resp.StatusCode)
	}
	// The sweep removes what no longer serves.
	if n, err := s.svc.SweepShares(t.Context()); err != nil || n != 0 {
		t.Fatalf("sweep %d %v", n, err) // the cascade already took the rest
	}
}

// AC: no public URL → public_url_required; links turned off → shares_disabled and every link is dead; the list says
// why the caller cannot share.
func TestShareLinkUnavailable(t *testing.T) {
	t.Parallel()
	s := shareServer(t)
	_, out := s.create("owner", `{}`)
	s.svc.ShareLinkBase = ""
	var e struct{ Error string }
	if c := s.do("owner", "POST", s.base, `{}`, &e); c != http.StatusConflict || e.Error != "public_url_required" {
		t.Fatalf("no public url %d %+v", c, e)
	}
	var list ShareListView
	if c := s.do("owner", "GET", s.base, "", &list); c != http.StatusOK || list.CanShare || list.Unavailable != "public_url_required" {
		t.Fatalf("list %d %+v", c, list)
	}
	s.svc.Shares = nil
	if c := s.do("owner", "POST", s.base, `{}`, &e); c != http.StatusForbidden || e.Error != "shares_disabled" {
		t.Fatalf("disabled %d %+v", c, e)
	}
	if c := s.do("owner", "GET", s.base, "", &list); c != http.StatusOK || list.Unavailable != "shares_disabled" || len(list.Shares) != 0 {
		t.Fatalf("disabled list %d %+v", c, list)
	}
	if resp, _ := s.fetch("POST", s.path(out.URL)); resp.StatusCode != http.StatusGone {
		t.Fatalf("link while disabled %d", resp.StatusCode)
	}
}

// AC: /s/ is rate limited per client address; a consumed link is swept.
func TestShareLinkRateLimitAndSweep(t *testing.T) {
	t.Parallel()
	s := shareServer(t)
	_, out := s.create("owner", `{}`)
	if resp, _ := s.fetch("POST", s.path(out.URL)); resp.StatusCode != http.StatusOK {
		t.Fatalf("download %d", resp.StatusCode)
	}
	if n, err := s.svc.SweepShares(t.Context()); err != nil || n != 1 {
		t.Fatalf("sweep %d %v", n, err)
	}
	mux := http.NewServeMux()
	(&Handler{Service: s.svc, ShareLimiter: ratelimit.New(ratelimit.Config{Burst: 2, Every: time.Hour, MaxKeys: 10},
		time.Now)}).Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	codes := []int{}
	var last *http.Response
	for range 3 {
		resp, err := srv.Client().Get(srv.URL + "/s/nope")
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		codes, last = append(codes, resp.StatusCode), resp
	}
	if codes[0] != http.StatusGone || codes[2] != http.StatusTooManyRequests || last.Header.Get("Cache-Control") != "no-store" ||
		last.Header.Get("Retry-After") == "" || last.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("codes %v %v", codes, last.Header)
	}
}

// AC: behind the server's cross-origin protection (as in serve), a cross-site POST neither downloads nor consumes
// the link; the landing page's own same-origin form POST downloads without any session.
func TestShareLinkCrossOrigin(t *testing.T) {
	t.Parallel()
	s := shareServer(t)
	_, out := s.create("owner", `{}`)
	mux := http.NewServeMux()
	(&Handler{Service: s.svc}).Register(mux)
	srv := httptest.NewServer(http.NewCrossOriginProtection().Handler(mux))
	t.Cleanup(srv.Close)
	post := func(site string) int {
		req, _ := http.NewRequestWithContext(t.Context(), "POST", srv.URL+s.path(out.URL), nil)
		req.Header.Set("Sec-Fetch-Site", site)
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if c := post("cross-site"); c != http.StatusForbidden {
		t.Fatalf("cross-site %d", c)
	}
	if c := post("same-origin"); c != http.StatusOK {
		t.Fatalf("same-origin after a refused cross-site POST %d", c)
	}
}

// staleShares reads links as they were before their first use: what concurrent requests of one link see when they all
// read it before any of them counted a use.
type staleShares struct{ app.ArtifactShareRepository }

func (s staleShares) ShareByHash(ctx context.Context, hash []byte) (domain.ArtifactShare, error) {
	sh, err := s.ArtifactShareRepository.ShareByHash(ctx, hash)
	sh.UsedAt = time.Time{}
	return sh, err
}

// KIN-635: the once-a-minute audit of a multi-use link holds for concurrent uses too.
func TestConcurrentUsesOfAShareAreAuditedOnce(t *testing.T) {
	t.Parallel()
	s := shareServer(t)
	s.svc.Shares = staleShares{s.svc.Shares}
	c, out := s.create("owner", `{"oneTime":false}`)
	if c != http.StatusCreated {
		t.Fatalf("create %d", c)
	}
	for range 3 {
		if resp, _ := s.fetch("POST", s.path(out.URL)); resp.StatusCode != http.StatusOK {
			t.Fatalf("use %d", resp.StatusCode)
		}
	}
	if n := s.log.count(app.KindArtifactShareUsed); n != 1 {
		t.Fatalf("%d audit entries: %v", n, s.log.kinds)
	}
}

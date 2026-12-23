// Package github is the GitHub REST adapter of the integrations context (KIN-28): it authenticates as the GitHub
// App (RS256 JWT), mints installation tokens restricted to one repository and caches them in memory only, tests
// the App and reads a repository's installation, default branch and main/master protection. Every request passes
// a guard that refuses writes aimed at main/master (KIN-A-20). It runs from outbox deliveries and adapters, never
// from HTTP handlers. Tokens and keys never reach logs, errors or results.
package github

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// DefaultBaseURL is the GitHub.com REST API.
const DefaultBaseURL = "https://api.github.com"

const (
	// tokenMargin: a cached token is used only while it has at least this long left, so a caller never starts
	// work with a token about to expire.
	tokenMargin = 5 * time.Minute
	// maxTokenTTL caps how long a token is cached, whatever GitHub says (installation tokens live one hour).
	maxTokenTTL     = 50 * time.Minute
	maxCachedTokens = 1000
	// maxErrorBody bounds what is read of an error answer to classify it (a cut one could not be classified).
	maxErrorBody = 64 << 10
	// maxRateWait: a rate-limit wait up to this long is waited out; a longer one fails the call (and, until it
	// passes, every call) with ErrGitHubRateLimited and the time left.
	maxRateWait = time.Minute
	// maxCallWait bounds the total time one call spends waiting for rate limits and backoffs.
	maxCallWait = time.Minute
	// secondaryWait: GitHub asks to wait at least a minute after a secondary rate limit without Retry-After.
	secondaryWait = time.Minute
	// maxRetries bounds retries of one call (rate limit or 5xx); retryBase is the first 5xx backoff, doubled after.
	maxRetries = 2
	retryBase  = time.Second
	// defaultMaxConcurrent bounds requests in flight to GitHub (1 vCPU Control Plane, shared rate limit).
	defaultMaxConcurrent = 4
)

// TokenPermissions are requested for every installation token: the App's documented minimum, so a token stays
// least-privilege even if the App is later granted more (GitHub refuses the mint if the App has less).
var TokenPermissions = map[string]string{"contents": "write", "pull_requests": "write", "checks": "read", "metadata": "read"}

// StatusTokenPermissions read a head's commit statuses (KIN-436). Apart from TokenPermissions: an App installed before
// it asked for them would otherwise get no token at all.
var StatusTokenPermissions = map[string]string{"statuses": "read", "metadata": "read"}

// ReadTokenPermissions are requested for a repository an agent may only read (KIN-329).
var ReadTokenPermissions = map[string]string{"contents": "read", "metadata": "read"}

// RunnerTokenPermissions are requested only for self-hosted runner calls (KIN-211, KIN-A-31 §9.1): registration and
// remove tokens, runners and their labels need Administration: write. They are a separate set on purpose: adding
// administration to TokenPermissions would make GitHub refuse every token until the Owner approves it.
var RunnerTokenPermissions = map[string]string{"administration": "write", "metadata": "read"}

// listPermissions are requested for listing the installation's repositories (no repository restriction).
var listPermissions = map[string]string{"metadata": "read"}

// Client talks to the GitHub REST API as the App. The zero value uses DefaultBaseURL, a 15s timeout, time.Now, a
// context-aware timer for waits and at most 4 requests in flight.
type Client struct {
	BaseURL       string                                           // without trailing slash; tests point it at an httptest server
	HTTP          *http.Client                                     // its Transport is wrapped by the main/master guard
	Timeout       time.Duration                                    // per request, default 15s
	Now           func() time.Time                                 // default time.Now
	Sleep         func(ctx context.Context, d time.Duration) error // rate-limit and backoff waits; tests advance a clock
	MaxConcurrent int                                              // requests in flight, default 4

	once   sync.Once
	hc     *http.Client
	sem    chan struct{}
	mu     sync.Mutex
	tokens map[tokenKey]cachedToken
	repos  map[repoListKey]cachedRepos
	blocks map[[sha256.Size]byte]time.Time // rate-limit blocks per credential hash; globalScope for the client
	listMu sync.Mutex                      // one repository-list refresh at a time (no parallel page walks)
}

var _ app.GitHubAPI = (*Client)(nil)

// tokenKey ties a cached token to the App credentials (by fingerprint: a rotated key never reuses old tokens), the
// installation and the one repository it is restricted to.
type tokenKey struct {
	app    [sha256.Size]byte
	inst   int64
	repo   string
	repoID int64
	kind   string // "" shared set, "read", "runner", "list"
}

type cachedToken struct {
	token domain.Secret
	until time.Time
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) base() string {
	if c.BaseURL != "" {
		return c.BaseURL
	}
	return DefaultBaseURL
}

func (c *Client) client() *http.Client {
	c.once.Do(func() {
		hc := http.Client{}
		if c.HTTP != nil {
			hc = *c.HTTP
		}
		rt := hc.Transport
		if rt == nil {
			rt = http.DefaultTransport
		}
		prefix := ""
		if u, err := url.Parse(c.base()); err == nil {
			prefix = u.Path
		}
		hc.Transport = Guard{Next: rt, Prefix: prefix}
		// Redirects are not followed: credentials go only to the configured API.
		hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		if hc.Timeout == 0 {
			hc.Timeout = 15 * time.Second
			if c.Timeout > 0 {
				hc.Timeout = c.Timeout
			}
		}
		c.hc = &hc
		n := c.MaxConcurrent
		if n <= 0 {
			n = defaultMaxConcurrent
		}
		c.sem = make(chan struct{}, n)
	})
	return c.hc
}

// AppJWT is the App's RS256 JWT: issued 60s in the past against clock drift, valid 9 minutes (GitHub allows 10).
func AppJWT(creds app.AppCredentials, now time.Time) (string, error) {
	key, err := domain.ParsePrivateKey(creds.PrivateKey)
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	header := enc.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{
		"iat": now.Add(-60 * time.Second).Unix(), "exp": now.Add(9 * time.Minute).Unix(),
		"iss": strconv.FormatInt(creds.AppID, 10),
	})
	if err != nil {
		return "", fmt.Errorf("encoding jwt claims: %w", err)
	}
	signing := header + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return "", errors.New("signing app jwt failed")
	}
	return signing + "." + enc.EncodeToString(sig), nil
}

// failure is a call that did not give the expected answer: a stable code and a credential-free detail. It wraps
// the typed domain error of its code (errors.Is(err, domain.ErrGitHubRateLimited), ...).
type failure struct{ code, detail string }

func (f *failure) Error() string { return f.code + ": " + f.detail }

func (f *failure) Unwrap() error { return codeErrors[f.code] }

var codeErrors = map[string]error{
	"unauthorized":       domain.ErrGitHubUnauthorized,
	"forbidden":          domain.ErrGitHubForbidden,
	"plan_limit":         domain.ErrGitHubForbidden,
	"permission_missing": domain.ErrGitHubPermissionMissing,
	"not_found":          domain.ErrGitHubNotFound,
	"unprocessable":      domain.ErrGitHubUnprocessable,
	"rate_limited":       domain.ErrGitHubRateLimited,
	"unavailable":        domain.ErrGitHubUnavailable,
	"unreachable":        domain.ErrGitHubUnavailable,
	"too_large":          errAnswerTooLarge,
	"suspended":          domain.ErrGitHubSuspended,
	"not_installed":      domain.ErrNotInstalled,
	"renamed":            domain.ErrGitHubRepositoryRenamed,
}

func result(err error) domain.CheckResult {
	var f *failure
	if errors.As(err, &f) {
		return domain.CheckResult{Code: f.code, Detail: f.detail}
	}
	if errors.Is(err, domain.ErrProtectedBranch) {
		return domain.CheckResult{Code: "protected_branch"}
	}
	return domain.CheckResult{Code: "internal"}
}

// networkDetail names a network failure with a fixed phrase: raw dial errors reveal addresses and ports.
func networkDetail(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var hdr tls.RecordHeaderError
	switch {
	case errors.Is(err, context.DeadlineExceeded) || os.IsTimeout(err):
		return "timeout"
	case errors.As(err, &dns):
		return "DNS lookup failed"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "connection refused"
	case errors.As(err, &cert) || errors.As(err, &hdr):
		return "TLS error"
	default:
		return "connection failed"
	}
}

// call sends one request with the given bearer credential and decodes a JSON answer into out (when non-nil). It
// returns the status code; statuses other than the wanted ones become typed failures. Rate limits are honoured: a
// primary limit blocks the credential that used it up, a secondary limit the whole client. A short wait is waited
// out (with jitter), a long one fails the call, and until it passes calls under the block fail fast without
// reaching GitHub. 5xx answers to idempotent requests are retried with jittered exponential backoff (or the
// answer's Retry-After). One call waits at most maxCallWait in total.
func (c *Client) call(ctx context.Context, method, path, bearer string, body any, out any, want ...int) (int, error) {
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, fmt.Errorf("encoding request: %w", err)
		}
		payload = b
	}
	scope := sha256.Sum256([]byte(bearer))
	if d := c.blocked(scope); d > 0 {
		if d > maxCallWait {
			return 0, rateLimitFailure(d)
		}
		if c.sleep(ctx, d+jitter(d)) != nil {
			return 0, rateLimitFailure(d)
		}
	}
	var waited time.Duration
	for attempt := 0; ; attempt++ {
		code, wait, err := c.send(ctx, method, path, bearer, scope, payload, out, want)
		if err != nil && attempt > 0 && method == http.MethodDelete && code == http.StatusNotFound {
			return code, nil // an earlier attempt deleted it and its answer was lost
		}
		if err == nil || wait < 0 || attempt >= maxRetries {
			return code, err
		}
		if wait == 0 { // a server error without Retry-After: exponential backoff
			wait = retryBase << attempt
		}
		wait += jitter(wait)
		if waited+wait > maxCallWait {
			return code, err
		}
		waited += wait
		if c.sleep(ctx, wait) != nil {
			return code, err
		}
	}
}

// send makes one attempt. wait says whether a failure may be retried: -1 never, 0 after a backoff, >0 after it.
func (c *Client) send(ctx context.Context, method, path, bearer string, scope [sha256.Size]byte, payload []byte, out any, want []int) (int, time.Duration, error) {
	var rd io.Reader
	if payload != nil {
		rd = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base()+path, rd)
	if err != nil {
		return 0, -1, &failure{"bad_url", ""}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "kindevai-control-plane")
	if bearer != "" { // a manifest conversion has no credential but its code
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.client()
	select {
	case c.sem <- struct{}{}:
	case <-ctx.Done():
		return 0, -1, &failure{"unreachable", networkDetail(ctx.Err())}
	}
	defer func() { <-c.sem }()
	resp, err := hc.Do(req)
	if err != nil {
		if errors.Is(err, domain.ErrProtectedBranch) {
			return 0, -1, domain.ErrProtectedBranch
		}
		return 0, -1, &failure{"unreachable", networkDetail(err)}
	}
	defer resp.Body.Close()
	for _, w := range want {
		if resp.StatusCode == w {
			if resp.Header.Get("X-RateLimit-Remaining") == "0" { // used up: block this credential until the reset
				c.block(scope, c.resetWait(resp.Header))
			}
			if out != nil && resp.StatusCode != http.StatusNotFound {
				if err := decodeAnswer(resp.Body, out); err != nil {
					return resp.StatusCode, -1, err
				}
			}
			return resp.StatusCode, -1, nil
		}
	}
	// The message is read only to classify the failure; it never reaches errors or logs.
	var msg struct {
		Message string `json:"message"`
	}
	errBody := io.LimitReader(resp.Body, maxErrorBody)
	_ = json.NewDecoder(errBody).Decode(&msg)
	_, _ = io.Copy(io.Discard, errBody)
	code := resp.StatusCode
	status := "HTTP " + strconv.Itoa(code)
	if wait, primary, ok := c.rateLimited(code, resp.Header, msg.Message); ok {
		if primary {
			c.block(scope, wait)
		} else {
			c.block(globalScope, wait)
		}
		if wait > maxRateWait {
			return code, -1, rateLimitFailure(wait)
		}
		return code, wait, rateLimitFailure(wait)
	}
	switch {
	case code == http.StatusUnauthorized:
		return code, -1, &failure{"unauthorized", status}
	case (code == http.StatusForbidden || code == http.StatusUnprocessableEntity) && missingPermission(msg.Message):
		detail := status + ": the GitHub App lacks a permission this call needs"
		if strings.Contains(path, runnersPath) || strings.Contains(string(payload), `"administration"`) {
			detail = status + ": " + domain.RunnerPermissionHint
		}
		return code, -1, &failure{"permission_missing", detail}
	case code == http.StatusForbidden && strings.Contains(strings.ToLower(msg.Message), "installation has been suspended"):
		return code, -1, &failure{"suspended", status}
	case code == http.StatusUnprocessableEntity && strings.Contains(msg.Message, "not accessible to the parent installation"):
		// A token for a repository the installation does not have (any more) under this name.
		return code, -1, &failure{"not_installed", "the App has no access to the repository under this name (" + status + ")"}
	case code == http.StatusForbidden && planLimit(msg.Message):
		return code, -1, &failure{"plan_limit", status}
	case code == http.StatusForbidden: // the merge call reads why (KIN-528)
		return code, -1, &messagedFailure{&failure{"forbidden", status}, domain.BoundMergeMessage(msg.Message)}
	case code == http.StatusNotFound:
		return code, -1, &failure{"not_found", status}
	case code == http.StatusUnprocessableEntity:
		return code, -1, &messagedFailure{&failure{"unprocessable", status}, domain.BoundMergeMessage(msg.Message)}
	case code >= 300 && code < 400:
		to := c.redirect(req, resp.Header.Get("Location"))
		if to == branchRenamed && slices.Contains(want, http.StatusNotFound) {
			return http.StatusNotFound, -1, nil // no branch has this name any more; the one it became is asked for by its own
		}
		return code, -1, redirectFailure(to, status)
	case code >= 500:
		if method != http.MethodGet && method != http.MethodHead && method != http.MethodPut && method != http.MethodDelete {
			return code, -1, &failure{"unavailable", status}
		}
		wait := time.Duration(0)
		if s, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && s > 0 {
			wait = min(time.Duration(s)*time.Second, maxRateWait)
		}
		return code, wait, &failure{"unavailable", status}
	case code == http.StatusMethodNotAllowed: // a refused merge: its text says why (KIN-364)
		return code, -1, &messagedFailure{&failure{"unexpected_status", status}, domain.BoundMergeMessage(msg.Message)}
	default:
		return code, -1, &failure{"unexpected_status", status}
	}
}

// messagedFailure is a failure that keeps GitHub's bounded message for a caller that classifies it.
type messagedFailure struct {
	*failure
	message string
}

// missingPermission tells GitHub's answers for a permission the App (or the token) lacks.
func missingPermission(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "not accessible by integration") || strings.Contains(m, "permissions requested are not granted")
}

// planLimit tells GitHub's refusal of a feature the account's plan does not include for a private repository (KIN-319):
// "Upgrade to GitHub Pro or make this repository public to enable this feature." (an organisation: "GitHub Team").
func planLimit(msg string) bool {
	return strings.HasPrefix(msg, "Upgrade to GitHub ") && strings.Contains(msg, " or make this repository public to enable this feature")
}

// rateLimited tells a rate-limit answer, how long to wait (Retry-After, else the primary limit's reset time, else
// a minute for a secondary limit without headers, as GitHub documents) and whether it is the primary limit of the
// credential (else a secondary limit, which GitHub applies to the whole App).
func (c *Client) rateLimited(code int, h http.Header, msg string) (time.Duration, bool, bool) {
	if code != http.StatusForbidden && code != http.StatusTooManyRequests {
		return 0, false, false
	}
	primary := h.Get("X-RateLimit-Remaining") == "0"
	if s, err := strconv.Atoi(h.Get("Retry-After")); err == nil && s >= 0 {
		return time.Duration(s) * time.Second, primary, true
	}
	if primary {
		return c.resetWait(h), true, true
	}
	if code == http.StatusTooManyRequests || strings.Contains(strings.ToLower(msg), "rate limit") ||
		strings.Contains(strings.ToLower(msg), "abuse detection") {
		return secondaryWait, false, true
	}
	return 0, false, false
}

// resetWait is the time until X-RateLimit-Reset (a minute when the header is missing).
func (c *Client) resetWait(h http.Header) time.Duration {
	reset, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64)
	if err != nil {
		return secondaryWait
	}
	return max(time.Unix(reset, 0).Sub(c.now()), 0)
}

// globalScope is the block of the whole client (secondary limits); other scopes are credential hashes.
var globalScope [sha256.Size]byte

// block makes calls of scope wait (or fail fast) until now+d; a later block never shortens an earlier one.
func (c *Client) block(scope [sha256.Size]byte, d time.Duration) {
	if d <= 0 {
		return
	}
	now := c.now()
	until := now.Add(d)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.blocks == nil || len(c.blocks) >= maxCachedTokens {
		for k, t := range c.blocks {
			if !now.Before(t) {
				delete(c.blocks, k)
			}
		}
		if c.blocks == nil || len(c.blocks) >= maxCachedTokens {
			c.blocks = map[[sha256.Size]byte]time.Time{}
		}
	}
	if until.After(c.blocks[scope]) {
		c.blocks[scope] = until
	}
}

// blocked is how long calls with scope must still wait (its own block or the client-wide one).
func (c *Client) blocked(scope [sha256.Size]byte) time.Duration {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	return max(c.blocks[scope].Sub(now), c.blocks[globalScope].Sub(now), 0)
}

func rateLimitFailure(d time.Duration) *failure {
	return &failure{"rate_limited", "retry in " + strconv.Itoa(int(d.Round(time.Second)/time.Second)) + "s"}
}

// jitter is a random extra of up to a quarter of d, so waiting callers do not return in lockstep.
func jitter(d time.Duration) time.Duration {
	if d < 4 {
		return 0
	}
	return mrand.N(d / 4) //nolint:gosec // G404: jitter spreads retries, it needs no unpredictability
}

func (c *Client) sleep(ctx context.Context, d time.Duration) error {
	if c.Sleep != nil {
		return c.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// CheckApp authenticates as the App (GET /app) and reports its slug.
func (c *Client) CheckApp(ctx context.Context, creds app.AppCredentials) domain.CheckResult {
	jwt, err := AppJWT(creds, c.now())
	if err != nil {
		return domain.CheckResult{Code: "bad_key"}
	}
	var a struct {
		Slug string `json:"slug"`
	}
	if _, err := c.call(ctx, http.MethodGet, "/app", jwt, nil, &a, http.StatusOK); err != nil {
		return result(err)
	}
	return domain.CheckResult{OK: true, Detail: a.Slug}
}

// ConvertManifest exchanges the one-time code of the App manifest flow for the new App and its credentials. The code is
// the only credential of the call; it and the answer never reach errors or logs. A code GitHub does not know (expired
// or used) is domain.ErrGitHubNotFound. The call is never repeated here: a code works once.
func (c *Client) ConvertManifest(ctx context.Context, code domain.Secret) (domain.AppConversion, error) {
	var out struct {
		ID            int64   `json:"id"`
		Slug          string  `json:"slug"`
		PEM           string  `json:"pem"`
		WebhookSecret *string `json:"webhook_secret"`
	}
	if _, err := c.call(ctx, http.MethodPost, "/app-manifests/"+url.PathEscape(code.Reveal())+"/conversions", "", nil, &out,
		http.StatusCreated); err != nil {
		return domain.AppConversion{}, err
	}
	bad := &failure{"bad_response", "no usable app credentials"}
	key, err := domain.NewPrivateKey(out.PEM)
	if err != nil || out.ID <= 0 {
		return domain.AppConversion{}, bad
	}
	conv := domain.AppConversion{AppID: out.ID, PrivateKey: key}
	if domain.ValidAppSlug(out.Slug) {
		conv.Slug = out.Slug
	}
	if out.WebhookSecret != nil && *out.WebhookSecret != "" {
		if conv.WebhookSecret, err = domain.NewWebhookSecret(*out.WebhookSecret); err != nil {
			return domain.AppConversion{}, bad
		}
	}
	return conv, nil
}

func repoPath(owner, name string) string {
	return "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(name)
}

// InstallationToken returns a token of the installation restricted to the one repository. A cached token is reused
// while it has more than tokenMargin left; tokens are cached at most maxTokenTTL and only in this process' memory.
func (c *Client) InstallationToken(ctx context.Context, creds app.AppCredentials, installationID int64, repo string) (domain.Secret, error) {
	return c.mint(ctx, creds, tokenKey{inst: installationID, repo: repo},
		map[string]any{"repositories": []string{repo}, "permissions": TokenPermissions})
}

// ReadToken returns a token of the installation that can read the contents of the one repository and nothing else
// (KIN-329). It is never the cached token of InstallationToken, which can write.
func (c *Client) ReadToken(ctx context.Context, creds app.AppCredentials, installationID int64, repo string) (domain.Secret, error) {
	return c.mint(ctx, creds, tokenKey{inst: installationID, repo: repo, kind: "read"},
		map[string]any{"repositories": []string{repo}, "permissions": ReadTokenPermissions})
}

// StatusToken returns a token of the installation that can read the one repository's commit statuses only (KIN-436).
func (c *Client) StatusToken(ctx context.Context, creds app.AppCredentials, installationID int64, repo string) (domain.Secret, error) {
	return c.mint(ctx, creds, tokenKey{inst: installationID, repo: repo, kind: "statuses"},
		map[string]any{"repositories": []string{repo}, "permissions": StatusTokenPermissions})
}

// RunnerToken returns an installation token for self-hosted runner calls on one repository (by its stable id) with
// RunnerTokenPermissions only. Without the Administration permission approved it fails with
// domain.ErrGitHubPermissionMissing and a message telling the Owner what to approve.
func (c *Client) RunnerToken(ctx context.Context, creds app.AppCredentials, installationID, repoID int64) (domain.Secret, error) {
	tok, err := c.mint(ctx, creds, tokenKey{inst: installationID, repoID: repoID, kind: "runner"},
		map[string]any{"repository_ids": []int64{repoID}, "permissions": RunnerTokenPermissions})
	return tok, err
}

// mint returns a cached token for key or mints one with body (App JWT).
func (c *Client) mint(ctx context.Context, creds app.AppCredentials, key tokenKey, body map[string]any) (domain.Secret, error) {
	key.app = appFingerprint(creds)
	now := c.now()
	c.mu.Lock()
	if t, ok := c.tokens[key]; ok && now.Before(t.until) {
		c.mu.Unlock()
		return t.token, nil
	}
	c.mu.Unlock()
	jwt, err := AppJWT(creds, now)
	if err != nil {
		return domain.Secret{}, err
	}
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if _, err := c.call(ctx, http.MethodPost, "/app/installations/"+strconv.FormatInt(key.inst, 10)+"/access_tokens", jwt,
		body, &out, http.StatusCreated); err != nil {
		return domain.Secret{}, fmt.Errorf("minting installation token: %w", err)
	}
	tok, err := domain.NewSecret(out.Token)
	if err != nil {
		return domain.Secret{}, &failure{"bad_response", "no token"}
	}
	until := out.ExpiresAt.Add(-tokenMargin)
	if limit := now.Add(maxTokenTTL); until.After(limit) {
		until = limit
	}
	if until.After(now) {
		c.mu.Lock()
		if c.tokens == nil || len(c.tokens) >= maxCachedTokens {
			c.prune(now)
		}
		c.tokens[key] = cachedToken{token: tok, until: until}
		c.mu.Unlock()
	}
	return tok, nil
}

// appFingerprint identifies the App credentials: a rotated key never reuses old tokens or lists.
func appFingerprint(creds app.AppCredentials) [sha256.Size]byte {
	return sha256.Sum256([]byte(strconv.FormatInt(creds.AppID, 10) + "\x00" + creds.PrivateKey.Reveal()))
}

// prune drops expired tokens; if the cache is still full it starts over (callers mint again). c.mu is held.
func (c *Client) prune(now time.Time) {
	if c.tokens == nil {
		c.tokens = map[tokenKey]cachedToken{}
		return
	}
	for k, t := range c.tokens {
		if !now.Before(t.until) {
			delete(c.tokens, k)
		}
	}
	if len(c.tokens) >= maxCachedTokens {
		clear(c.tokens)
	}
}

// refusedAt is the failed read; when GitHub refused access it also says at which step (KIN-319). The panel puts the step
// into words (github.step_<step>).
func (c *Client) refusedAt(ctx context.Context, creds app.AppCredentials, step string, err error) domain.SyncResult {
	var moved *movedError
	if errors.As(err, &moved) {
		name, rerr := c.newName(ctx, creds, moved.id)
		if rerr == nil {
			return domain.SyncResult{CheckResult: domain.CheckResult{Code: "renamed", Detail: name}}
		}
		err = rerr
	}
	res := result(err)
	if errors.Is(err, domain.ErrGitHubForbidden) || errors.Is(err, domain.ErrGitHubPermissionMissing) {
		res.Detail += ", step: " + step
	}
	return domain.SyncResult{CheckResult: res}
}

// RepositoryInstallation asks for the App's installation on the repository (App JWT); domain.ErrNotInstalled when it has none.
func (c *Client) RepositoryInstallation(ctx context.Context, creds app.AppCredentials, owner, name string) (int64, error) {
	jwt, err := AppJWT(creds, c.now())
	if err != nil {
		return 0, err
	}
	var inst struct {
		ID int64 `json:"id"`
	}
	code, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/installation", jwt, nil, &inst, http.StatusOK, http.StatusNotFound)
	if err != nil {
		return 0, err
	}
	if code == http.StatusNotFound || inst.ID == 0 {
		return 0, &failure{"not_installed", "the App is not installed on the repository"}
	}
	return inst.ID, nil
}

// ReadRepository finds the App's installation on the repository (App JWT), then, with a token restricted to it,
// reads the default branch, whether main/master exist and are protected by a ruleset or branch protection, and whether
// the integration branch exists. A repository GitHub knows under another name by now is not read: the result is "renamed"
// with the new owner/name as its detail (empty when the App cannot see it there), and the Owner decides (KIN-362).
func (c *Client) ReadRepository(ctx context.Context, creds app.AppCredentials, owner, name, branch string) domain.SyncResult {
	if _, err := domain.ParsePrivateKey(creds.PrivateKey); err != nil {
		return domain.SyncResult{CheckResult: domain.CheckResult{Code: "bad_key"}}
	}
	installation, err := c.RepositoryInstallation(ctx, creds, owner, name)
	if errors.Is(err, domain.ErrNotInstalled) {
		return domain.SyncResult{CheckResult: result(err)}
	}
	if err != nil {
		return c.refusedAt(ctx, creds, "installation", err)
	}
	tok, err := c.InstallationToken(ctx, creds, installation, name)
	if err != nil {
		return c.refusedAt(ctx, creds, "token", err)
	}
	var repo struct {
		ID            int64  `json:"id"`
		Archived      bool   `json:"archived"`
		DefaultBranch string `json:"default_branch"`
		Description   string `json:"description"`
		Private       *bool  `json:"private"`
	}
	if _, err := c.call(ctx, http.MethodGet, repoPath(owner, name), tok.Reveal(), nil, &repo, http.StatusOK); err != nil {
		return c.refusedAt(ctx, creds, "repository", err)
	}
	if repo.Archived { // GitHub refuses every write there
		return domain.SyncResult{CheckResult: domain.CheckResult{Code: "archived"}}
	}
	state := domain.RepoState{RepositoryID: repo.ID, InstallationID: installation, DefaultBranch: repo.DefaultBranch, Description: repo.Description}
	if repo.Private != nil {
		public := !*repo.Private
		state.Public = &public
	}
	for _, b := range (domain.Repository{}).ProtectedBranches() {
		bp, offered, err := c.branchProtection(ctx, tok, owner, name, b)
		if err != nil {
			return c.refusedAt(ctx, creds, "rules", err)
		}
		state.Branches = append(state.Branches, bp)
		state.NoBranchRules = state.NoBranchRules || !offered
	}
	if branch != "" {
		code, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/branches/"+url.PathEscape(branch), tok.Reveal(), nil, nil,
			http.StatusOK, http.StatusNotFound)
		if err != nil {
			return c.refusedAt(ctx, creds, "branch", err)
		}
		state.BranchMissing = code == http.StatusNotFound
	}
	st, _ := state.Protection()
	return domain.SyncResult{CheckResult: domain.CheckResult{OK: true, Detail: string(st)}, State: state}
}

// branchProtection reads one branch: GET .../branches/{b} gives existence and classic protection, GET
// .../rules/branches/{b} lists the ruleset rules that apply to it (also for a branch that does not exist yet).
// offered is false when GitHub has no branch rules for the repository on its plan; every other refusal is an error.
func (c *Client) branchProtection(ctx context.Context, tok domain.Secret, owner, name, branch string) (protection domain.BranchProtection, offered bool, err error) {
	bp := domain.BranchProtection{Branch: branch}
	var br struct {
		Protected bool `json:"protected"`
	}
	code, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/branches/"+url.PathEscape(branch), tok.Reveal(), nil, &br,
		http.StatusOK, http.StatusNotFound)
	if err != nil {
		return bp, true, err
	}
	bp.Exists, bp.Protected = code == http.StatusOK, br.Protected
	var rules list[struct{}]
	code, err = c.call(ctx, http.MethodGet, repoPath(owner, name)+"/rules/branches/"+url.PathEscape(branch), tok.Reveal(), nil, &rules,
		http.StatusOK, http.StatusNotFound)
	var f *failure
	if errors.As(err, &f) && f.code == "plan_limit" {
		return bp, false, nil
	}
	if err != nil {
		return bp, true, err
	}
	if code == http.StatusOK && len(rules.Items) > 0 {
		bp.Protected = true
	}
	return bp, true, nil
}

// Unwrap exposes the failure itself, so callers that read its code (errors.As) keep working.
func (m *messagedFailure) Unwrap() error { return m.failure }

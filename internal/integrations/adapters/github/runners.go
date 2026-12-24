package github

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tr1gl1de/kindevai/internal/integrations/app"
	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

// Self-hosted runner calls (KIN-211, KIN-A-30 §5, KIN-A-31 §9): installation repositories, runners, registration
// and remove tokens, labels. Runner calls take a token from RunnerToken; registration and remove tokens are fetched
// just in time and never cached, stored or logged.

const (
	perPage = 100
	// maxPages bounds a listing (10 000 repositories or runners): a runaway total_count cannot loop for ever.
	maxPages = 100
	// repoListTTL: the installation's repository list is cached this long; search filters the cached list.
	repoListTTL    = 10 * time.Minute
	maxCachedLists = 100
	runnersPath    = "/actions/runners"
)

// errTooMany: a listing longer than maxPages pages is refused rather than silently cut.
var errTooMany = &failure{"too_many", "more than " + strconv.Itoa(maxPages*perPage) + " items"}

type repoListKey struct {
	app  [sha256.Size]byte
	inst int64
}

type cachedRepos struct {
	repos []domain.InstalledRepository
	until time.Time
}

type repoJSON struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	FullName      string `json:"full_name"`
	Private       bool   `json:"private"`
	Archived      bool   `json:"archived"`
	DefaultBranch string `json:"default_branch"`
	Owner         struct {
		Login string `json:"login"`
	} `json:"owner"`
}

func (r repoJSON) domain() domain.InstalledRepository {
	return domain.InstalledRepository{ID: r.ID, Owner: r.Owner.Login, Name: r.Name, FullName: r.FullName,
		Private: r.Private, Archived: r.Archived, DefaultBranch: r.DefaultBranch}
}

// Installations lists the App's installations (App JWT).
func (c *Client) Installations(ctx context.Context, creds app.AppCredentials) ([]domain.Installation, error) {
	jwt, err := AppJWT(creds, c.now())
	if err != nil {
		return nil, err
	}
	var out []domain.Installation
	for page := 1; page <= maxPages; page++ {
		var resp list[struct {
			ID      int64 `json:"id"`
			Account struct {
				Login string `json:"login"`
			} `json:"account"`
			HTMLURL     string            `json:"html_url"`
			SuspendedAt *time.Time        `json:"suspended_at"`
			Permissions map[string]string `json:"permissions"`
		}]
		if _, err := c.call(ctx, http.MethodGet, "/app/installations?"+pageQuery(page), jwt, nil, &resp, http.StatusOK); err != nil {
			return nil, err
		}
		for _, i := range resp.Items {
			out = append(out, domain.Installation{ID: i.ID, Account: i.Account.Login, URL: i.HTMLURL,
				Suspended: i.SuspendedAt != nil, Permissions: i.Permissions})
		}
		if len(resp.Items) < perPage {
			return out, nil
		}
	}
	return nil, errTooMany
}

func (c *Client) cachedRepos(key repoListKey) (cachedRepos, bool) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.repos[key]
	return r, ok && now.Before(r.until)
}

// InstallationRepositories lists the repositories the installation can access (all pages), cached for 10 minutes
// per App and installation. A non-empty query keeps the repositories whose owner/name contains it, ignoring case.
func (c *Client) InstallationRepositories(ctx context.Context, creds app.AppCredentials, installationID int64, query string) ([]domain.InstalledRepository, error) {
	key := repoListKey{app: appFingerprint(creds), inst: installationID}
	cached, ok := c.cachedRepos(key)
	repos := cached.repos
	if !ok {
		// Concurrent misses wait for one refresh instead of each walking every page.
		c.listMu.Lock()
		defer c.listMu.Unlock()
		cached, ok = c.cachedRepos(key)
		repos = cached.repos
	}
	if !ok {
		now := c.now()
		var err error
		if repos, err = c.listInstallationRepositories(ctx, creds, installationID); err != nil {
			return nil, refusedInstallation(err)
		}
		c.mu.Lock()
		if c.repos == nil || len(c.repos) >= maxCachedLists {
			c.repos = map[repoListKey]cachedRepos{}
		}
		c.repos[key] = cachedRepos{repos: repos, until: now.Add(repoListTTL)}
		c.mu.Unlock()
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]domain.InstalledRepository, 0, len(repos))
	for _, r := range repos {
		if q == "" || strings.Contains(strings.ToLower(r.FullName), q) {
			out = append(out, r)
		}
	}
	return out, nil
}

// ForgetRepositories drops the cached repository lists, so the next listing shows what the Owner just changed.
func (c *Client) ForgetRepositories() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.repos)
}

// refusedInstallation reads GitHub's message of a 403, which alone tells an organisation's IP allow list from other
// refusals, and a refusal from an answer that is not GitHub's (a proxy, a firewall): that is an outage (KIN-621).
func refusedInstallation(err error) error {
	var m *messagedFailure
	switch {
	case !errors.As(err, &m) || m.code != "forbidden":
		return err
	case m.message == "":
		return &failure{"unavailable", "HTTP 403 without an answer from GitHub"}
	case strings.Contains(m.message, "IP allow list"):
		return fmt.Errorf("%w: %w", domain.ErrGitHubIPAllowList, err)
	}
	return err
}

func (c *Client) listInstallationRepositories(ctx context.Context, creds app.AppCredentials, installationID int64) ([]domain.InstalledRepository, error) {
	tok, err := c.mint(ctx, creds, tokenKey{inst: installationID, kind: "list"}, map[string]any{"permissions": listPermissions})
	if err != nil {
		return nil, err
	}
	var out []domain.InstalledRepository
	for page := 1; page <= maxPages; page++ {
		resp := list[repoJSON]{Key: "repositories", Count: "total_count"}
		if _, err := c.call(ctx, http.MethodGet, "/installation/repositories?"+pageQuery(page), tok.Reveal(), nil, &resp,
			http.StatusOK); err != nil {
			return nil, err
		}
		for _, r := range resp.Items {
			out = append(out, r.domain())
		}
		if len(resp.Items) < perPage || len(out) >= resp.Total {
			return out, nil
		}
	}
	return nil, errTooMany
}

// RepositoryByID reads a repository by its stable id: after a rename or transfer it returns the new owner/name;
// a deleted repository (or one the App lost) is domain.ErrGitHubNotFound.
func (c *Client) RepositoryByID(ctx context.Context, tok domain.Secret, id int64) (domain.InstalledRepository, error) {
	var r repoJSON
	if _, err := c.call(ctx, http.MethodGet, "/repositories/"+strconv.FormatInt(id, 10), tok.Reveal(), nil, &r, http.StatusOK); err != nil {
		return domain.InstalledRepository{}, err
	}
	return r.domain(), nil
}

type labelJSON struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

func labels(in []labelJSON) []domain.RunnerLabel {
	out := make([]domain.RunnerLabel, 0, len(in))
	for _, l := range in {
		out = append(out, domain.RunnerLabel{Name: l.Name, ReadOnly: l.Type == "read-only"})
	}
	return out
}

type runnerJSON struct {
	ID     int64       `json:"id"`
	Name   string      `json:"name"`
	OS     string      `json:"os"`
	Status string      `json:"status"`
	Busy   bool        `json:"busy"`
	Labels []labelJSON `json:"labels"`
}

func (r runnerJSON) domain() domain.ActionsRunner {
	return domain.ActionsRunner{ID: r.ID, Name: r.Name, OS: r.OS, Status: r.Status, Busy: r.Busy, Labels: labels(r.Labels)}
}

func runnerPath(owner, name string, id int64) string {
	return repoPath(owner, name) + runnersPath + "/" + strconv.FormatInt(id, 10)
}

func pageQuery(page int) string {
	return url.Values{"per_page": {strconv.Itoa(perPage)}, "page": {strconv.Itoa(page)}}.Encode()
}

// Runners lists the repository's self-hosted runners (all pages).
func (c *Client) Runners(ctx context.Context, tok domain.Secret, owner, name string) ([]domain.ActionsRunner, error) {
	var out []domain.ActionsRunner
	for page := 1; page <= maxPages; page++ {
		resp := list[runnerJSON]{Key: "runners", Count: "total_count"}
		if _, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+runnersPath+"?"+pageQuery(page), tok.Reveal(), nil,
			&resp, http.StatusOK); err != nil {
			return nil, err
		}
		for _, r := range resp.Items {
			out = append(out, r.domain())
		}
		if len(resp.Items) < perPage || len(out) >= resp.Total {
			return out, nil
		}
	}
	return nil, errTooMany
}

// Runner reads one runner; a removed one is domain.ErrGitHubNotFound.
func (c *Client) Runner(ctx context.Context, tok domain.Secret, owner, name string, id int64) (domain.ActionsRunner, error) {
	var r runnerJSON
	if _, err := c.call(ctx, http.MethodGet, runnerPath(owner, name, id), tok.Reveal(), nil, &r, http.StatusOK); err != nil {
		return domain.ActionsRunner{}, err
	}
	return r.domain(), nil
}

// DeleteRunner removes a runner from the repository (an offline one that cannot unregister itself). A runner that
// is already gone counts as removed.
func (c *Client) DeleteRunner(ctx context.Context, tok domain.Secret, owner, name string, id int64) error {
	_, err := c.call(ctx, http.MethodDelete, runnerPath(owner, name, id), tok.Reveal(), nil, nil,
		http.StatusNoContent, http.StatusNotFound)
	return err
}

// RegistrationToken fetches a token that registers one runner on the repository (valid one hour). It is never
// cached: callers request it just before use and hand it only to the runner being registered.
func (c *Client) RegistrationToken(ctx context.Context, tok domain.Secret, owner, name string) (domain.RunnerToken, error) {
	return c.runnerToken(ctx, tok, owner, name, "registration-token")
}

// RemoveToken fetches a token that unregisters a runner from the repository; like RegistrationToken never cached.
func (c *Client) RemoveToken(ctx context.Context, tok domain.Secret, owner, name string) (domain.RunnerToken, error) {
	return c.runnerToken(ctx, tok, owner, name, "remove-token")
}

func (c *Client) runnerToken(ctx context.Context, tok domain.Secret, owner, name, kind string) (domain.RunnerToken, error) {
	var out struct {
		Token     string    `json:"token"`
		ExpiresAt time.Time `json:"expires_at"`
	}
	if _, err := c.call(ctx, http.MethodPost, repoPath(owner, name)+runnersPath+"/"+kind,
		tok.Reveal(), nil, &out, http.StatusCreated); err != nil {
		return domain.RunnerToken{}, err
	}
	s, err := domain.NewSecret(out.Token)
	if err != nil {
		return domain.RunnerToken{}, &failure{"bad_response", "no token"}
	}
	return domain.RunnerToken{Token: s, ExpiresAt: out.ExpiresAt}, nil
}

type labelsJSON struct {
	Labels []labelJSON `json:"labels"`
}

// SetRunnerLabels replaces the runner's custom labels with set (read-only labels stay) and returns all its labels.
func (c *Client) SetRunnerLabels(ctx context.Context, tok domain.Secret, owner, name string, id int64, set []string) ([]domain.RunnerLabel, error) {
	return c.writeLabels(ctx, http.MethodPut, tok, owner, name, id, set)
}

// AddRunnerLabels adds custom labels to the runner and returns all its labels.
func (c *Client) AddRunnerLabels(ctx context.Context, tok domain.Secret, owner, name string, id int64, add []string) ([]domain.RunnerLabel, error) {
	return c.writeLabels(ctx, http.MethodPost, tok, owner, name, id, add)
}

func (c *Client) writeLabels(ctx context.Context, method string, tok domain.Secret, owner, name string, id int64, set []string) ([]domain.RunnerLabel, error) {
	if err := domain.ValidateRunnerLabels(set); err != nil {
		return nil, err
	}
	var out labelsJSON
	if _, err := c.call(ctx, method, runnerPath(owner, name, id)+"/labels", tok.Reveal(), map[string]any{"labels": set}, &out,
		http.StatusOK); err != nil {
		return nil, err
	}
	return labels(out.Labels), nil
}

// RemoveRunnerLabels removes all custom labels of the runner (drain: no new jobs match it) and returns the rest.
func (c *Client) RemoveRunnerLabels(ctx context.Context, tok domain.Secret, owner, name string, id int64) ([]domain.RunnerLabel, error) {
	var out labelsJSON
	if _, err := c.call(ctx, http.MethodDelete, runnerPath(owner, name, id)+"/labels", tok.Reveal(), nil, &out, http.StatusOK); err != nil {
		return nil, err
	}
	return labels(out.Labels), nil
}

// RemoveRunnerLabel removes one custom label of the runner and returns the rest.
func (c *Client) RemoveRunnerLabel(ctx context.Context, tok domain.Secret, owner, name string, id int64, label string) ([]domain.RunnerLabel, error) {
	if err := domain.ValidateRunnerLabel(label); err != nil {
		return nil, err
	}
	var out labelsJSON
	if _, err := c.call(ctx, http.MethodDelete, runnerPath(owner, name, id)+"/labels/"+url.PathEscape(label), tok.Reveal(), nil,
		&out, http.StatusOK); err != nil {
		return nil, err
	}
	return labels(out.Labels), nil
}

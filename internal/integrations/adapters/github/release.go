package github

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/tr1gl1de/kindevai/internal/integrations/domain"
)

type releaseKey struct{}

type releaseMark struct{ path, head, base string }

// allowRelease marks ctx for the one write towards main/master the guard lets through (KIN-292): creating the pull
// request of exactly this repository, head and base. The head is never main/master, and the mark opens nothing else.
func allowRelease(ctx context.Context, owner, name, head, base string) (context.Context, error) {
	if !domain.IsProtectedBranch(base) || domain.IsProtectedBranch(head) || head == "" {
		return ctx, fmt.Errorf("release pull request %q into %q: %w", head, base, domain.ErrProtectedBranch)
	}
	return context.WithValue(ctx, releaseKey{}, releaseMark{path: repoPath(owner, name) + "/pulls", head: head, base: base}), nil
}

// Unreleased compares the integration branch head with the repository's main or master: the default branch when it
// is one of them, else the one that exists. domain.ErrNotFound when the repository has neither.
func (c *Client) Unreleased(ctx context.Context, tok domain.Secret, owner, name, head string) (domain.Unreleased, error) {
	var repo struct {
		DefaultBranch string `json:"default_branch"`
	}
	if _, err := c.call(ctx, http.MethodGet, repoPath(owner, name), tok.Reveal(), nil, &repo, http.StatusOK); err != nil {
		return domain.Unreleased{}, err
	}
	out := domain.Unreleased{Head: head}
	candidates := (domain.Repository{}).ProtectedBranches()
	if domain.IsProtectedBranch(repo.DefaultBranch) {
		candidates = []string{repo.DefaultBranch}
	}
	for _, b := range candidates {
		code, err := c.call(ctx, http.MethodGet, repoPath(owner, name)+"/branches/"+url.PathEscape(b), tok.Reveal(), nil, nil,
			http.StatusOK, http.StatusNotFound)
		if err != nil {
			return domain.Unreleased{}, err
		}
		if code == http.StatusOK {
			out.Base = b
			break
		}
	}
	if out.Base == "" {
		return domain.Unreleased{}, fmt.Errorf("the repository has no main or master branch: %w", domain.ErrNotFound)
	}
	const perPage = 100
	for page := 1; len(out.Commits) < domain.MaxUnreleasedCommits; page++ {
		var cmp struct {
			AheadBy int `json:"ahead_by"`
			Commits []struct {
				SHA string `json:"sha"`
			} `json:"commits"`
		}
		q := url.Values{"per_page": {strconv.Itoa(perPage)}, "page": {strconv.Itoa(page)}}
		if _, err := c.call(withResponseLimit(ctx, maxCheckRunsBytes), http.MethodGet, repoPath(owner, name)+"/compare/"+url.PathEscape(out.Base)+"..."+
			url.PathEscape(head)+"?"+q.Encode(), tok.Reveal(), nil, &cmp, http.StatusOK); err != nil {
			return domain.Unreleased{}, err
		}
		out.Ahead = cmp.AheadBy
		for _, x := range cmp.Commits {
			out.Commits = append(out.Commits, x.SHA)
		}
		if len(cmp.Commits) < perPage {
			break
		}
	}
	return out, nil
}

// SaveReleasePullRequest opens the pull request of head into base, or returns the open one; the text of one the
// platform wrote (domain.ReleaseTextIsOurs) is brought up to date, one a person wrote or edited is left alone.
func (c *Client) SaveReleasePullRequest(ctx context.Context, tok domain.Secret, owner, name string, in domain.PullRequestInput) (domain.PullRequestRef, error) {
	marked, err := allowRelease(ctx, owner, name, in.Head, in.Base)
	if err != nil {
		return domain.PullRequestRef{}, err
	}
	if pr, ok, err := c.updateRelease(ctx, tok, owner, name, in); err != nil || ok {
		return pr, err
	}
	var created pullJSON
	code, err := c.call(marked, http.MethodPost, repoPath(owner, name)+"/pulls", tok.Reveal(), map[string]any{
		"title": in.Title, "head": in.Head, "base": in.Base, "body": in.Body, "maintainer_can_modify": false,
	}, &created, http.StatusCreated)
	if code != http.StatusUnprocessableEntity {
		if err != nil {
			return domain.PullRequestRef{}, err
		}
		return created.ref(false), nil
	}
	if pr, ok, err := c.updateRelease(ctx, tok, owner, name, in); err != nil || ok { // someone opened it meanwhile
		return pr, err
	}
	return domain.PullRequestRef{}, errors.Join(domain.ErrNotMergeable, &failure{"unprocessable", "GitHub refused the pull request (HTTP 422)"})
}

func (c *Client) updateRelease(ctx context.Context, tok domain.Secret, owner, name string, in domain.PullRequestInput) (domain.PullRequestRef, bool, error) {
	pr, ok, err := c.openPullRequest(ctx, tok, owner, name, in.Head, in.Base)
	if err != nil || !ok {
		return pr, false, err
	}
	var cur struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	}
	path := repoPath(owner, name) + "/pulls/" + strconv.Itoa(pr.Number)
	if _, err := c.call(ctx, http.MethodGet, path, tok.Reveal(), nil, &cur, http.StatusOK); err != nil {
		return pr, false, err
	}
	if !domain.ReleaseTextIsOurs(cur.Title, cur.Body) || cur.Title == in.Title && domain.SameText(cur.Body, in.Body) {
		return pr, true, nil
	}
	// No base and no state: only the text changes.
	_, err = c.call(ctx, http.MethodPatch, path, tok.Reveal(), map[string]any{"title": in.Title, "body": in.Body}, nil, http.StatusOK)
	return pr, err == nil, err
}
